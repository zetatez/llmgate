//go:build embedweb

// Package web 托管前端静态资源。
// 使用 -tags embedweb 构建时，将 web/dist 嵌入二进制并作为静态站点托管。
package web

import (
	"compress/gzip"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

// gzipEligibleExt 可按需 gzip 压缩的静态资源后缀。
// 这些体积较大、压缩收益明显；图片/字体等已压缩格式不在此列。
var gzipEligibleExt = map[string]bool{
	".js": true, ".mjs": true, ".css": true, ".html": true,
	".json": true, ".svg": true, ".webmanifest": true, ".map": true, ".txt": true,
}

// Handler 返回托管前端静态资源的 http.Handler（SPA 回退到 index.html）。
// 若 dist 缺失 index.html（未构建前端），返回 nil，服务不托管静态资源。
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil
	}
	fileServer := http.FileServer(http.FS(sub))

	serve := func(w http.ResponseWriter, r *http.Request, name string) {
		if acceptGzip(r) && gzipEligibleExt[strings.ToLower(path.Ext(name))] {
			// FileServer 会尝试写 Content-Length（未压缩长度），必须在 WriteHeader 时移除，
			// 否则 gzip 输出会与声明长度不符而被截断。
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Add("Vary", "Accept-Encoding")
			gz := gzip.NewWriter(w)
			gw := &gzipResponseWriter{ResponseWriter: w, gz: gz}
			fileServer.ServeHTTP(gw, r)
			// 仅在确有响应体（200 非 HEAD）时收尾；304/HEAD 没有 body，
			// 若此时 Close 会把 gzip 头尾写到空响应里。
			if gw.wrote {
				_ = gz.Close()
			}
			return
		}
		fileServer.ServeHTTP(w, r)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p != "" {
			if _, err := fs.Stat(sub, p); err == nil {
				// Vite 产物带内容哈希，可长期强缓存；其余静态文件走协商缓存即可。
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				serve(w, r, p)
				return
			}
		}
		// SPA 路由 / 未命中：回退 index.html。index.html 不缓存，
		// 避免浏览器长期持有旧版页面（旧按钮调用已下线接口）。
		w.Header().Set("Cache-Control", "no-store")
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		serve(w, r2, "index.html")
	})
}

// acceptGzip 判断客户端是否接受 gzip。带 Range 的请求不压缩，避免范围与编码冲突。
func acceptGzip(r *http.Request) bool {
	if r.Header.Get("Range") != "" {
		return false
	}
	for _, enc := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		if strings.EqualFold(strings.TrimSpace(enc), "gzip") ||
			strings.HasPrefix(strings.ToLower(strings.TrimSpace(enc)), "gzip;") {
			return true
		}
	}
	return false
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz    *gzip.Writer
	wrote bool
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	g.Header().Del("Content-Length")
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	// 未显式 WriteHeader 时先补一次，确保 Content-Length 在任何 header 写出前被移除。
	if g.Header().Get("Content-Encoding") == "" {
		g.Header().Set("Content-Encoding", "gzip")
	}
	g.Header().Del("Content-Length")
	g.wrote = true
	return g.gz.Write(p)
}
