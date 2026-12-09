package recommend

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFetchRecommend(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == "v1" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", "v1")
		_, _ = w.Write([]byte("# List\n"))
	}))
	defer server.Close()

	result, err := fetchRecommend(context.Background(), server.Client(), server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "# List" || result.ETag != "v1" {
		t.Fatalf("result = %+v", result)
	}

	result, err = fetchRecommend(context.Background(), server.Client(), server.URL, "v1")
	if err != nil {
		t.Fatal(err)
	}
	if !result.NotModified {
		t.Fatalf("expected 304, got %+v", result)
	}
}

func TestFetchRecommendError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied", http.StatusForbidden)
	}))
	defer server.Close()

	if _, err := fetchRecommend(context.Background(), server.Client(), server.URL, ""); err == nil {
		t.Fatal("expected an error for 403")
	}
	if _, err := fetchRecommend(context.Background(), server.Client(), " ", ""); err == nil {
		t.Fatal("empty URL should fail")
	}
}

func TestLoadAndSaveContent(t *testing.T) {
	dir := t.TempDir()
	empty := loadContent(dir)
	if empty.Source != "embedded" || empty.Content == "" {
		t.Fatalf("embedded fallback = %+v", empty)
	}

	meta := cacheMeta{URL: "https://example.com/x.md", ETag: "v1"}
	if err := saveContent(dir, "# Cached\n", meta); err != nil {
		t.Fatal(err)
	}
	loaded := loadContent(dir)
	if loaded.Source != "cache" || loaded.Content != "# Cached\n" {
		t.Fatalf("cache load = %+v", loaded)
	}
	if loaded.Meta.ETag != "v1" {
		t.Fatalf("meta = %+v", loaded.Meta)
	}
	if _, err := os.Stat(filepath.Join(dir, "recommend.meta.json")); err != nil {
		t.Fatal(err)
	}
}
