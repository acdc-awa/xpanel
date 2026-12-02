package api

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
)

func TestResolvePublicSiteAssetURLAndServe(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 1. 小于阈值（≤ 2 KiB）保持原样，向后兼容现有内联小图标与测试样例
	small := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("tiny-png"))
	if got := resolvePublicSiteAssetURL("logo", small); got != small {
		t.Fatalf("small data URI should stay inline, got %q", got)
	}
	// 普通 URL 保持原样
	if got := resolvePublicSiteAssetURL("logo", "/media/abc.webp"); got != "/media/abc.webp" {
		t.Fatalf("normal URL should stay unchanged, got %q", got)
	}

	// 2. 大体积 Base64（> 2 KiB）自动改写为带内容哈希的 /site-assets/ URL
	rawPNG := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte("A"), 3000)...)
	largeLogo := "data:image/png;base64," + base64.StdEncoding.EncodeToString(rawPNG)
	rawSVG := append([]byte("<svg xmlns='http://www.w3.org/2000/svg'>"), bytes.Repeat([]byte(" "), 2500)...)
	rawSVG = append(rawSVG, []byte("</svg>")...)
	largeFavicon := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(rawSVG)

	logoURL := resolvePublicSiteAssetURL("logo", largeLogo)
	if !strings.HasPrefix(logoURL, "/site-assets/logo-") || !strings.HasSuffix(logoURL, ".png") {
		t.Fatalf("unexpected rewritten logo URL: %q", logoURL)
	}
	faviconURL := resolvePublicSiteAssetURL("favicon", largeFavicon)
	if !strings.HasPrefix(faviconURL, "/site-assets/favicon-") || !strings.HasSuffix(faviconURL, ".svg") {
		t.Fatalf("unexpected rewritten favicon URL: %q", faviconURL)
	}

	// 3. injectSiteHead 不再把大体积 Base64 塞进 HTML
	out := injectSiteHead("<!DOCTYPE html><html><head><title>X</title></head><body></body></html>", map[string]string{
		services.SettingLogo:    largeLogo,
		services.SettingFavicon: largeFavicon,
	})
	if strings.Contains(out, "data:image/") {
		t.Fatalf("large data URI leaked into HTML (len=%d)", len(out))
	}
	if !strings.Contains(out, `<link rel="icon" href="`+faviconURL+`">`) {
		t.Fatalf("rewritten favicon link missing in HTML: %s", out)
	}
	if !strings.Contains(out, logoURL) {
		t.Fatalf("rewritten logo URL missing in __PANEL_SETTINGS__: %s", out)
	}

	// 4. 端到端 HTTP 验证 ServeSiteAsset（200 / Cache-Control / ETag / 304 / HEAD / SVG sandbox / 错误哈希 404）
	gdb, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	if err := gdb.AutoMigrate(&models.Setting{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	siteSvc := services.NewSiteService(gdb)
	if err := siteSvc.SetSiteGroup(map[string]string{
		services.SettingLogo:    largeLogo,
		services.SettingFavicon: largeFavicon,
	}); err != nil {
		t.Fatalf("SetSiteGroup: %v", err)
	}
	deps := &Deps{DB: gdb, Site: siteSvc}
	r := gin.New()
	r.GET("/site-assets/:name", deps.ServeSiteAsset)
	r.HEAD("/site-assets/:name", deps.ServeSiteAsset)

	// GET logo
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, logoURL, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET logo status = %d, want 200", w.Code)
	}
	if !bytes.Equal(w.Body.Bytes(), rawPNG) {
		t.Fatalf("GET logo bytes mismatch (got %d, want %d)", w.Body.Len(), len(rawPNG))
	}
	if cc := w.Header().Get("Cache-Control"); cc != immutableCacheControl {
		t.Fatalf("Cache-Control = %q, want %q", cc, immutableCacheControl)
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", ct)
	}
	if nosniff := w.Header().Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", nosniff)
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("ETag should not be empty")
	}

	// If-None-Match → 304
	req304 := httptest.NewRequest(http.MethodGet, logoURL, nil)
	req304.Header.Set("If-None-Match", etag)
	w304 := httptest.NewRecorder()
	r.ServeHTTP(w304, req304)
	if w304.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match status = %d, want 304", w304.Code)
	}

	// HEAD logo
	wHead := httptest.NewRecorder()
	r.ServeHTTP(wHead, httptest.NewRequest(http.MethodHead, logoURL, nil))
	if wHead.Code != http.StatusOK || wHead.Body.Len() != 0 {
		t.Fatalf("HEAD status=%d bodyLen=%d", wHead.Code, wHead.Body.Len())
	}

	// SVG favicon 必须带 sandbox CSP
	wSVG := httptest.NewRecorder()
	r.ServeHTTP(wSVG, httptest.NewRequest(http.MethodGet, faviconURL, nil))
	if wSVG.Code != http.StatusOK || wSVG.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("SVG status=%d csp=%q", wSVG.Code, wSVG.Header().Get("Content-Security-Policy"))
	}

	// 旧哈希 / 非法名称 → 404
	for _, bad := range []string{
		"/site-assets/logo-000000000000.png",
		"/site-assets/logo-deadbeef1234.webp",
		"/site-assets/other-000000000000.png",
		"/site-assets/..%2Fetc%2Fpasswd",
	} {
		wb := httptest.NewRecorder()
		r.ServeHTTP(wb, httptest.NewRequest(http.MethodGet, bad, nil))
		if wb.Code != http.StatusNotFound {
			t.Fatalf("bad path %q status = %d, want 404", bad, wb.Code)
		}
	}
}
