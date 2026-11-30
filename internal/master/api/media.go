package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// AdminListMedia GET /api/v1/admin/media —— 列出图床图片与容量统计。
func (d *Deps) AdminListMedia(c *gin.Context) {
	if d.Media == nil {
		util.Fail(c, http.StatusServiceUnavailable, "图床服务未初始化")
		return
	}
	res, err := d.Media.List()
	if err != nil {
		util.Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	util.OK(c, res)
}

// AdminUploadMedia POST /api/v1/admin/media/upload —— 管理员上传单张图片（multipart 字段 file）。
func (d *Deps) AdminUploadMedia(c *gin.Context) {
	if d.Media == nil {
		util.Fail(c, http.StatusServiceUnavailable, "图床服务未初始化")
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		util.Fail(c, http.StatusBadRequest, "请选择要上传的图片文件（字段名 file）")
		return
	}
	f, err := fh.Open()
	if err != nil {
		util.Fail(c, http.StatusBadRequest, "无法读取上传的图片文件")
		return
	}
	defer f.Close()

	res, err := d.Media.Upload(f, fh.Size, c.PostForm("name"))
	if err != nil {
		switch {
		case errors.Is(err, services.ErrMediaTooLarge):
			util.Fail(c, http.StatusRequestEntityTooLarge, err.Error())
		case errors.Is(err, services.ErrMediaUnsupportedFormat),
			errors.Is(err, services.ErrMediaInvalidImage),
			errors.Is(err, services.ErrMediaDimensionTooLarge):
			util.Fail(c, http.StatusBadRequest, err.Error())
		case errors.Is(err, services.ErrMediaQuotaExceeded):
			util.Fail(c, http.StatusInsufficientStorage, err.Error())
		default:
			util.Fail(c, http.StatusInternalServerError, "图片上传失败")
		}
		return
	}
	util.OK(c, res)
}

// AdminRenameMedia PATCH /api/v1/admin/media/:filename —— 更新图片名称/备注（不改变 URL）。
func (d *Deps) AdminRenameMedia(c *gin.Context) {
	if d.Media == nil {
		util.Fail(c, http.StatusServiceUnavailable, "图床服务未初始化")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	item, err := d.Media.Rename(c.Param("filename"), req.Name)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrMediaInvalidName):
			util.Fail(c, http.StatusBadRequest, err.Error())
		case errors.Is(err, services.ErrMediaNotFound):
			util.Fail(c, http.StatusNotFound, err.Error())
		default:
			util.Fail(c, http.StatusInternalServerError, "更新图片名称失败")
		}
		return
	}
	util.OK(c, item)
}

// AdminDeleteMedia DELETE /api/v1/admin/media/:filename —— 删除图床图片。
func (d *Deps) AdminDeleteMedia(c *gin.Context) {
	if d.Media == nil {
		util.Fail(c, http.StatusServiceUnavailable, "图床服务未初始化")
		return
	}
	filename := c.Param("filename")
	if err := d.Media.Delete(filename); err != nil {
		switch {
		case errors.Is(err, services.ErrMediaInvalidName):
			util.Fail(c, http.StatusBadRequest, err.Error())
		case errors.Is(err, services.ErrMediaNotFound):
			util.Fail(c, http.StatusNotFound, err.Error())
		default:
			util.Fail(c, http.StatusInternalServerError, "删除图片失败")
		}
		return
	}
	util.OK(c, gin.H{"deleted": true, "filename": filename})
}

// ServeMedia GET /media/:filename —— 公开只读访问图床图片（强制安全响应头与长缓存）。
func (d *Deps) ServeMedia(c *gin.Context) {
	if d.Media == nil {
		c.Status(http.StatusNotFound)
		return
	}
	fullPath, mimeType, err := d.Media.ResolveFile(c.Param("filename"))
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Content-Type", mimeType)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.File(fullPath)
}
