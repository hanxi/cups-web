package server

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestStaticCacheHeaders(t *testing.T) {
	site := NewFrontendServer(fstest.MapFS{
		"index.html":           {Data: []byte("<title>Print</title>")},
		"sw.js":                {Data: []byte("self.addEventListener('fetch', () => {})")},
		"manifest.json":        {Data: []byte(`{"name":"CUPS"}`)},
		"assets/app-abc123.js": {Data: []byte("console.log(1)")},
		"icons/icon-192.png":   {Data: []byte("png")},
	})
	for _, tc := range []struct{ path, want string }{
		{"/", "no-cache"},
		{"/index.html", "no-cache"},
		{"/sw.js", "no-cache"},
		{"/manifest.json", "no-cache"},
		{"/assets/app-abc123.js", "public, max-age=31536000, immutable"},
		{"/icons/icon-192.png", "public, max-age=604800"},
	} {
		w := httptest.NewRecorder()
		site.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if got := w.Header().Get("Cache-Control"); got != tc.want {
			t.Errorf("%s: Cache-Control = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestPackedAssetKeepsCacheHeaders(t *testing.T) {
	var packed bytes.Buffer
	zipper := gzip.NewWriter(&packed)
	if _, err := zipper.Write([]byte("console.log(1)")); err != nil {
		t.Fatal(err)
	}
	if err := zipper.Close(); err != nil {
		t.Fatal(err)
	}
	site := NewFrontendServer(fstest.MapFS{
		"index.html":              {Data: []byte("<title>Print</title>")},
		"assets/app-abc123.js.gz": {Data: packed.Bytes()},
	})
	r := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	site.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", w.Code)
	}
	if got := w.Header().Get("Content-Encoding"); got != "gzip" {
		t.Errorf("Content-Encoding = %q, want gzip", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q, want immutable", got)
	}
}

func TestSPAFallbackNoCache(t *testing.T) {
	site := NewFrontendServer(fstest.MapFS{
		"index.html": {Data: []byte("<title>Print</title>")},
	})
	w := httptest.NewRecorder()
	site.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/print", nil))
	if got := w.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("SPA fallback Cache-Control = %q, want no-cache", got)
	}
}
