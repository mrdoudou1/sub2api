package handler

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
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
	call("GET", "/s/"+id+"/0", 404)
	call("GET", "/config/"+id, 404)
	call("DELETE", "/s/"+id, 404)
	role = "admin"
	require.Contains(t, call("GET", "/admin", 200), "hello")
	require.Equal(t, photo.String(), call("GET", "/admin/"+id+"/0", 200))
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
	owner = 1
	call("DELETE", "/s/"+id, 200)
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
	submit(uuid.NewString(), 2, 403, false)
	req := uuid.NewString()
	id := submit(req, 1, 202, false)
	require.Equal(t, id, submit(req, 1, 202, false))
	require.Contains(t, get("GET", "/s", 200), "running")
	get("DELETE", "/s/"+id, 404)
	get("GET", "/s/"+id+"/0", 404)
	close(release)
	require.Eventually(t, func() bool { return len(h.jobs) == 0 }, 5*time.Second, 10*time.Millisecond)
	require.EqualValues(t, 1, calls.Load())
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
}
