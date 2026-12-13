//go:build unit

package service

import "testing"

func TestGrokStudioMedia(t *testing.T) {
	for _, raw := range []string{"/v1/media/videos/asset", "https://cdn.example/v1/media/videos/asset"} {
		target, err := grokVideoDownloadTarget([]byte("{\"video\":{\"url\":\""+raw+"\"}}"), "job")
		if err != nil || target != "" {
			t.Fatal("expected the configured task content endpoint")
		}
	}
	if _, err := grokVideoDownloadTarget([]byte("{\"video\":{\"url\":\"https://other.example/video.mp4\"}}"), "job"); err == nil {
		t.Fatal("unexpected signed URL accepted")
	}
	info := ParseGrokMediaRequest("application/json", []byte("{\"last_frame\":{\"url\":\"end\"},\"keyframes\":[{\"image\":{\"url\":\"middle\"}}]}"))
	if len(info.InputImageURLs) != 2 || info.InputImageURLs[0] != "end" || info.InputImageURLs[1] != "middle" {
		t.Fatalf("pinned frames missing from media checks: %v", info.InputImageURLs)
	}
}
