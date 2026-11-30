package services

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 16, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 200, G: 80, B: 40, A: 255})
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}))
	return buf.Bytes()
}

func makeTestGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	var buf bytes.Buffer
	require.NoError(t, gif.Encode(&buf, img, nil))
	return buf.Bytes()
}

func makeTestWebPVP8L(w, h int) []byte {
	// Minimal valid RIFF + WEBP + VP8L header (width-1 in bits 0..13, height-1 in bits 14..27)
	payload := make([]byte, 16)
	payload[0] = 0x2f
	bits := uint32((w-1)&0x3fff) | (uint32((h-1)&0x3fff) << 14)
	binary.LittleEndian.PutUint32(payload[1:5], bits)

	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(4+8+len(payload)))
	buf.WriteString("WEBP")
	buf.WriteString("VP8L")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(payload)))
	buf.Write(payload)
	return buf.Bytes()
}

func TestMediaService_UploadStripsPolyglotAndDeduplicates(t *testing.T) {
	svc, err := NewMediaService(t.TempDir())
	require.NoError(t, err)

	pngBytes := makeTestPNG(t, 32, 24)
	polyglot := append(append([]byte{}, pngBytes...), []byte("PK\x03\x04source_code.zip-secret-payload")...)

	res1, err := svc.Upload(bytes.NewReader(polyglot), int64(len(polyglot)), " 首页横幅\n ")
	require.NoError(t, err)
	require.False(t, res1.Deduplicated)
	require.Equal(t, "首页横幅", res1.Item.Name)
	require.Equal(t, "png", res1.Item.Ext)
	require.Equal(t, "image/png", res1.Item.MIME)
	require.Equal(t, 32, res1.Item.Width)
	require.Equal(t, 24, res1.Item.Height)
	require.Equal(t, "/media/"+res1.Item.Filename, res1.Item.URL)

	// 验证落盘文件已剥离尾部 ZIP 载荷
	fullPath, mimeType, err := svc.ResolveFile(res1.Item.Filename)
	require.NoError(t, err)
	require.Equal(t, "image/png", mimeType)
	stored, err := os.ReadFile(fullPath)
	require.NoError(t, err)
	require.NotContains(t, string(stored), "source_code.zip")

	// 再次上传相同内容触发去重，复用同一文件名并保留原名称
	res2, err := svc.Upload(bytes.NewReader(pngBytes), int64(len(pngBytes)), "新名称不应覆盖")
	require.NoError(t, err)
	require.True(t, res2.Deduplicated)
	require.Equal(t, res1.Item.Filename, res2.Item.Filename)
	require.Equal(t, "首页横幅", res2.Item.Name)

	// 支持事后重命名且不改变 URL
	renamed, err := svc.Rename(res1.Item.Filename, "新版首页横幅")
	require.NoError(t, err)
	require.Equal(t, "新版首页横幅", renamed.Name)
	require.Equal(t, res1.Item.URL, renamed.URL)

	list, err := svc.List()
	require.NoError(t, err)
	require.Equal(t, 1, list.TotalCount)
	require.Equal(t, "新版首页横幅", list.Items[0].Name)
	require.Equal(t, res1.Item.Size, list.TotalBytes)
}

func TestMediaService_FormatsAndDelete(t *testing.T) {
	svc, err := NewMediaService(t.TempDir())
	require.NoError(t, err)

	jpgBytes := makeTestJPEG(t, 40, 30)
	rJpg, err := svc.Upload(bytes.NewReader(jpgBytes), int64(len(jpgBytes)), "教程截图")
	require.NoError(t, err)
	require.Equal(t, "jpg", rJpg.Item.Ext)
	require.Equal(t, 40, rJpg.Item.Width)
	require.Equal(t, 30, rJpg.Item.Height)

	gifBytes := makeTestGIF(t, 16, 16)
	rGif, err := svc.Upload(bytes.NewReader(gifBytes), int64(len(gifBytes)), "")
	require.NoError(t, err)
	require.Equal(t, "gif", rGif.Item.Ext)

	webpBytes := makeTestWebPVP8L(640, 360)
	rWebp, err := svc.Upload(bytes.NewReader(webpBytes), int64(len(webpBytes)), "封面")
	require.NoError(t, err)
	require.Equal(t, "webp", rWebp.Item.Ext)
	require.Equal(t, 640, rWebp.Item.Width)
	require.Equal(t, 360, rWebp.Item.Height)

	list, err := svc.List()
	require.NoError(t, err)
	require.Equal(t, 3, list.TotalCount)

	require.NoError(t, svc.Delete(rJpg.Item.Filename))
	require.ErrorIs(t, svc.Delete(rJpg.Item.Filename), ErrMediaNotFound)

	_, _, err = svc.ResolveFile(rJpg.Item.Filename)
	require.ErrorIs(t, err, ErrMediaNotFound)
}

func TestMediaService_SecurityRejections(t *testing.T) {
	dir := t.TempDir()
	svc, err := NewMediaService(dir)
	require.NoError(t, err)

	// 1. 拒绝 SVG（防同源存储型 XSS）
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	_, err = svc.Upload(bytes.NewReader(svg), int64(len(svg)), "")
	require.ErrorIs(t, err, ErrMediaUnsupportedFormat)

	// 2. 拒绝路径穿越与非哈希文件名
	require.ErrorIs(t, svc.Delete("../panel.db"), ErrMediaInvalidName)
	require.ErrorIs(t, svc.Delete("evil.png"), ErrMediaInvalidName)
	_, err = svc.Rename("../panel.db", "x")
	require.ErrorIs(t, err, ErrMediaInvalidName)
	_, _, err = svc.ResolveFile("../panel.db")
	require.ErrorIs(t, err, ErrMediaNotFound)

	// 3. 拒绝超大 WebP 尺寸声明
	hugeWebp := makeTestWebPVP8L(5000, 5000)
	_, err = svc.Upload(bytes.NewReader(hugeWebp), int64(len(hugeWebp)), "")
	require.ErrorIs(t, err, ErrMediaDimensionTooLarge)

	// 4. 单文件超限与总配额超限
	svc.SetQuotas(100, 150)
	pngBytes := makeTestPNG(t, 32, 32)
	_, err = svc.Upload(bytes.NewReader(pngBytes), int64(len(pngBytes)), "")
	require.ErrorIs(t, err, ErrMediaTooLarge)

	svc.SetQuotas(1024*1024, 10)
	_, err = svc.Upload(bytes.NewReader(pngBytes), int64(len(pngBytes)), "")
	require.ErrorIs(t, err, ErrMediaQuotaExceeded)

	// 确认目录中没有残留临时文件
	entries, err := os.ReadDir(filepath.Clean(dir))
	require.NoError(t, err)
	require.Empty(t, entries)
}
