package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestMaskSensitivePath 订阅 token 路径必须脱敏，其他路径原样保留。
func TestMaskSensitivePath(t *testing.T) {
	if got := maskSensitivePath("/api/v1/sub/EVAL_SECRET_TOKEN_123456"); got != "/api/v1/sub/***" {
		t.Fatalf("sub path = %q, want masked", got)
	}
	if got := maskSensitivePath("/api/v1/user/me"); got != "/api/v1/user/me" {
		t.Fatalf("normal path should not change, got %q", got)
	}
	if got := maskSensitivePath("/api/v1/sub"); got != "/api/v1/sub" {
		t.Fatalf("exact sub path should not change, got %q", got)
	}
}

// TestInjectSiteHeadTitle DB 配置的 app_name 必须替换静态 <title>（而非追加成双 title——
// 浏览器只取第一个，追加会让静态默认永远盖过 DB 配置）。
func TestInjectSiteHeadTitle(t *testing.T) {
	const staticHTML = "<!DOCTYPE html>\n<html><head><meta charset=\"utf-8\"><title>Xray 面板</title></head><body><div id=\"app\"></div></body></html>"

	// 1. DB 有 app_name：静态 title 被替换，全文档只保留一个 title
	out := injectSiteHead(staticHTML, map[string]string{"app_name": "PerlicaCloud"})
	titles := reTitle.FindAllString(out, -1)
	if len(titles) != 1 {
		t.Fatalf("title 数量 = %d, want 1; out=%s", len(titles), out)
	}
	if !strings.Contains(out, "<title>PerlicaCloud</title>") {
		t.Fatalf("title 未替换为 DB app_name; out=%s", out)
	}
	if strings.Contains(out, "<title>Xray 面板</title>") {
		t.Fatalf("静态 title 仍残留; out=%s", out)
	}

	// 2. DB 无 app_name：保留静态 title 兜底
	out2 := injectSiteHead(staticHTML, map[string]string{})
	if !strings.Contains(out2, "<title>Xray 面板</title>") {
		t.Fatalf("app_name 为空时应保留静态 title; out=%s", out2)
	}

	// 3. 无静态 title 时插入 DB app_name
	noTitle := "<!DOCTYPE html><html><head></head><body></body></html>"
	out3 := injectSiteHead(noTitle, map[string]string{"app_name": "Cloud"})
	if !strings.Contains(out3, "<head><title>Cloud</title>") {
		t.Fatalf("无静态 title 时应插入; out=%s", out3)
	}

	// 4. 特殊字符必须 HTML 转义（html.EscapeString：& < > " → &amp; &lt; &gt; &#34;）
	out4 := injectSiteHead(noTitle, map[string]string{"app_name": `A&B<C>"D`})
	if !strings.Contains(out4, "<title>A&amp;B&lt;C&gt;&#34;D</title>") {
		t.Fatalf("app_name 未转义; out=%s", out4)
	}
}

// TestInjectSiteHeadAssets favicon 与站点设置脚本注入，且不破坏 title 替换。
func TestInjectSiteHeadAssets(t *testing.T) {
	const staticHTML = "<!DOCTYPE html><html><head><title>默认</title></head><body></body></html>"
	out := injectSiteHead(staticHTML, map[string]string{
		"app_name":   "Cloud",
		"favicon":    "data:image/png;base64,AAAA",
		"stop_register": "1",
	})
	if !strings.Contains(out, `<link rel="icon" href="data:image/png;base64,AAAA">`) {
		t.Fatalf("favicon 未注入; out=%s", out)
	}
	if !strings.Contains(out, "window.__PANEL_SETTINGS__") || !strings.Contains(out, `"stop_register":"1"`) {
		t.Fatalf("站点设置脚本未注入; out=%s", out)
	}
	if strings.Contains(out, "<title>默认</title>") {
		t.Fatalf("title 未被替换; out=%s", out)
	}
	if !regexp.MustCompile(`</head>`).MatchString(out) {
		t.Fatalf("</head> 被破坏; out=%s", out)
	}
}

// TestInjectSiteHeadDescription 验证 app_description 替换已有 meta description 或在缺失时插入，并正确转义。
func TestInjectSiteHeadDescription(t *testing.T) {
	const withDesc = `<!DOCTYPE html><html><head><title>X</title><meta name="description" content="旧描述" /></head><body></body></html>`
	out := injectSiteHead(withDesc, map[string]string{"app_description": `高速 "节点" & 订阅`})
	if strings.Contains(out, "旧描述") {
		t.Fatalf("旧 meta description 未替换; out=%s", out)
	}
	if !strings.Contains(out, `<meta name="description" content="高速 &#34;节点&#34; &amp; 订阅">`) {
		t.Fatalf("新 meta description 未正确注入/转义; out=%s", out)
	}

	const withoutDesc = `<!DOCTYPE html><html><head><title>X</title></head><body></body></html>`
	out2 := injectSiteHead(withoutDesc, map[string]string{"app_description": "新站点简介"})
	if !strings.Contains(out2, `<meta name="description" content="新站点简介">`) {
		t.Fatalf("缺失时未插入 meta description; out=%s", out2)
	}
}

// TestRegisterSPADirStaticFontsAndRobots 回归：/fonts 与 /assets 必须走静态文件托管并带强缓存，
// 缺失静态文件返回 404（绝不回落返回 index.html），/robots.txt 返回合规纯文本。
func TestRegisterSPADirStaticFontsAndRobots(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dist := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dist, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dist, "fonts", "harmonyos-sans-sc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<!DOCTYPE html><html><head><title>X</title></head><body>SPA</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "assets", "app.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "fonts", "harmonyos-sans-sc", "test.woff2"), []byte("WOF2DATA"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	registerSPADir(r, nil, dist)

	// 1. /fonts/*.woff2 返回真实字体字节 + 不可变强缓存，绝非 text/html
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/fonts/harmonyos-sans-sc/test.woff2", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("font status = %d, want 200", w.Code)
	}
	if got := w.Body.String(); got != "WOF2DATA" {
		t.Fatalf("font body = %q, want WOF2DATA", got)
	}
	if cc := w.Header().Get("Cache-Control"); cc != immutableCacheControl {
		t.Fatalf("font Cache-Control = %q, want %q", cc, immutableCacheControl)
	}

	// 2. /assets/*.js 返回真实资源 + 不可变强缓存
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if w2.Code != http.StatusOK || w2.Header().Get("Cache-Control") != immutableCacheControl {
		t.Fatalf("asset status=%d cc=%q", w2.Code, w2.Header().Get("Cache-Control"))
	}

	// 3. 缺失字体文件返回 404 且不设强缓存，不返回 HTML
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, httptest.NewRequest(http.MethodGet, "/fonts/not-exist.woff2", nil))
	if w3.Code != http.StatusNotFound {
		t.Fatalf("missing font status = %d, want 404", w3.Code)
	}
	if cc := w3.Header().Get("Cache-Control"); cc != "" {
		t.Fatalf("missing font should not set Cache-Control, got %q", cc)
	}

	// 4. /robots.txt 返回 text/plain 且包含 User-agent
	w4 := httptest.NewRecorder()
	r.ServeHTTP(w4, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	if w4.Code != http.StatusOK || !strings.HasPrefix(w4.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("robots.txt status=%d ct=%q", w4.Code, w4.Header().Get("Content-Type"))
	}
	if !strings.Contains(w4.Body.String(), "User-agent: *") {
		t.Fatalf("robots.txt body = %q", w4.Body.String())
	}

	// 5. 普通前端路由仍走 SPA fallback 返回 index.html
	w5 := httptest.NewRecorder()
	r.ServeHTTP(w5, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if w5.Code != http.StatusOK || !strings.Contains(w5.Body.String(), "window.__PANEL_SETTINGS__") {
		t.Fatalf("SPA fallback failed: status=%d body=%q", w5.Code, w5.Body.String())
	}
}

// TestServeStaticDirGzip 验证 ≥1 KiB 的可压缩文本静态资源按 Accept-Encoding 自动 gzip 压缩、
// 缓存与 304 协商，同时 .woff2 二进制不被重复压缩。
func TestServeStaticDirGzip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dist := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dist, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dist, "fonts"), 0o755); err != nil {
		t.Fatal(err)
	}
	bigCSS := strings.Repeat(".awsui_button{color:var(--color-text);padding:8px 16px;}\n", 100)
	if err := os.WriteFile(filepath.Join(dist, "assets", "index.css"), []byte(bigCSS), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeWoff2 := strings.Repeat("WOFF2DATA", 300)
	if err := os.WriteFile(filepath.Join(dist, "fonts", "a.woff2"), []byte(fakeWoff2), 0o644); err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	registerSPADir(r, nil, dist)

	// 1. Accept-Encoding: gzip → 返回压缩后 CSS，解压与原文一致
	req := httptest.NewRequest(http.MethodGet, "/assets/index.css", nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("gzip css status = %d, want 200", w.Code)
	}
	if ce := w.Header().Get("Content-Encoding"); ce != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", ce)
	}
	if vary := w.Header().Get("Vary"); vary != "Accept-Encoding" {
		t.Fatalf("Vary = %q, want Accept-Encoding", vary)
	}
	if w.Body.Len() >= len(bigCSS)/4 {
		t.Fatalf("gzip body too large: %d vs raw %d", w.Body.Len(), len(bigCSS))
	}
	gr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	plain, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || string(plain) != bigCSS {
		t.Fatalf("decompressed css mismatch: err=%v len=%d", err, len(plain))
	}

	// 2. If-None-Match 命中 ETag → 304
	etag := w.Header().Get("ETag")
	req304 := httptest.NewRequest(http.MethodGet, "/assets/index.css", nil)
	req304.Header.Set("Accept-Encoding", "gzip")
	req304.Header.Set("If-None-Match", etag)
	w304 := httptest.NewRecorder()
	r.ServeHTTP(w304, req304)
	if w304.Code != http.StatusNotModified {
		t.Fatalf("304 status = %d, want 304", w304.Code)
	}

	// 3. HEAD 带 gzip → 200 且空体
	reqHead := httptest.NewRequest(http.MethodHead, "/assets/index.css", nil)
	reqHead.Header.Set("Accept-Encoding", "gzip")
	wHead := httptest.NewRecorder()
	r.ServeHTTP(wHead, reqHead)
	if wHead.Code != http.StatusOK || wHead.Header().Get("Content-Encoding") != "gzip" || wHead.Body.Len() != 0 {
		t.Fatalf("HEAD gzip failed: code=%d ce=%q body=%d", wHead.Code, wHead.Header().Get("Content-Encoding"), wHead.Body.Len())
	}

	// 4. 不带 Accept-Encoding → 原文返回 + Vary: Accept-Encoding
	wPlain := httptest.NewRecorder()
	r.ServeHTTP(wPlain, httptest.NewRequest(http.MethodGet, "/assets/index.css", nil))
	if wPlain.Code != http.StatusOK || wPlain.Header().Get("Content-Encoding") != "" || wPlain.Body.String() != bigCSS {
		t.Fatalf("plain css failed: code=%d ce=%q len=%d", wPlain.Code, wPlain.Header().Get("Content-Encoding"), wPlain.Body.Len())
	}
	if wPlain.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("plain css missing Vary: Accept-Encoding")
	}

	// 5. .woff2 即使带 Accept-Encoding: gzip 也不二次压缩
	reqFont := httptest.NewRequest(http.MethodGet, "/fonts/a.woff2", nil)
	reqFont.Header.Set("Accept-Encoding", "gzip")
	wFont := httptest.NewRecorder()
	r.ServeHTTP(wFont, reqFont)
	if wFont.Code != http.StatusOK || wFont.Header().Get("Content-Encoding") != "" || wFont.Body.String() != fakeWoff2 {
		t.Fatalf("woff2 should not be gzipped: code=%d ce=%q", wFont.Code, wFont.Header().Get("Content-Encoding"))
	}
}

