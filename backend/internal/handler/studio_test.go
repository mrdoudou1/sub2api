package handler

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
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
}
