package handler

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Durable state for a single Studio installation. Never replay an ambiguous
// create request. Only an unstarted job or a read by upstream ID can resume.
type studioCheckpoint struct {
	Created                                 time.Time
	Sent, AtomicImages                      bool
	Task, URL, Base, RelayKey, Path, Remote string
	Headers                                 http.Header
	Interval, Timeout                       time.Duration
}

func (h *StudioHandler) SetPublicBase(raw string) {
	if v := os.Getenv("STUDIO_PUBLIC_URL"); v != "" {
		raw = v
	}
	if u, err := url.Parse(raw); err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil {
		h.publicBase = "https://" + u.Host
	}
}
func (h *StudioHandler) loadSecret() error {
	if err := os.MkdirAll(h.root, 0700); err != nil {
		return err
	}
	path := filepath.Join(h.root, ".queue-key")
	key, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return err
		}
		if err = os.WriteFile(path, key, 0600); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if len(key) != 32 {
		return errors.New("invalid queue key")
	}
	h.secret = key
	return nil
}
func (h *StudioHandler) seal() (cipher.AEAD, error) {
	block, e := aes.NewCipher(h.secret)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func (j *studioJob) persist() error {
	a, e := j.h.seal()
	if e != nil {
		return e
	}
	raw, e := json.Marshal(j.checkpoint)
	if e != nil {
		return e
	}
	tmp := filepath.Join(j.dir, "task.tmp")
	if e = os.WriteFile(tmp, a.Seal(nil, nil, raw, []byte(j.id)), 0600); e != nil {
		return e
	}
	return os.Rename(tmp, filepath.Join(j.dir, "task.bin"))
}
func (j *studioJob) prepare(body []byte) error {
	j.checkpoint = studioCheckpoint{AtomicImages: true, Created: time.Now(), Path: j.path, Base: j.base, Headers: j.headers, Remote: j.remote, Timeout: j.timeout, Interval: j.interval}
	if j.custom {
		j.checkpoint.RelayKey = j.key
	}
	if e := j.persist(); e != nil {
		return e
	}
	return os.WriteFile(filepath.Join(j.dir, "request.json"), body, 0600)
}
func (h *StudioHandler) enqueue(j *studioJob) {
	h.queueMu.Lock()
	defer h.queueMu.Unlock()
	// Large attachments are loaded at dispatch.
	j.meta.Options = nil
	h.queue = append(h.queue, j)
	h.dispatch()
}
func (h *StudioHandler) dispatch() {
	for len(h.queue) > 0 && len(h.jobs) < cap(h.jobs) {
		j := h.queue[0]
		h.queue[0] = nil
		h.queue = h.queue[1:]
		h.jobs <- struct{}{}
		go j.run()
	}
}
func (h *StudioHandler) nextJob() {
	h.queueMu.Lock()
	defer h.queueMu.Unlock()
	<-h.jobs
	h.dispatch()
}
func (h *StudioHandler) recoverQueue() {
	if h.db == nil {
		return
	}
	if h.loadSecret() != nil {
		log.Print("studio: queue encryption unavailable")
		return
	}
	rows, err := h.db.Query(`SELECT id,summary,user_id FROM studio_generations WHERE summary->>'state' IN ('queued','running','saving') ORDER BY created_at`)
	if err != nil {
		log.Print("studio: cannot load pending jobs")
		return
	}
	pending := []*studioJob{}
	for rows.Next() {
		j := &studioJob{h: h, remaining: studioMaxBytes}
		var raw []byte
		if rows.Scan(&j.id, &raw, &j.meta.Owner) != nil || json.Unmarshal(raw, &j.info) != nil {
			continue
		}
		j.dir = filepath.Join(h.root, j.id)
		pending = append(pending, j)
	}
	rows.Close()
	if rows.Err() != nil {
		log.Print("studio: incomplete task list")
	}
	for _, j := range pending {
		if !j.restoreCheckpoint() {
			j.info.State = "failed"
			j.info.Message = "上次任务缺少可恢复的记录，请核对用量。"
			_ = j.update()
			continue
		}
		h.enqueue(j)
	}
}
func (j *studioJob) phase(state string) {
	j.info.State = state
	if j.update() != nil {
		log.Printf("studio: phase update failed %s", j.id)
	}
}
func (j *studioJob) video() bool {
	return strings.HasPrefix(j.path, "/videos") || j.path == "/chat/completions"
}
func (j *studioJob) restoreCheckpoint() bool {
	enc, e := os.ReadFile(filepath.Join(j.dir, "task.bin"))
	if e != nil {
		return false
	}
	a, e := j.h.seal()
	if e != nil {
		return false
	}
	raw, e := a.Open(nil, nil, enc, []byte(j.id))
	if e != nil || json.Unmarshal(raw, &j.checkpoint) != nil {
		return false
	}
	j.timeout = j.checkpoint.Timeout
	return j.timeout > 0
}

// Only numbered files published by atomic rename survived a complete write.
// A crash after rename but before the final database update needs no upstream call.
func (j *studioJob) recoverOutputs() bool {
	tempPrefix := "output."
	exts := []string{"png", "jpg", "webp", "gif", "svg"}
	if j.video() {
		tempPrefix = "download."
		exts = []string{"mp4", "webm"}
	} else if !j.checkpoint.AtomicImages {
		return false // Older image jobs wrote directly to the final filename.
	}
	j.info.Files = []string{}
	for _, ext := range exts {
		_ = os.Remove(filepath.Join(j.dir, tempPrefix+ext))
	}
	for i := 0; i < j.info.Count; i++ {
		for _, ext := range exts {
			f, err := os.Stat(filepath.Join(j.dir, strconv.Itoa(i)+"."+ext))
			if err == nil && f.Mode().IsRegular() && f.Size() > 0 {
				j.info.Files = append(j.info.Files, ext)
				break
			}
		}
		if len(j.info.Files) == i {
			break
		}
	}
	if len(j.info.Files) == 0 {
		return false
	}
	_ = os.Remove(filepath.Join(j.dir, "poster.jpg"))
	return true
}

func (j *studioJob) execute(ctx context.Context) string {
	fail := "任务恢复失败，请先核对用量，未重复提交。"
	cp := &j.checkpoint
	j.path, j.base, j.headers, j.remote, j.interval, j.timeout = cp.Path, cp.Base, cp.Headers, cp.Remote, cp.Interval, cp.Timeout
	raw, e := os.ReadFile(filepath.Join(j.dir, "settings.json"))
	if e != nil || json.Unmarshal(raw, &j.meta) != nil {
		return fail
	}
	if cp.Sent && j.recoverOutputs() {
		return ""
	}
	j.remaining = studioMaxBytes - int64(len(j.meta.Options))
	j.custom = j.meta.Custom
	if j.custom {
		j.key = cp.RelayKey
	} else {
		key, e := j.h.keys.GetByID(ctx, j.meta.KeyID)
		if e != nil || key == nil || key.UserID != j.meta.Owner || key.Key == "" {
			return "任务密钥已不可用，请重新选择。"
		}
		j.key = key.Key
	}
	stat, e := disk.Usage(j.dir)
	if e != nil || stat.Free < (2<<30)+studioMaxBytes*uint64(cap(j.h.jobs)) {
		return "服务器可用空间不足，请清理作品。"
	}
	var body []byte
	if cp.Sent {
		if cp.Task == "" && cp.URL == "" {
			return "上次请求已发出，但未取得可恢复的任务编号。请核对用量，系统未重复提交。"
		}
	} else {
		body, e = os.ReadFile(filepath.Join(j.dir, "request.json"))
		if e != nil {
			return fail
		}
		if j.video() && gjson.GetBytes(j.meta.Options, "localVideo").Bool() && j.path != "/videos/generations" {
			body, e = sjson.SetBytes(body, "video.url", j.h.sourceURL(j.id, time.Now().Add(j.timeout+5*time.Minute).Unix()))
			if e != nil {
				return fail
			}
		}
		cp.Sent = true
		if j.persist() != nil {
			return "无法记录任务状态，未提交。"
		}
	}
	j.phase("running")
	if j.video() {
		return j.generateVideo(ctx, body)
	}
	return j.generate(ctx, body)
}

func (h *StudioHandler) signature(id string, exp int64) string {
	m := hmac.New(sha256.New, h.secret)
	fmt.Fprintf(m, "source:%s:%d", id, exp)
	return hex.EncodeToString(m.Sum(nil))
}
func (h *StudioHandler) sourceURL(id string, exp int64) string {
	return fmt.Sprintf("%s/api/v1/studio-input/%s/source.mp4?expires=%d&signature=%s", h.publicBase, id, exp, h.signature(id, exp))
}
func (h *StudioHandler) SourceVideo(c *gin.Context) {
	id := c.Param("id")
	exp, _ := strconv.ParseInt(c.Query("expires"), 10, 64)
	if len(h.secret) != 32 || uuid.Validate(id) != nil || exp < time.Now().Unix() || !hmac.Equal([]byte(h.signature(id, exp)), []byte(c.Query("signature"))) {
		c.AbortWithStatus(404)
		return
	}
	var active bool
	if h.db.QueryRowContext(c.Request.Context(), `SELECT summary->>'state' IN ('running','saving') FROM studio_generations WHERE id=$1 AND kind='video'`, id).Scan(&active) != nil || !active {
		c.AbortWithStatus(404)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Type", "video/mp4")
	c.File(filepath.Join(h.root, id, "source.mp4"))
}

var videoLink = regexp.MustCompile("https://[^\\s<>\"')]+")

func (j *studioJob) generateVideo(ctx context.Context, body []byte) string {
	cp := &j.checkpoint
	for cp.URL == "" {
		path := j.path
		if cp.Task != "" {
			path = "/videos/" + cp.Task
		}
		r, status, e := j.request(ctx, path, body)
		body = nil
		if e == nil {
			stop := context.AfterFunc(ctx, func() { r.Close() })
			raw, err := io.ReadAll(io.LimitReader(r, 2<<20))
			stop()
			r.Close()
			if err != nil {
				e = err
			} else if status < 500 && status != 429 || cp.Task == "" {
				envelope := gjson.ParseBytes(raw)
				d := envelope
				if d.Get("data").IsObject() {
					d = d.Get("data")
				}
				field := func(keys ...string) string {
					for _, obj := range []gjson.Result{d, envelope} {
						for _, key := range keys {
							if v := obj.Get(key).String(); v != "" {
								return v
							}
						}
					}
					return ""
				}
				state := strings.ToLower(field("status", "state"))
				if status >= 400 || d.Get("error").String() != "" || envelope.Get("error").String() != "" {
					return studioMessage(string(raw), status)
				}
				switch state {
				case "failed", "error", "expired", "cancelled", "canceled", "rejected", "blocked":
					return "视频生成失败，请检查素材、模型和渠道。"
				}
				if cp.Task == "" {
					if id := field("request_id", "task_id", "id", "video.id"); studioTaskID.MatchString(id) {
						cp.Task = id
					}
				}
				cp.URL = field("video.url", "video_url", "url", "output.url", "result.url", "data.0.url")
				if cp.URL == "" {
					cp.URL = videoLink.FindString(d.Get("choices.0.message.content").String())
				}
				switch state {
				case "queued", "pending", "processing", "in_progress", "running", "submitted", "starting", "generating":
					cp.URL = "" // Some relays include a status URL before the result is ready.
				}
				if cp.URL == "" && cp.Task != "" && (state == "done" || state == "completed" || state == "success" || state == "succeeded" || state == "finished") {
					cp.URL = "/videos/" + cp.Task + "/content"
				}
				if cp.Task == "" && cp.URL == "" {
					return "上游未返回视频或任务编号，请检查渠道。"
				}
				if j.persist() != nil {
					return "任务编号保存失败，请核对用量。"
				}
				if n, _ := strconv.Atoi(field("progress")); n > j.info.Progress && n <= 100 {
					j.info.Progress = n
					_ = j.update()
				}
				if cp.URL != "" {
					break
				}
			}
		}
		if e != nil && cp.Task == "" {
			return "提交结果不确定，请先核对用量，未自动重试。"
		}
		select {
		case <-ctx.Done():
			return "等待视频超时，已保留任务编号，可继续查询。"
		case <-time.After(j.interval):
		}
	}
	j.phase("saving")
	for attempt := 0; attempt < 3; attempt++ {
		if j.downloadVideo(ctx) == nil {
			return ""
		}
		select {
		case <-ctx.Done():
			return "视频下载超时，请继续查询。"
		case <-time.After(time.Second):
		}
	}
	return "视频已生成，但未能保存，请继续查询原任务。"
}
func (j *studioJob) downloadVideo(ctx context.Context) error {
	cp := j.checkpoint
	var r io.ReadCloser
	var err error
	content := "/videos/" + cp.Task + "/content"
	base, _ := url.Parse(j.base)
	if cp.Task != "" && (!j.custom || cp.URL == content || cp.URL == base.Path+content || cp.URL == j.base+content || cp.URL == j.base+"/videos/generations/"+cp.Task+"/content") {
		var status int
		r, status, err = j.request(ctx, "/videos/"+cp.Task+"/content", nil)
		if err == nil && status != 200 {
			r.Close()
			return errors.New("video not ready")
		}
	} else {
		raw := cp.URL
		if j.custom {
			base, _ := url.Parse(j.base + "/")
			if u, e := base.Parse(raw); e == nil {
				raw = u.String()
			}
		}
		r, err = service.ReadStudioResult(ctx, raw)
	}
	if err != nil {
		return err
	}
	defer r.Close()
	stop := context.AfterFunc(ctx, func() { r.Close() })
	defer stop()
	for _, ext := range []string{"mp4", "webm"} {
		_ = os.Remove(filepath.Join(j.dir, "download."+ext))
	}
	ext, _, err := writeStudioFile(j.dir, "download", r, j.remaining, true)
	if err != nil {
		return err
	}
	if err = os.Rename(filepath.Join(j.dir, "download."+ext), filepath.Join(j.dir, "0."+ext)); err != nil {
		return err
	}
	j.info.Files = []string{ext}
	return nil
}
func (j *studioJob) videoPoster() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "file", "-f", map[bool]string{true: "mov", false: "matroska"}[j.info.Files[0] == "mp4"], "-threads", "1", "-i", filepath.Join(j.dir, "0."+j.info.Files[0]), "-frames:v", "1", "-vf", "scale=640:-2", "-y", filepath.Join(j.dir, "poster.jpg"))
	return cmd.Run() == nil
}
