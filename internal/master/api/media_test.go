package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/acdc-awa/xpanel/internal/master/services"
)

func TestAdminMediaUploadServeAndDelete(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, err := services.NewMediaService(t.TempDir())
	require.NoError(t, err)

	deps := &Deps{Media: svc}
	r := gin.New()
	r.GET("/api/v1/admin/media", deps.AdminListMedia)
	r.POST("/api/v1/admin/media/upload", deps.AdminUploadMedia)
	r.PATCH("/api/v1/admin/media/:filename", deps.AdminRenameMedia)
	r.DELETE("/api/v1/admin/media/:filename", deps.AdminDeleteMedia)
	r.GET("/media/:filename", deps.ServeMedia)

	// 1. 构造合法 PNG 并通过 multipart 上传（附带名称）
	img := image.NewRGBA(image.Rect(0, 0, 20, 10))
	img.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	var pngBuf bytes.Buffer
	require.NoError(t, png.Encode(&pngBuf, img))

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	require.NoError(t, mw.WriteField("name", "客户端教程图1"))
	part, err := mw.CreateFormFile("file", "demo.png")
	require.NoError(t, err)
	_, err = part.Write(pngBuf.Bytes())
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/media/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	var uploadResp struct {
		Code int                        `json:"code"`
		Data services.MediaUploadResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &uploadResp))
	require.Equal(t, 0, uploadResp.Code)
	require.NotEmpty(t, uploadResp.Data.Item.Filename)
	require.Equal(t, "客户端教程图1", uploadResp.Data.Item.Name)
	require.Equal(t, "/media/"+uploadResp.Data.Item.Filename, uploadResp.Data.Item.URL)

	// 2. 重命名接口测试
	renameReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/media/"+uploadResp.Data.Item.Filename, bytes.NewBufferString(`{"name":"Clash 导入截图"}`))
	renameReq.Header.Set("Content-Type", "application/json")
	wRename := httptest.NewRecorder()
	r.ServeHTTP(wRename, renameReq)
	require.Equal(t, http.StatusOK, wRename.Code)
	require.Contains(t, wRename.Body.String(), "Clash 导入截图")

	// 2. 公开访问 /media/:filename，校安全响应头
	wServe := httptest.NewRecorder()
	r.ServeHTTP(wServe, httptest.NewRequest(http.MethodGet, uploadResp.Data.Item.URL, nil))
	require.Equal(t, http.StatusOK, wServe.Code)
	require.Equal(t, "image/png", wServe.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", wServe.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "default-src 'none'; sandbox", wServe.Header().Get("Content-Security-Policy"))
	require.Contains(t, wServe.Header().Get("Cache-Control"), "immutable")

	// 3. 列表查询
	wList := httptest.NewRecorder()
	r.ServeHTTP(wList, httptest.NewRequest(http.MethodGet, "/api/v1/admin/media", nil))
	require.Equal(t, http.StatusOK, wList.Code)

	// 4. 删除后公开访问返回 404
	wDel := httptest.NewRecorder()
	r.ServeHTTP(wDel, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/media/"+uploadResp.Data.Item.Filename, nil))
	require.Equal(t, http.StatusOK, wDel.Code)

	wGone := httptest.NewRecorder()
	r.ServeHTTP(wGone, httptest.NewRequest(http.MethodGet, uploadResp.Data.Item.URL, nil))
	require.Equal(t, http.StatusNotFound, wGone.Code)
}
