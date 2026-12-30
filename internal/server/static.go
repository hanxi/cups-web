package server

import (
	"bytes"
	"embed"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// NewEmbeddedServer returns an http.Handler that serves embedded frontend files
// and falls back to index.html for SPA routes.
func NewEmbeddedServer(efs embed.FS) http.Handler {
	sub, err := fs.Sub(efs, "dist")
	if err != nil {
		// fallback to root
		sub, _ = fs.Sub(efs, "")
	}
	return NewFrontendServer(sub)
}

// NewFrontendServer serves a frontend distribution with an SPA fallback.
func NewFrontendServer(root fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(root))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// normalize path and remove leading '/'
		p := path.Clean(r.URL.Path)
		if p == "/" {
			p = "index.html"
		} else {
			p = p[1:]
		}
		setStaticCacheHeaders(w, p)
		if serveDocumentAsset(w, r, root, p) {
			return
		}
		// attempt to stat the file in the embedded fs
		if _, err := fs.Stat(root, p); err == nil {
			setStaticCacheHeaders(w, p)
			fileServer.ServeHTTP(w, r)
			return
		}
		if p == "docconvert/docconvert.wasm" {
			http.NotFound(w, r)
			return
		}
		// fallback to index.html
		f, err := root.Open("index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()

		// Read file bytes and serve using a ReadSeeker (bytes.Reader)
		data, err := io.ReadAll(f)
		if err != nil {
			http.Error(w, "failed to read index.html", http.StatusInternalServerError)
			return
		}

		modTime := time.Now()
		if fi, err := f.Stat(); err == nil {
			modTime = fi.ModTime()
		}

		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, "index.html", modTime, bytes.NewReader(data))
	})
}

// setStaticCacheHeaders 按资源类型设置 HTTP 缓存策略：
//   - HTML / SW / manifest 必须可及时更新，用 no-cache（协商缓存）
//   - Vite 带内容 hash 的 /assets/* 可长期不可变缓存
//   - 无 hash 的图标短期缓存，避免改图标后长期不更新
//
// 需要在 serveDocumentAsset 之前调用，因为预压缩资源会提前返回。
func setStaticCacheHeaders(w http.ResponseWriter, p string) {
	switch {
	case p == "index.html" || p == "sw.js" || p == "manifest.json":
		w.Header().Set("Cache-Control", "no-cache")
	case strings.HasPrefix(p, "assets/"):
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasPrefix(p, "icons/"):
		w.Header().Set("Cache-Control", "public, max-age=604800")
	}
}
