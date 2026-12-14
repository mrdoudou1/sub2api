package handler

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/tidwall/gjson"
)

type studioKeys interface {
	GetByID(context.Context, int64) (*service.APIKey, error)
}

func (h *StudioHandler) BindImageGateway(gateway http.Handler, keys studioKeys) {
	h.gateway, h.keys = gateway, keys
	h.recoverQueue()
}

type studioJob struct {
	checkpoint studioCheckpoint

	h                                *StudioHandler
	id, dir, key, base, path, remote string
	custom                           bool
	headers                          http.Header
	meta                             struct {
		Owner   int64           `json:"owner"`
		KeyID   int64           `json:"keyId,omitempty"`
		Request string          `json:"request"`
		Custom  bool            `json:"custom"`
		Options json.RawMessage `json:"options"`
		Elapsed int             `json:"elapsed"`
		Revised []string        `json:"revised"`
	}
	info              studioSummary
	remaining         int64
	failedImages      int
	timeout, interval time.Duration
}

func (j *studioJob) settings() error {
	raw, err := json.Marshal(j.meta)
	if err != nil {
		return err
	}
	tmp := filepath.Join(j.dir, "settings.tmp")
	if err = os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(j.dir, "settings.json"))
}

// A request ID is unique per user. Queue credentials never enter the replay settings.
func (h *StudioHandler) SubmitImages(c *gin.Context) {
	uid, ok := studioScope(c, false)
	if !ok {
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	case <-c.Request.Context().Done():
		return
	}
	started := false
	if os.MkdirAll(h.root, 0700) != nil {
		studioError(c)
		return
	}
	stat, e := disk.Usage(h.root)
	if e != nil || stat.Free < (2<<30)+studioMaxBytes*uint64(cap(h.jobs)+cap(h.slots)) {
		response.Error(c, 507, "服务器空间不足，未提交生图任务")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 232<<20)
	reader, e := c.Request.MultipartReader()
	if e != nil {
		response.BadRequest(c, "生图请求格式错误")
		return
	}
	part := func(name string, limit int64) []byte {
		p, err := reader.NextPart()
		if err != nil || p.FormName() != name {
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(p, limit+1))
		if err != nil || int64(len(data)) > limit {
			return nil
		}
		return data
	}
	j := &studioJob{h: h, id: uuid.NewString(), remaining: studioMaxBytes, headers: make(http.Header), remote: c.Request.RemoteAddr}
	var relay struct{ Base, Key string }
	if json.Unmarshal(part("relay", 16384), &relay) != nil || json.Unmarshal(part("settings", 52<<20), &j.meta) != nil ||
		j.meta.Owner != uid || uuid.Validate(j.meta.Request) != nil {
		response.BadRequest(c, "生成配置无效，请刷新页面")
		return
	}
	var opts struct {
		Kind, Model, Prompt, Size, Quality, Aspect, Resolution, Protocol, Mode string
		Count, Width, Height, Timeout, Interval, Duration                      int
	}
	body := part("body", 48<<20)
	if json.Unmarshal(j.meta.Options, &opts) != nil || !json.Valid(body) || (opts.Kind != "gpt" && opts.Kind != "grok" && opts.Kind != "video") ||
		opts.Count < 1 || opts.Count > 10 || len(opts.Model) > 256 || opts.Model == "" || len(opts.Prompt) > 150000 ||
		len(opts.Size)+len(opts.Aspect)+len(opts.Resolution)+len(opts.Quality) > 200 || opts.Timeout < 1 || opts.Timeout > 60 ||
		gjson.GetBytes(body, "model").String() != strings.TrimSpace(opts.Model) || (opts.Kind != "video" && gjson.GetBytes(body, "n").Int() != int64(opts.Count)) ||
		(opts.Protocol != "legacy" && gjson.GetBytes(body, "prompt").String() != strings.TrimSpace(opts.Prompt)) {
		response.BadRequest(c, "请核对生成参数，含参考图的请求不能超过 48 MB")
		return
	}
	j.meta.Revised = nil
	j.meta.Elapsed = 0
	j.timeout = time.Duration(opts.Timeout) * time.Minute
	j.interval = time.Duration(max(2, min(60, opts.Interval))) * time.Second
	j.path = "/images/generations"
	if gjson.GetBytes(body, "image").Exists() || gjson.GetBytes(body, "images").Exists() {
		j.path = "/images/edits"
	}
	j.custom = j.meta.Custom
	if j.custom {
		if !service.ValidStudioRelay(relay.Base) || relay.Key == "" || strings.ContainsAny(relay.Key, "\r\n") {
			response.BadRequest(c, "请检查自定义中转地址和密钥")
			return
		}
		j.base, j.key = strings.TrimRight(relay.Base, "/"), relay.Key
	} else {
		if j.meta.KeyID < 1 || h.keys == nil || h.gateway == nil {
			response.BadRequest(c, "请选择本站密钥")
			return
		}
		key, err := h.keys.GetByID(c.Request.Context(), j.meta.KeyID)
		if err != nil || key == nil || key.UserID != uid || key.Key == "" {
			response.Error(c, 403, "本站密钥不可用，请重新选择")
			return
		}
		j.key = key.Key
		j.base = "http://studio.local/v1"
		for _, name := range []string{"X-Forwarded-For", "X-Real-IP", "CF-Connecting-IP", "User-Agent"} {
			if v := c.GetHeader(name); v != "" {
				j.headers.Set(name, v)
			}
		}
	}
	j.info = studioSummary{State: "queued", Count: opts.Count, Files: []string{}, Model: opts.Model, Prompt: opts.Prompt, Size: opts.Size, Quality: opts.Quality}
	if opts.Size == "custom" {
		j.info.Size = fmt.Sprintf("%dx%d", opts.Width, opts.Height)
	}
	if opts.Kind != "gpt" && opts.Protocol != "compat" {
		j.info.Size = strings.TrimSpace(strings.ToUpper(opts.Resolution) + " " + opts.Aspect)
	}
	j.dir = filepath.Join(h.root, j.id)
	j.remaining -= int64(len(j.meta.Options))
	if os.Mkdir(j.dir, 0700) != nil {
		studioError(c)
		return
	}
	defer func() {
		if !started {
			_ = os.RemoveAll(j.dir)
		}
	}()
	if opts.Kind == "video" {
		j.info.Count = 1
		j.info.Duration = opts.Duration
		j.path = "/videos/generations"
		switch opts.Mode {
		case "edit", "extend":
			j.path = "/videos/extensions"
			j.info.Size = "延长"
			if opts.Mode == "edit" {
				j.path = "/videos/edits"
				j.info.Duration = 0
				j.info.Size = "原片"
			}
			if gjson.GetBytes(j.meta.Options, "localVideo").Bool() {
				p, e := reader.NextPart()
				if e != nil || p.FormName() != "source" || h.publicBase == "" {
					response.BadRequest(c, "缺少本地视频或本站公开地址")
					return
				}
				ext, _, e := writeStudioFile(j.dir, "source", p, 128<<20, true)
				if e != nil || ext != "mp4" {
					response.BadRequest(c, "请上传不超过 128 MB 的 MP4 视频")
					return
				}
			}
		case "generate":
			if j.custom && opts.Protocol == "compat" {
				j.path = "/videos"
			}
			if j.custom && opts.Protocol == "legacy" {
				j.path = "/chat/completions"
			}
		default:
			response.BadRequest(c, "视频任务类型无效")
			return
		}
	}
	if j.prepare(body) != nil {
		studioError(c)
		return
	}
	if j.settings() != nil {
		studioError(c)
		return
	}
	summary, _ := json.Marshal(j.info)
	var stored string
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := h.db.QueryRowContext(ctx, `INSERT INTO studio_generations(id,user_id,request_id,kind,summary)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(user_id,request_id) DO UPDATE SET request_id=excluded.request_id RETURNING id`, j.id, uid, j.meta.Request, opts.Kind, string(summary)).Scan(&stored)
	if err != nil {
		studioError(c)
		return
	}
	if stored == j.id {
		started = true
		h.enqueue(j)
	}
	response.Accepted(c, gin.H{"id": stored})
}

func (j *studioJob) update() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	summary, _ := json.Marshal(j.info)
	_, err := j.h.db.ExecContext(ctx, `UPDATE studio_generations SET summary=$1 WHERE id=$2 AND user_id=$3 AND summary->>'state' IN ('queued','running','saving')`, string(summary), j.id, j.meta.Owner)
	return err
}
func (j *studioJob) run() {
	start := time.Now()
	defer j.h.nextJob()
	ctx, cancel := context.WithTimeout(context.Background(), j.timeout)
	defer cancel()
	message := "后台生成中断，请核对用量后再重试。"
	defer func() {
		if recover() != nil {
			log.Printf("studio: job %s interrupted", j.id)
		}

		j.info.State = "failed"
		j.info.Resumable = false
		j.info.Preview = 0
		_ = os.Remove(filepath.Join(j.dir, "preview.jpg"))
		if !j.checkpoint.Created.IsZero() {
			start = j.checkpoint.Created
		}
		j.info.Elapsed = max(1, int(time.Since(start).Seconds()))
		j.meta.Elapsed = j.info.Elapsed
		if len(j.info.Files) > 0 {
			if j.failedImages > 0 {
				message = fmt.Sprintf("已保存 %d / %d 张，部分图片保存失败，请核对用量后再重试。", len(j.info.Files), j.info.Count)
			} else if len(j.info.Files) < j.info.Count && message == "" {
				message = fmt.Sprintf("已保存 %d / %d 张，部分图片未返回。", len(j.info.Files), j.info.Count)
			}
			j.info.State = "done"
			if j.video() {
				j.info.Poster = j.videoPoster()
			} else if j.info.Files[0] != "svg" {
				j.info.Poster = studioPoster(j.dir, j.info.Files[0])
			}
			if j.settings() != nil {
				message = "作品已保存，未能更新实际提示词。"
			}
		}
		if j.video() && j.info.State == "failed" && strings.Contains(message, "继续查询") && (j.checkpoint.Task != "" || j.checkpoint.URL != "") {
			j.info.Resumable = true
			j.checkpoint.RelayKey = ""
			if j.persist() != nil {
				j.info.Resumable = false
			}
		}
		j.info.Message = message
		for i := 0; i < 4; i++ {
			if j.update() == nil {
				if !j.info.Resumable {
					_ = os.Remove(filepath.Join(j.dir, "task.bin"))
				}
				_ = os.Remove(filepath.Join(j.dir, "request.json"))
				return
			}
			time.Sleep(time.Duration(i+1) * time.Second)
		}
		log.Printf("studio: unable to finalize job %s", j.id)
	}()
	message = j.execute(ctx)
}

// Re-enter the normal /v1 gateway with the caller's address and the owned API
// key. A pipe drains the response even when the submitting browser disappears.
type studioWriter struct {
	header http.Header
	status chan int
	*io.PipeWriter
	closed chan bool
}

func (w *studioWriter) Header() http.Header { return w.header }
func (w *studioWriter) WriteHeader(code int) {
	select {
	case w.status <- code:
	default:
	}
}
func (w *studioWriter) Write(b []byte) (int, error) { w.WriteHeader(200); return w.PipeWriter.Write(b) }
func (w *studioWriter) Flush()                      { w.WriteHeader(200) }
func (w *studioWriter) CloseNotify() <-chan bool    { return w.closed }

func (j *studioJob) request(ctx context.Context, path string, body []byte) (io.ReadCloser, int, error) {
	method := http.MethodPost
	if body == nil {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, j.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header = j.headers.Clone()
	req.Header.Set("Authorization", "Bearer "+j.key)
	req.Header.Set("Content-Type", "application/json")
	if j.custom {
		res, err := service.StudioRelay.Do(req)
		if err != nil {
			return nil, 0, err
		}
		return res.Body, res.StatusCode, nil
	}
	req.RemoteAddr = j.remote
	req.RequestURI = req.URL.RequestURI()
	r, p := io.Pipe()
	w := &studioWriter{make(http.Header), make(chan int, 1), p, make(chan bool)}
	go func() {
		defer func() {
			w.WriteHeader(200)
			if recover() != nil {
				_ = p.CloseWithError(errors.New("gateway interrupted"))
			} else {
				_ = p.Close()
			}
		}()
		j.h.gateway.ServeHTTP(w, req)
	}()
	select {
	case code := <-w.status:
		return r, code, nil
	case <-ctx.Done():
		r.Close()
		return nil, 0, ctx.Err()
	}
}

var studioTaskID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,256}$")

func (j *studioJob) generate(ctx context.Context, body []byte) string {
	path := j.path
	if j.checkpoint.Task != "" {
		path = "/images/" + j.checkpoint.Task
		body = nil
	}
	for {
		reader, status, err := j.request(ctx, path, body)
		body = nil
		if err != nil {
			return "生图请求未完成，请检查渠道连接或超时设置，重试前请核对用量。"
		}
		stop := context.AfterFunc(ctx, func() { reader.Close() })
		task, msg := func() (string, string) {
			defer reader.Close()
			defer stop()
			return j.consume(ctx, reader, status)
		}()
		if j.failedImages > 0 && len(j.info.Files) == 0 {
			return "图片保存失败，请先核对用量，避免重复计费。"
		}
		if len(j.info.Files) > 0 || msg != "" {
			return msg
		}
		if !j.custom || (task == "" && path == j.path) {
			return "未收到成品图片，请检查模型和参数。"
		}
		if task != "" {
			if !studioTaskID.MatchString(task) {
				return "上游任务编号无效。"
			}
			j.checkpoint.Task = task
			if j.persist() != nil {
				return "保存任务编号失败"
			}
			path = "/images/" + task
		}
		select {
		case <-ctx.Done():
			return "等待图片超时，请先核对用量。"
		case <-time.After(j.interval):
		}
	}
}

func studioMessage(raw string, status int) string {
	lower := strings.ToLower(raw)
	contains := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(lower, word) {
				return true
			}
		}
		return false
	}
	switch {
	case contains("nudity", "sexuality", "erotic content", "sexual content", "裸体", "色情"):
		return "内容审核未通过。提示词或参考图可能涉及裸露、性相关或色情内容。如有误判，请检查素材或修改提示词后重试。"
	case contains("guardrail", "content_policy", "content policy", "safety system", "safety_violations", "moderation_blocked", "safety filter", "safety policy", "content filter", "safety_block", "内容审核"):
		return "内容审核未通过，请检查提示词和参考图后重试。"
	case contains("image generation is not enabled"):
		return "当前分组未开启生图权限，请更换密钥。"
	case status == 401 || contains("invalid_api_key", "invalid api key"):
		return "密钥无效或已过期，请重新选择。"
	case status == 402 || contains("insufficient", "quota exceeded", "余额不足"):
		return "余额或额度不足，请核对账户用量。"
	case status == 403:
		return "当前密钥没有使用该模型的权限。"
	case status == 429 || contains("rate limit", "too many requests"):
		return "当前请求过多，请稍后重试。"
	case contains("model_not_found", "model not found"):
		return "当前渠道不支持此模型，请更换模型。"
	case status == 400 || status == 422:
		return "上游未接受本次请求，请检查模型、参考图和生成参数。"
	}
	if status >= 400 {
		return "生成渠道返回错误（HTTP " + strconv.Itoa(status) + "），请稍后重试。"
	}
	return "生成失败，请检查模型、素材和渠道设置。"
}

func (j *studioJob) consume(ctx context.Context, src io.Reader, status int) (string, string) {
	scanner := bufio.NewScanner(io.LimitReader(src, 280<<20))
	scanner.Buffer(make([]byte, 65536), 280<<20)
	var data strings.Builder
	stream := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") {
			continue
		}
		if strings.HasPrefix(line, "data:") {
			stream = true
			line = strings.TrimSpace(line[5:])
			if line == "[DONE]" {
				break
			}
			_, msg := j.event(ctx, line, status)
			if msg != "" || len(j.info.Files)+j.failedImages >= j.info.Count {
				return "", msg
			}
		} else if !stream {
			// A typical response is a large single-line JSON document.
			if data.Len() == 0 && strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") && gjson.Valid(line) {
				return j.event(ctx, line, status)
			}
			data.WriteString(line)
		}
	}
	if scanner.Err() != nil {
		return "", "图片传输中断，请核对用量后再重试。"
	}
	if stream {
		return "", ""
	}
	return j.event(ctx, data.String(), status)
}
func (j *studioJob) event(ctx context.Context, raw string, status int) (string, string) {
	d := gjson.Parse(raw)
	upstreamErr := d.Get("error")
	if status >= 400 || (upstreamErr.Exists() && upstreamErr.Type != gjson.Null) || d.Get("type").String() == "error" {
		return "", studioMessage(raw, status)
	}
	switch strings.ToLower(d.Get("status").String()) {
	case "failed", "expired", "cancelled", "canceled", "rejected", "blocked":
		return "", studioMessage(raw, status)
	}
	if strings.Contains(d.Get("type").String(), "partial") || d.Get("partial_image_index").Exists() {
		j.preview(d.Get("b64_json").String())
		return "", ""
	}
	var items []gjson.Result
	for _, path := range []string{"data", "images", "response.data", "result.data"} {
		if v := d.Get(path); v.IsArray() {
			items = v.Array()
			break
		}
	}
	if len(items) == 0 && (d.Get("b64_json").Exists() || d.Get("url").Exists()) {
		items = []gjson.Result{d}
	}
	if len(items) > 0 && j.h != nil {
		j.phase("saving")
	}
	for _, item := range items {
		if len(j.info.Files)+j.failedImages >= j.info.Count {
			break
		}
		if err := j.store(ctx, item); err != nil {
			j.failedImages++
		}
	}
	if len(items) == 0 && (!d.IsObject() || d.Get("message").Exists() && !d.Get("status").Exists()) {
		return "", studioMessage(raw, status)
	}
	return d.Get("request_id").String(), ""
}

func (j *studioJob) preview(b64 string) {
	if b64 == "" || j.info.Preview >= 3 {
		return
	}
	name := "partial" + strconv.Itoa(j.info.Preview)
	ext, _, err := writeStudioFile(j.dir, name, base64.NewDecoder(base64.StdEncoding, strings.NewReader(b64)), 20<<20, false)
	if err != nil {
		return
	}
	defer os.Remove(filepath.Join(j.dir, name+"."+ext))
	if studioThumb(j.dir, name+"."+ext, "preview.tmp") && os.Rename(filepath.Join(j.dir, "preview.tmp"), filepath.Join(j.dir, "preview.jpg")) == nil {
		j.info.Preview++
		_ = j.update()
	}
}

func (j *studioJob) store(ctx context.Context, item gjson.Result) error {
	raw := item.Get("url").String()
	if item.Type == gjson.String {
		raw = item.String()
	}
	b64 := item.Get("b64_json").String()
	if strings.HasPrefix(raw, "data:image/") {
		_, b64, _ = strings.Cut(raw, ";base64,")
	}
	var src io.Reader
	if b64 != "" {
		src = base64.NewDecoder(base64.StdEncoding, strings.NewReader(b64))
	} else {
		u, err := url.Parse(raw)
		if err != nil || raw == "" {
			return errors.New("invalid image URL")
		}
		if !u.IsAbs() && j.custom {
			base, _ := url.Parse(j.base + "/")
			u = base.ResolveReference(u)
		}
		remote, err := service.ReadStudioResult(ctx, u.String())
		if err != nil {
			return err
		}
		defer remote.Close()
		src = remote
	}
	ext, n, err := writeStudioFile(j.dir, "output", src, j.remaining, false)
	if err != nil {
		return err
	}
	tmp := filepath.Join(j.dir, "output."+ext)
	if err = os.Rename(tmp, filepath.Join(j.dir, strconv.Itoa(len(j.info.Files))+"."+ext)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	j.remaining -= n
	j.info.Files = append(j.info.Files, ext)
	j.meta.Revised = append(j.meta.Revised, item.Get("revised_prompt").String())
	return nil
}
