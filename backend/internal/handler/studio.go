package handler

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/disk"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

type StudioHandler struct {
	queueMu    sync.Mutex
	queue      []*studioJob
	secret     []byte
	publicBase string
	db         *sql.DB
	root       string
	slots      chan struct{}
	jobs       chan struct{}
	gateway    http.Handler
	keys       studioKeys
}

func NewStudioHandler(db *sql.DB) *StudioHandler {
	root := os.Getenv("DATA_DIR")
	if root == "" {
		root = "data"
	}
	return &StudioHandler{db: db, root: filepath.Join(root, "studio"), slots: make(chan struct{}, 2), jobs: make(chan struct{}, 3)}
}

type studioSummary struct {
	Slots     []int    `json:"slots,omitempty"`
	Resumable bool     `json:"resumable,omitempty"`
	Progress  int      `json:"progress,omitempty"`
	State     string   `json:"state,omitempty"`
	Message   string   `json:"message,omitempty"`
	Count     int      `json:"count,omitempty"`
	Preview   int      `json:"preview,omitempty"`
	Model     string   `json:"model"`
	Prompt    string   `json:"prompt"`
	Size      string   `json:"size"`
	Quality   string   `json:"quality"`
	Duration  int      `json:"duration"`
	Elapsed   int      `json:"elapsed"`
	Files     []string `json:"files"`
	Poster    bool     `json:"poster"`
}
type studioRow struct {
	ID       string          `json:"id"`
	User     int64           `json:"user_id"`
	Email    string          `json:"email,omitempty"`
	Kind     string          `json:"kind"`
	Summary  json.RawMessage `json:"summary"`
	Favorite bool            `json:"favorite"`
	Category string          `json:"category"`
	Created  time.Time       `json:"created_at"`
}

// The personal routes are always scoped, even for an administrator.
// Only the separate admin JWT routes allow browsing other users' outputs.
func studioScope(c *gin.Context, admin bool) (int64, bool) {
	c.Header("Cache-Control", "private, no-store")
	s, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || s.UserID < 1 {
		response.Error(c, 401, "请重新登录")
		return 0, false
	}
	if !admin {
		return s.UserID, true
	}
	role, _ := middleware.GetUserRoleFromContext(c)
	if role != "admin" || c.GetString("auth_method") != "jwt" {
		response.Error(c, 403, "仅限管理员登录后查看")
		return 0, false
	}
	return 0, true
}
func (h *StudioHandler) List(c *gin.Context)      { h.list(c, false) }
func (h *StudioHandler) AdminList(c *gin.Context) { h.list(c, true) }
func (h *StudioHandler) list(c *gin.Context, admin bool) {
	uid, ok := studioScope(c, admin)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 || page > 1000000 {
		page = 1
	}
	if admin && c.Query("user_id") != "" {
		var err error
		uid, err = strconv.ParseInt(c.Query("user_id"), 10, 64)
		if err != nil || uid < 1 {
			response.BadRequest(c, "请输入用户 ID")
			return
		}
	}
	kind := c.Query("kind")
	filter := []any{uid, kind, strings.TrimSpace(c.Query("q")), c.Query("category"), c.Query("favorite") == "true"}
	const from = ` FROM studio_generations s JOIN users u ON s.user_id=u.id
 WHERE ($1::bigint=0 OR s.user_id=$1) AND ($2::text='' OR s.kind=$2)
 AND ($3::text='' OR strpos(lower(concat_ws(' ',s.summary->>'prompt',s.summary->>'model',s.category)),lower($3))>0)
 AND ($4::text='' OR s.category=$4) AND (NOT $5::boolean OR s.favorite)`
	ctx := c.Request.Context()
	var total int64
	if err := h.db.QueryRowContext(ctx, "SELECT count(*)"+from, filter...).Scan(&total); err != nil {
		studioError(c)
		return
	}
	rows, err := h.db.QueryContext(ctx, `SELECT s.id,s.user_id,u.email,s.kind,s.summary,s.created_at,s.favorite,s.category`+from+
		` ORDER BY s.created_at DESC,s.id DESC LIMIT 15 OFFSET $6`, append(filter, (page-1)*15)...)
	if err != nil {
		studioError(c)
		return
	}
	defer rows.Close()
	items := []studioRow{}
	for rows.Next() {
		var r studioRow
		if err = rows.Scan(&r.ID, &r.User, &r.Email, &r.Kind, &r.Summary, &r.Created, &r.Favorite, &r.Category); err != nil {
			studioError(c)
			return
		}
		if !admin {
			r.Email = ""
		}
		items = append(items, r)
	}
	if rows.Err() != nil {
		studioError(c)
		return
	}
	response.Success(c, response.PaginatedData{Items: items, Total: total, Page: page, Pages: int((total + 14) / 15), PageSize: 15})
}
func studioError(c *gin.Context) { response.Error(c, 500, "无法访问作品库，请稍后重试") }

func (h *StudioHandler) lookup(c *gin.Context, admin bool) (string, studioSummary, bool) {
	var info studioSummary
	uid, ok := studioScope(c, admin)
	if !ok {
		return "", info, false
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		response.NotFound(c, "未找到作品")
		return "", info, false
	}
	var raw []byte
	err = h.db.QueryRowContext(c.Request.Context(), `SELECT summary FROM studio_generations WHERE id=$1 AND ($2::bigint=0 OR user_id=$2)`, id.String(), uid).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		response.NotFound(c, "未找到作品")
		return "", info, false
	}
	if err != nil || json.Unmarshal(raw, &info) != nil {
		studioError(c)
		return "", info, false
	}
	return filepath.Join(h.root, id.String()), info, true
}
func (h *StudioHandler) Settings(c *gin.Context) {
	dir, _, ok := h.lookup(c, false)
	if !ok {
		return
	}
	c.Header("Content-Type", "application/json")
	c.File(filepath.Join(dir, "settings.json"))
}
func (h *StudioHandler) File(c *gin.Context)      { h.file(c, false) }
func (h *StudioHandler) AdminFile(c *gin.Context) { h.file(c, true) }
func (h *StudioHandler) file(c *gin.Context, admin bool) {
	dir, info, ok := h.lookup(c, admin)
	if !ok {
		return
	}
	name := c.Param("file")
	if name == "source" && !admin {
		c.Header("Content-Type", "video/mp4")
		c.File(filepath.Join(dir, "source.mp4"))
		return
	}
	if name == "preview" && info.State == "running" && info.Preview > 0 {
		c.Header("Content-Type", "image/jpeg")
		c.File(filepath.Join(dir, "preview.jpg"))
		return
	}
	if name == "poster" && info.Poster {
		name = "poster.jpg"
	} else {
		n, err := strconv.Atoi(name)
		if err != nil || n < 0 || n >= len(info.Files) {
			response.NotFound(c, "未找到文件")
			return
		}
		slot := n
		if len(info.Slots) == len(info.Files) {
			slot = info.Slots[n]
		}
		if expected := c.Query("slot"); expected != "" && strconv.Itoa(slot) != expected {
			response.Error(c, 409, "作品已更新，请刷新")
			return
		}
		name = strconv.Itoa(slot) + "." + info.Files[n]
	}
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", `attachment; filename="studio-`+name+`"`)
	c.File(filepath.Join(dir, name))
}
func (h *StudioHandler) Delete(c *gin.Context)      { h.deleteWork(c, false) }
func (h *StudioHandler) AdminDelete(c *gin.Context) { h.deleteWork(c, true) }
func (h *StudioHandler) deleteWork(c *gin.Context, admin bool) {
	uid, ok := studioScope(c, admin)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		response.NotFound(c, "未找到作品")
		return
	}
	var deleted string
	err = h.db.QueryRowContext(c.Request.Context(), "DELETE FROM studio_generations WHERE id=$1 AND ($2::bigint=0 OR user_id=$2) AND COALESCE(summary->>'state','done') NOT IN ('queued','running','saving') RETURNING id", id.String(), uid).Scan(&deleted)
	if errors.Is(err, sql.ErrNoRows) {
		response.NotFound(c, "未找到作品")
		return
	}
	if err != nil || deleted != id.String() {
		studioError(c)
		return
	}
	if os.RemoveAll(filepath.Join(h.root, deleted)) != nil {
		response.Error(c, 500, "已移出作品库，但清理文件失败，请联系管理员")
		return
	}
	response.Success(c, true)
}

const studioMaxBytes = 200 << 20

func (h *StudioHandler) Save(c *gin.Context) {
	uid, ok := studioScope(c, false)
	if !ok {
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		response.Error(c, 429, "正在保存其他作品，请稍后重新保存")
		return
	}
	if os.MkdirAll(h.root, 0700) != nil {
		studioError(c)
		return
	}
	stat, err := disk.Usage(h.root)
	if err != nil || stat.Free < (2<<30)+studioMaxBytes*uint64(cap(h.slots)+cap(h.jobs)) {
		response.Error(c, 507, "服务器空间不足，请先下载作品，再清理空间")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, studioMaxBytes)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		response.BadRequest(c, "需要上传作品")
		return
	}
	id := uuid.NewString()
	dir := filepath.Join(h.root, id)
	if os.Mkdir(dir, 0700) != nil {
		studioError(c)
		return
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(dir)
		}
	}()
	var meta struct {
		Owner   int64           `json:"owner"`
		Request string          `json:"request"`
		Options json.RawMessage `json:"options"`
		Revised []string        `json:"revised"`
		Elapsed int             `json:"elapsed"`
	}
	var opts struct {
		Kind, Model, Prompt, Protocol, Size, Quality, Resolution, Aspect, Mode string
		Width, Height, Duration                                                int
	}
	var info studioSummary
	remaining := int64(studioMaxBytes)
	for {
		part, e := reader.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			response.BadRequest(c, "上传失败，单次保存上限 200 MB")
			return
		}
		name := part.FormName()
		if meta.Options == nil {
			raw, e := io.ReadAll(io.LimitReader(part, 52<<20))
			if name != "settings" || e != nil || len(raw) >= 52<<20 || json.Unmarshal(raw, &meta) != nil || meta.Owner != uid || uuid.Validate(meta.Request) != nil ||
				json.Unmarshal(meta.Options, &opts) != nil || (opts.Kind != "gpt" && opts.Kind != "grok" && opts.Kind != "video") ||
				len(opts.Prompt) > 150000 || opts.Model == "" || len(opts.Model) > 256 || len(opts.Quality)+len(opts.Size)+len(opts.Resolution)+len(opts.Aspect) > 200 {
				response.BadRequest(c, "生成配置无效")
				return
			}
			remaining -= int64(len(raw))
			if os.WriteFile(filepath.Join(dir, "settings.json"), raw, 0600) != nil {
				studioError(c)
				return
			}
			info = studioSummary{Model: opts.Model, Prompt: opts.Prompt, Size: opts.Size, Quality: opts.Quality, Elapsed: meta.Elapsed}
			if opts.Size == "custom" {
				info.Size = fmt.Sprintf("%dx%d", opts.Width, opts.Height)
			}
			if opts.Kind != "gpt" && opts.Protocol != "compat" {
				info.Size = strings.TrimSpace(strings.ToUpper(opts.Resolution) + " " + opts.Aspect)
			}
			if opts.Kind == "video" {
				info.Duration = opts.Duration
				if opts.Mode == "edit" {
					info.Size = "原片"
					info.Duration = 0
				}
				if opts.Mode == "extend" {
					info.Size = "延长"
				}
			}
			continue
		}
		if name == "poster" && opts.Kind == "video" && !info.Poster {
			ext, _, e := writeStudioFile(dir, "poster", part, 512<<10, false)
			if e != nil || ext != "jpg" {
				response.BadRequest(c, "视频封面无效")
				return
			}
			info.Poster = true
			continue
		}
		n := len(info.Files)
		video := opts.Kind == "video"
		if n >= 10 || (video && n > 0) || (name != "file" && name != "url") {
			response.BadRequest(c, "作品数量或类型错误")
			return
		}
		var src io.Reader = part
		var remote io.ReadCloser
		if name == "url" {
			raw, e := io.ReadAll(io.LimitReader(part, 16384))
			if e != nil || len(raw) >= 16384 {
				response.BadRequest(c, "作品链接无效")
				return
			}
			remote, err = service.ReadStudioResult(c.Request.Context(), string(raw))
			if err != nil {
				response.Error(c, 422, "服务器无法读取上游链接，请先下载作品")
				return
			}
			src = remote
		}
		ext, used, e := writeStudioFile(dir, strconv.Itoa(n), src, remaining, video)
		if remote != nil {
			remote.Close()
		}
		if e != nil {
			response.BadRequest(c, "作品格式无效或超出 200 MB，请先下载")
			return
		}
		remaining -= used
		info.Files = append(info.Files, ext)
	}
	if len(info.Files) == 0 {
		response.BadRequest(c, "缺少作品")
		return
	}
	if opts.Kind != "video" && info.Files[0] != "svg" {
		info.Poster = studioPoster(dir, info.Files[0])
	}
	summary, _ := json.Marshal(info)
	var stored string
	err = h.db.QueryRowContext(c.Request.Context(), `INSERT INTO studio_generations(id,user_id,request_id,kind,summary)
 VALUES ($1,$2,$3,$4,$5) ON CONFLICT(user_id,request_id) DO UPDATE SET request_id=excluded.request_id RETURNING id`,
		id, uid, meta.Request, opts.Kind, string(summary)).Scan(&stored)
	if err != nil {
		studioError(c)
		return
	}
	committed = stored == id
	response.Success(c, gin.H{"id": stored})
}

func writeStudioFile(dir, base string, src io.Reader, limit int64, video bool) (string, int64, error) {
	r := bufio.NewReader(src)
	head, _ := r.Peek(512)
	ext := map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "image/gif": "gif", "video/mp4": "mp4", "video/webm": "webm"}[http.DetectContentType(head)]
	if ext == "" && (bytes.HasPrefix(bytes.TrimSpace(head), []byte("<svg")) || (bytes.HasPrefix(bytes.TrimSpace(head), []byte("<?xml")) && bytes.Contains(head, []byte("<svg")))) {
		ext = "svg"
	}
	if ext == "" || video != (ext == "mp4" || ext == "webm") || limit < 1 {
		return "", 0, errors.New("invalid file")
	}
	f, err := os.OpenFile(filepath.Join(dir, base+"."+ext), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", 0, err
	}
	n, err := io.Copy(f, io.LimitReader(r, limit+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || n > limit {
		_ = os.Remove(f.Name())
		return "", 0, errors.New("write failed")
	}
	return ext, n, nil
}
func studioPoster(dir, ext string) bool { return studioThumb(dir, "0."+ext, "poster.jpg") }
func studioThumb(dir, source, target string) bool {
	f, err := os.Open(filepath.Join(dir, source))
	if err != nil {
		return false
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 16384 || cfg.Height > 16384 || cfg.Width*cfg.Height > 16000000 {
		return false
	}
	if _, err = f.Seek(0, 0); err != nil {
		return false
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return false
	}
	scale := min(1.0, 640.0/float64(max(cfg.Width, cfg.Height)))
	dst := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(cfg.Width)*scale)), max(1, int(float64(cfg.Height)*scale))))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	out, err := os.OpenFile(filepath.Join(dir, target), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false
	}
	err = jpeg.Encode(out, dst, &jpeg.Options{Quality: 84})
	return out.Close() == nil && err == nil
}

// Slots are immutable file numbers. An old tab cannot delete a different
// picture when a preceding picture in the same generation has been removed.
func (h *StudioHandler) AdminDeleteFile(c *gin.Context) {
	if _, ok := studioScope(c, true); !ok {
		return
	}
	id, e := uuid.Parse(c.Param("id"))
	slot, err := strconv.Atoi(c.Param("file"))
	if e != nil || err != nil || slot < 0 || slot > 9 {
		response.BadRequest(c, "作品编号无效")
		return
	}
	ctx := c.Request.Context()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		studioError(c)
		return
	}
	defer tx.Rollback()
	var raw []byte
	var info studioSummary
	err = tx.QueryRowContext(ctx, `SELECT summary FROM studio_generations WHERE id=$1 AND kind IN ('gpt','grok') AND coalesce(summary->>'state','done')='done' FOR UPDATE`, id.String()).Scan(&raw)
	if err != nil || json.Unmarshal(raw, &info) != nil || len(info.Files) < 2 {
		response.Error(c, 409, "作品已变更，请刷新后再操作")
		return
	}
	if len(info.Slots) == 0 {
		for i := range info.Files {
			info.Slots = append(info.Slots, i)
		}
	}
	idx := -1
	for i, n := range info.Slots {
		if n == slot {
			idx = i
		}
	}
	if idx < 0 || len(info.Files) != len(info.Slots) {
		response.Error(c, 409, "图片已移除，请刷新")
		return
	}
	dir := filepath.Join(h.root, id.String())
	path := filepath.Join(dir, strconv.Itoa(slot)+"."+info.Files[idx])
	info.Files = append(info.Files[:idx], info.Files[idx+1:]...)
	info.Slots = append(info.Slots[:idx], info.Slots[idx+1:]...)
	if idx == 0 {
		info.Poster = false
	}
	updated, _ := json.Marshal(info)
	if _, err = tx.ExecContext(ctx, "UPDATE studio_generations SET summary=$2 WHERE id=$1", id.String(), string(updated)); err != nil {
		studioError(c)
		return
	}
	if tx.Commit() != nil {
		studioError(c)
		return
	}
	remove := func(p string) bool { err := os.Remove(p); return err == nil || os.IsNotExist(err) }
	ok := remove(path)
	if idx == 0 {
		ok = remove(filepath.Join(dir, "poster.jpg")) && ok
	}
	if !ok {
		response.Error(c, 500, "已从作品库移除，但硬盘文件清理失败")
		return
	}
	response.Success(c, true)
}
