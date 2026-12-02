package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/master/services"
)

// siteAssetInlineThreshold 超过该字节数的 data:image;base64 品牌图标不再直接内联进 HTML / /api/v1/config，
// 而是改写为带内容哈希的 /site-assets/<kind>-<hash>.<ext> 长缓存静态地址，避免首屏 HTML 膨胀与重复传输。
const siteAssetInlineThreshold = 2048

// reSiteAssetName 严格白名单匹配 /site-assets/:name（防路径穿越与任意探测）。
var reSiteAssetName = regexp.MustCompile(`^(logo|favicon)-([0-9a-f]{12})\.(png|webp|jpg|gif|ico|svg)$`)

type decodedSiteAsset struct {
	ContentType string
	Ext         string
	Data        []byte
	Hash        string
}

// decodeSiteImageDataURI 解析白名单内的 data:image/...;base64,... 字符串。
// 不支持的 MIME、非 base64 或解码失败均返回 false（上层按原值兜底）。
func decodeSiteImageDataURI(raw string) (decodedSiteAsset, bool) {
	if !strings.HasPrefix(raw, "data:image/") {
		return decodedSiteAsset{}, false
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return decodedSiteAsset{}, false
	}
	meta := raw[len("data:"):comma]
	if !strings.HasSuffix(meta, ";base64") {
		return decodedSiteAsset{}, false
	}
	mimeType := strings.ToLower(strings.TrimSuffix(meta, ";base64"))
	var ext string
	switch mimeType {
	case "image/png":
		ext = "png"
	case "image/webp":
		ext = "webp"
	case "image/jpeg", "image/jpg":
		mimeType = "image/jpeg"
		ext = "jpg"
	case "image/gif":
		ext = "gif"
	case "image/x-icon", "image/vnd.microsoft.icon":
		ext = "ico"
	case "image/svg+xml":
		ext = "svg"
	default:
		return decodedSiteAsset{}, false
	}

	payload := strings.TrimSpace(raw[comma+1:])
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(data) == 0 {
		return decodedSiteAsset{}, false
	}
	sum := sha256.Sum256(data)
	return decodedSiteAsset{
		ContentType: mimeType,
		Ext:         ext,
		Data:        data,
		Hash:        hex.EncodeToString(sum[:6]), // 12 hex chars (48-bit)
	}, true
}

// resolvePublicSiteAssetURL 将大体积 Base64 品牌图（logo/favicon）转换为内容哈希缓存 URL；
// 普通 URL、空值或极小内联图保持原样，向后完全兼容。
func resolvePublicSiteAssetURL(kind, raw string) string {
	if len(raw) <= siteAssetInlineThreshold {
		return raw
	}
	asset, ok := decodeSiteImageDataURI(raw)
	if !ok {
		return raw
	}
	return "/site-assets/" + kind + "-" + asset.Hash + "." + asset.Ext
}

// ServeSiteAsset GET/HEAD /site-assets/:name —— 从站点设置解码并提供带内容哈希强缓存的 Logo/Favicon。
// 当管理员在设置页更换图标时哈希随之变化，天然完成缓存失效；旧哈希返回 404。
func (d *Deps) ServeSiteAsset(c *gin.Context) {
	m := reSiteAssetName.FindStringSubmatch(c.Param("name"))
	if m == nil || d == nil || d.Site == nil {
		c.Status(http.StatusNotFound)
		return
	}
	kind, reqHash, reqExt := m[1], m[2], m[3]

	site := d.Site.SiteGroup()
	var raw string
	if kind == "logo" {
		raw = site[services.SettingLogo]
	} else {
		raw = site[services.SettingFavicon]
	}
	asset, ok := decodeSiteImageDataURI(raw)
	if !ok || asset.Hash != reqHash || asset.Ext != reqExt {
		c.Status(http.StatusNotFound)
		return
	}

	etag := `"` + asset.Hash + `"`
	c.Header("Cache-Control", immutableCacheControl)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("ETag", etag)
	if asset.Ext == "svg" {
		c.Header("Content-Security-Policy", "sandbox")
	}
	if inm := c.GetHeader("If-None-Match"); inm != "" && strings.Contains(inm, etag) {
		c.Status(http.StatusNotModified)
		return
	}
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Type", asset.ContentType)
		c.Status(http.StatusOK)
		return
	}
	c.Data(http.StatusOK, asset.ContentType, asset.Data)
}
