package handler

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/tidwall/gjson"
	"image"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestStudioInvalidMedia(t *testing.T) {
	dir := t.TempDir()
	for _, s := range []string{"<html>test</html>", "", "not media"} {
		_, _, err := writeStudioFile(dir, "0", strings.NewReader(s), 100, false)
		require.Error(t, err)
	}
	_, _, err := writeStudioFile(dir, "1", strings.NewReader("GIF89a..."), 100, true)
	require.Error(t, err)
}

// Use an isolated schema on a disposable test database. One session owns the schema.
func TestStudioGallery(t *testing.T) {
	dsn := os.Getenv("STUDIO_TEST_DSN")
	if dsn == "" {
		t.Skip("STUDIO_TEST_DSN not configured")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	ns := "studio_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = db.Exec("CREATE SCHEMA " + ns + "; SET search_path TO " + ns)
	require.NoError(t, err)
	defer db.Exec("DROP SCHEMA " + ns + " CASCADE")
	schema, err := os.ReadFile("../../migrations/253_studio_generations.sql")
	require.NoError(t, err)
	more, err := os.ReadFile("../../migrations/254_studio_library.sql")
	require.NoError(t, err)
	schema = append(schema, more...)
	_, err = db.Exec("CREATE TABLE users(id bigint primary key,email text); INSERT INTO users VALUES (1,'a'),(2,'b');" + string(schema))
	require.NoError(t, err)
	h := NewStudioHandler(db)
	h.root = t.TempDir()
	owner := int64(1)
	role := "user"
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: owner})
		c.Set(string(middleware.ContextKeyUserRole), role)
		c.Set("auth_method", "jwt")
	})
	r.POST("/s", h.Save)
	r.GET("/s", h.List)
	r.GET("/s/:id/:file", h.File)
	r.GET("/config/:id", h.Settings)
	r.DELETE("/s/:id", h.Delete)
	r.GET("/admin", h.AdminList)
	r.DELETE("/admin/:id", h.AdminDelete)
	r.DELETE("/admin/:id/:file", h.AdminDeleteFile)
	r.GET("/admin/:id/:file", h.AdminFile)
	var body, photo bytes.Buffer
	require.NoError(t, png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 12, 10))))
	form := multipart.NewWriter(&body)
	require.NoError(t, form.WriteField("settings", fmt.Sprintf(`{"owner":1,"request":"%s","options":{"kind":"gpt","model":"test","prompt":"hello","count":2}}`, uuid.NewString())))
	for i := 0; i < 2; i++ {
		f, e := form.CreateFormFile("file", "x.png")
		require.NoError(t, e)
		_, e = f.Write(photo.Bytes())
		require.NoError(t, e)
	}
	require.NoError(t, form.Close())
	call := func(method, path string, status int) string {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewReader(body.Bytes()))
		req.Header.Set("Content-Type", form.FormDataContentType())
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	var res struct{ Data struct{ ID string } }
	require.NoError(t, json.Unmarshal([]byte(call("POST", "/s", 200)), &res))
	id := res.Data.ID
	require.NotEmpty(t, id)
	require.Contains(t, call("POST", "/s", 200), id)
	require.Contains(t, call("GET", "/s", 200), `"total":1`)
	require.Equal(t, photo.String(), call("GET", "/s/"+id+"/1", 200))
	call("GET", "/s/"+id+"/poster", 200)
	require.Contains(t, call("GET", "/config/"+id, 200), "hello")
	owner = 2
	call("POST", "/s", 400)
	require.NotContains(t, call("GET", "/s?user_id=1", 200), "hello")
	call("GET", "/admin", 403)
	call("GET", "/admin/"+id+"/0", 403)
	call("DELETE", "/admin/"+id, 403)
	call("DELETE", "/admin/"+id+"/0", 403)
	call("GET", "/s/"+id+"/0", 404)
	call("GET", "/config/"+id, 404)
	call("DELETE", "/s/"+id, 404)
	role = "admin"
	require.Contains(t, call("GET", "/admin", 200), "hello")
	require.Equal(t, photo.String(), call("GET", "/admin/"+id+"/0", 200))
	call("DELETE", "/admin/"+id+"/0", 200)
	require.NoFileExists(t, filepath.Join(h.root, id, "0.png"))
	require.NoFileExists(t, filepath.Join(h.root, id, "poster.jpg"))
	call("DELETE", "/admin/"+id+"/0", 409)
	call("GET", "/admin/"+id+"/0?slot=0", 409)
	require.Equal(t, photo.String(), call("GET", "/admin/"+id+"/0?slot=1", 200))
	call("GET", "/admin/"+id+"/1", 404)
	call("DELETE", "/s/"+id, 404)
	owner = 1
	call("DELETE", "/s/"+id, 200)
	require.NoDirExists(t, filepath.Join(h.root, id))
	// Minimal ISO BMFF file type box exercises MP4 storage and access control.
	body.Reset()
	form = multipart.NewWriter(&body)
	require.NoError(t, form.WriteField("settings", fmt.Sprintf("{\"owner\":1,\"request\":\"%s\",\"options\":{\"kind\":\"video\",\"model\":\"grok-imagine-video\",\"duration\":6}}", uuid.NewString())))
	part, err := form.CreateFormFile("file", "video.mp4")
	require.NoError(t, err)
	video := "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp42"
	_, err = part.Write([]byte(video))
	require.NoError(t, err)
	require.NoError(t, form.Close())
	require.NoError(t, json.Unmarshal([]byte(call("POST", "/s", 200)), &res))
	id = res.Data.ID
	require.Equal(t, video, call("GET", "/s/"+id+"/0", 200))
	require.Contains(t, call("GET", "/admin?kind=video&user_id=1", 200), "grok-imagine-video")
	owner = 2
	call("GET", "/s/"+id+"/0", 404)
	call("DELETE", "/s/"+id, 404)
	call("DELETE", "/admin/"+id, 200)
	require.NoDirExists(t, filepath.Join(h.root, id))
	owner = 1
	call("GET", "/s/"+id+"/0", 404)
	entries, err := os.ReadDir(h.root)
	require.NoError(t, err)
	require.Empty(t, entries)
	testBackgroundImages(t, h, r, photo.Bytes())
}

type studioFakeKeys struct{}

func (studioFakeKeys) GetByID(_ context.Context, id int64) (*service.APIKey, error) {
	return &service.APIKey{UserID: id, Key: "owned-secret"}, nil
}
func TestStudioMessages(t *testing.T) {
	require.Contains(t, studioMessage("We’re so sorry, but the prompt may violate our guardrails around nudity, sexuality, or erotic content.", 400), "裸露")
	require.Contains(t, studioMessage("content_policy_violation", 400), "内容审核未通过")
	require.Contains(t, studioMessage("other", 429), "请求过多")
}
func testBackgroundImages(t *testing.T, h *StudioHandler, r *gin.Engine, photo []byte) {
	gateway := gin.New()
	var calls atomic.Int32
	release := make(chan struct{})
	b64 := base64.StdEncoding.EncodeToString(photo)
	gateway.POST("/v1/images/generations", func(c *gin.Context) {
		calls.Add(1)
		if c.GetHeader("Authorization") != "Bearer owned-secret" {
			c.AbortWithStatus(401)
			return
		}
		select {
		case <-release:
		case <-c.Request.Context().Done():
			return
		}
		c.JSON(200, gin.H{"data": []gin.H{{"b64_json": b64, "revised_prompt": "changed"}, {"b64_json": b64}}})
	})
	gateway.POST("/v1/images/edits", func(c *gin.Context) {
		c.JSON(400, gin.H{"error": gin.H{"message": "violate our guardrails around nudity, sexuality, or erotic content."}})
	})
	h.BindImageGateway(gateway, studioFakeKeys{})
	r.POST("/images", h.SubmitImages)
	submit := func(request string, key, status int, edit bool) string {
		var b bytes.Buffer
		f := multipart.NewWriter(&b)
		require.NoError(t, f.WriteField("relay", "{}"))
		payload := gin.H{"model": "test", "prompt": "hello", "n": 2}
		if edit {
			payload["images"] = []string{"demo"}
		}
		raw, _ := json.Marshal(payload)
		options := gin.H{"kind": "gpt", "count": 2, "timeout": 1, "model": "test", "prompt": "hello"}
		snapshot, _ := json.Marshal(gin.H{"owner": 1, "request": request, "keyId": key, "options": options})
		require.NoError(t, f.WriteField("settings", string(snapshot)))
		require.NoError(t, f.WriteField("body", string(raw)))
		require.NoError(t, f.Close())
		ctx, cancel := context.WithCancel(context.Background())
		req := httptest.NewRequest("POST", "/images", &b).WithContext(ctx)
		req.Header.Set("Content-Type", f.FormDataContentType())
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		cancel() // navigation must not cancel a submitted job
		require.Equal(t, status, w.Code, w.Body.String())
		if status != 202 {
			return ""
		}
		var res struct{ Data struct{ ID string } }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		return res.Data.ID
	}
	get := func(method, path string, status int) string {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	// Saturated upload slots must wait for capacity instead of rejecting the next request.
	for i := 0; i < cap(h.slots); i++ {
		h.slots <- struct{}{}
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(50 * time.Millisecond)
		<-h.slots
		close(released)
	}()
	submit(uuid.NewString(), 2, 403, false)
	<-released
	for len(h.slots) > 0 {
		<-h.slots
	}
	req := uuid.NewString()
	id := submit(req, 1, 202, false)
	require.Equal(t, id, submit(req, 1, 202, false))
	require.Eventually(t, func() bool { return strings.Contains(get("GET", "/s", 200), "running") }, 2*time.Second, 10*time.Millisecond)
	for i := 0; i < 3; i++ {
		submit(uuid.NewString(), 1, 202, false)
	}
	require.Contains(t, get("GET", "/s", 200), "queued")
	get("DELETE", "/s/"+id, 404)
	get("GET", "/s/"+id+"/0", 404)
	close(release)
	require.Eventually(t, func() bool { return len(h.jobs) == 0 }, 5*time.Second, 10*time.Millisecond)
	require.EqualValues(t, 4, calls.Load())
	testStudioVideo(t, h, r, gateway, get, id)
	require.Contains(t, get("GET", "/s", 200), "done")
	require.Contains(t, get("GET", "/config/"+id, 200), "changed")
	require.NotContains(t, get("GET", "/config/"+id, 200), "owned-secret")
	require.Equal(t, string(photo), get("GET", "/s/"+id+"/1", 200))
	submit(uuid.NewString(), 1, 202, true)
	require.Eventually(t, func() bool { return len(h.jobs) == 0 }, 5*time.Second, 10*time.Millisecond)
	require.Contains(t, get("GET", "/s", 200), "内容审核未通过")
	require.NotContains(t, get("GET", "/s", 200), "guardrails")
	j := studioJob{dir: t.TempDir(), remaining: 1 << 20, info: studioSummary{Count: 1}}
	_, msg := j.consume(context.Background(), strings.NewReader("data: {\"b64_json\":\""+b64+"\"}\n\ndata: [DONE]\n"), 200)
	require.Empty(t, msg)
	require.Len(t, j.info.Files, 1)
	for _, stream := range []bool{false, true} {
		j := studioJob{dir: t.TempDir(), remaining: 1 << 20, info: studioSummary{Count: 3}}
		parts := []string{`{"b64_json":"` + b64 + `"}`, `{"b64_json":"!"}`, `{"b64_json":"` + b64 + `","revised_prompt":"last"}`}
		raw := `{"data":[` + strings.Join(parts, ",") + "]}"
		if stream {
			raw = "data: " + strings.Join(parts, "\n\ndata: ") + "\n\ndata: [DONE]\n"
		}
		_, msg := j.consume(context.Background(), strings.NewReader(raw), 200)
		require.Empty(t, msg)
		require.Equal(t, 1, j.failedImages)
		require.Len(t, j.info.Files, 2)
		require.Equal(t, []string{"", "last"}, j.meta.Revised)
		require.FileExists(t, filepath.Join(j.dir, "1.png"))
		require.NoError(t, os.WriteFile(filepath.Join(j.dir, "output.png"), []byte("partial"), 0600))
		j.checkpoint = studioCheckpoint{Sent: true, AtomicImages: true}
		j.info.Files = nil
		require.True(t, j.recoverOutputs())
		require.Equal(t, []string{"png", "png"}, j.info.Files)
		require.NoFileExists(t, filepath.Join(j.dir, "output.png"))
	}
}
func testStudioVideo(t *testing.T, h *StudioHandler, r, gateway *gin.Engine, get func(string, string, int) string, imageID string) {
	r.PATCH("/organize", h.Organize)
	r.GET("/categories", h.Categories)
	r.GET("/billing", h.CacheBilling)
	r.GET("/api/v1/studio-input/:id/source.mp4", h.SourceVideo)
	h.SetPublicBase("https://example.org")
	update := func(ids []string, status int) {
		raw, _ := json.Marshal(gin.H{"ids": ids, "category": "travel", "favorite": true})
		w := httptest.NewRecorder()
		req := httptest.NewRequest("PATCH", "/organize", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code)
	}
	update([]string{imageID, uuid.NewString()}, 404)
	require.NotContains(t, get("GET", "/categories", 200), "travel")
	update([]string{imageID}, 200)
	require.Contains(t, get("GET", "/categories", 200), "travel")
	require.Contains(t, get("GET", "/s?favorite=true&category=travel&q=hello", 200), imageID)
	require.NotContains(t, get("GET", "/s?q=nomatch", 200), imageID)
	rid := uuid.NewString()
	_, err := h.db.Exec(`CREATE TABLE usage_logs(request_id text,user_id bigint,actual_cost numeric,total_cost numeric,billing_type int,billing_mode text,input_tokens integer,input_cost numeric,cache_read_tokens integer,cache_read_cost numeric,image_input_tokens integer,cache_creation_tokens integer,long_context_billing_applied boolean,rate_multiplier numeric)`)
	require.NoError(t, err)
	_, err = h.db.Exec(`INSERT INTO usage_logs VALUES ($1,1,0.11,1.1,0,'token',1000,1,500,0.1,0,0,false,0.1)`, "client:"+rid)
	require.NoError(t, err)
	require.InDelta(t, 0.04, gjson.Get(get("GET", "/billing?ids="+rid, 200), "data."+rid+".saved").Float(), 1e-9)
	video := []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp42")
	var posts, polls atomic.Int32
	link := make(chan string, 1)
	release := make(chan struct{})
	gateway.POST("/v1/videos/extensions", func(c *gin.Context) {
		posts.Add(1)
		data, _ := c.GetRawData()
		link <- gjson.GetBytes(data, "video.url").String()
		<-release
		c.JSON(200, gin.H{"request_id": "video-job", "status": "pending", "data": gin.H{"url": "/v1/videos/video-job", "progress": 30}})
	})
	gateway.GET("/v1/videos/video-job", func(c *gin.Context) {
		polls.Add(1)
		c.JSON(200, gin.H{"status": "done", "video": gin.H{"url": "/v1/videos/video-job/content"}})
	})
	gateway.GET("/v1/videos/video-job/content", func(c *gin.Context) { c.Data(200, "video/mp4", video) })
	var body bytes.Buffer
	f := multipart.NewWriter(&body)
	raw, _ := json.Marshal(gin.H{"owner": 1, "keyId": 1, "request": uuid.NewString(), "options": gin.H{"model": "grok-imagine-video", "kind": "video", "mode": "extend", "duration": 5, "count": 1, "prompt": "more", "localVideo": true, "timeout": 1}})
	require.NoError(t, f.WriteField("relay", "{}"))
	require.NoError(t, f.WriteField("settings", string(raw)))
	require.NoError(t, f.WriteField("body", `{"model":"grok-imagine-video","prompt":"more","video":{"url":""}}`))
	p, e := f.CreateFormFile("source", "movie.mp4")
	require.NoError(t, e)
	_, e = p.Write(video)
	require.NoError(t, e)
	require.NoError(t, f.Close())
	req := httptest.NewRequest("POST", "/images", &body)
	req.Header.Set("Content-Type", f.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 202, w.Code, w.Body.String())
	id := gjson.Get(w.Body.String(), "data.id").String()
	var rawURL string
	select {
	case rawURL = <-link:
	case <-time.After(time.Second):
		t.Fatal("video submission timed out")
	}
	u, e := url.Parse(rawURL)
	require.NoError(t, e)
	require.Equal(t, string(video), get("GET", u.RequestURI(), 200))
	get("GET", u.Path, 404)
	close(release)
	require.Eventually(t, func() bool { return len(h.jobs) == 0 }, 6*time.Second, 10*time.Millisecond)
	get("GET", u.RequestURI(), 404)
	require.Equal(t, string(video), get("GET", "/s/"+id+"/0", 200))
	// Simulate a crash after submission. A fresh handler must poll only.
	j := studioJob{id: id, h: h, dir: filepath.Join(h.root, id), checkpoint: studioCheckpoint{Sent: true, Created: time.Now(), Timeout: time.Minute, Interval: time.Millisecond, Path: "/videos/extensions", Task: "video-job", Headers: map[string][]string{}, Base: "http://studio.local/v1"}}
	require.NoError(t, j.persist())
	require.NoError(t, os.Remove(filepath.Join(j.dir, "0.mp4")))
	_, err = h.db.Exec(`UPDATE studio_generations SET summary='{"state":"running","files":[],"count":1}' WHERE id=$1`, id)
	require.NoError(t, err)
	h2 := NewStudioHandler(h.db)
	h2.root = h.root
	h2.BindImageGateway(gateway, studioFakeKeys{})
	require.Eventually(t, func() bool { return len(h2.jobs) == 0 }, 5*time.Second, 10*time.Millisecond)
	require.Equal(t, string(video), get("GET", "/s/"+id+"/0", 200))
	require.EqualValues(t, 2, polls.Load())
	// Final file exists but the process died before publishing its summary.
	j.checkpoint.Task = ""
	require.NoError(t, j.persist())
	_, err = h.db.Exec(`UPDATE studio_generations SET summary='{"state":"saving","files":[],"count":1}' WHERE id=$1`, id)
	require.NoError(t, err)
	h2.recoverQueue()
	require.Eventually(t, func() bool { return len(h2.jobs) == 0 }, 5*time.Second, 10*time.Millisecond)
	require.Equal(t, string(video), get("GET", "/s/"+id+"/0", 200))
	require.EqualValues(t, 2, polls.Load())
	// A manual resume must poll the original task, not reuse an expired URL.
	r.POST("/resume/:id", h.ResumeVideo)
	j.checkpoint.Task = "video-job"
	j.checkpoint.URL = "https://expired.example/video.mp4"
	require.NoError(t, j.persist())
	require.NoError(t, os.Remove(filepath.Join(j.dir, "0.mp4")))
	_, err = h.db.Exec(`UPDATE studio_generations SET summary='{"state":"failed","files":[],"resumable":true,"count":1}' WHERE id=$1`, id)
	require.NoError(t, err)
	get("POST", "/resume/"+id, 202)
	require.Eventually(t, func() bool { return len(h.jobs) == 0 }, 5*time.Second, 10*time.Millisecond)
	require.Equal(t, string(video), get("GET", "/s/"+id+"/0", 200))
	require.EqualValues(t, 3, polls.Load())
	require.EqualValues(t, 1, posts.Load())
}
