package services

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// MediaMaxFileBytes 单张图片体积上限（5 MB）。
	MediaMaxFileBytes int64 = 5 << 20
	// MediaMaxTotalBytes 图床目录总容量上限（500 MB）。
	MediaMaxTotalBytes int64 = 500 << 20
	// MediaMaxDimension 单边最大像素数（防超大图片解压炸弹）。
	MediaMaxDimension = 4096
	// MediaMaxPixels 单张图片总像素上限（4096 * 4096）。
	MediaMaxPixels = MediaMaxDimension * MediaMaxDimension
	// MediaURLPrefix 归一化相对 URL 前缀。
	MediaURLPrefix = "/media/"
	// MediaMetaFilename 图床名称/备注清单文件名（与图片同目录，随目录迁移）。
	MediaMetaFilename = "meta.json"
	// MediaMaxNameRunes 单张图片名称/备注最大字符数。
	MediaMaxNameRunes = 120
)

var (
	ErrMediaTooLarge          = errors.New("图片体积超过上限（最大 5 MB）")
	ErrMediaUnsupportedFormat = errors.New("仅支持 PNG、JPEG、WebP、GIF 格式图片")
	ErrMediaInvalidImage      = errors.New("图片内容损坏或无法解析")
	ErrMediaDimensionTooLarge = errors.New("图片分辨率超过上限（最大 4096×4096）")
	ErrMediaQuotaExceeded     = errors.New("图床存储空间已达上限（500 MB），请先清理旧图片")
	ErrMediaNotFound          = errors.New("图片不存在")
	ErrMediaInvalidName       = errors.New("非法图片文件名")

	// 严格白名单文件名：24 位小写十六进制 SHA-256 前缀 + 归一化扩展名。
	mediaFilenameRe = regexp.MustCompile(`^[0-9a-f]{24}\.(png|jpg|webp|gif)$`)
)

// MediaItem 图床单张图片的展示元信息。
type MediaItem struct {
	Filename  string    `json:"filename"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	Ext       string    `json:"ext"`
	MIME      string    `json:"mime"`
	Size      int64     `json:"size"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	CreatedAt time.Time `json:"created_at"`
}

type mediaMetaEntry struct {
	Name string `json:"name,omitempty"`
}

// MediaListResult 图床列表与容量汇总。
type MediaListResult struct {
	Items         []MediaItem `json:"items"`
	TotalCount    int         `json:"total_count"`
	TotalBytes    int64       `json:"total_bytes"`
	MaxTotalBytes int64       `json:"max_total_bytes"`
	MaxFileBytes  int64       `json:"max_file_bytes"`
}

// MediaUploadResult 上传结果。
type MediaUploadResult struct {
	Item         MediaItem `json:"item"`
	Deduplicated bool      `json:"deduplicated"`
}

// MediaService 基于本地目录（data/media/）的管理员图床服务。
// 不引入数据库表，不触发 schema 迁移；文件以内容 SHA-256 前 24 位命名，天然去重。
type MediaService struct {
	dir           string
	maxFileBytes  int64
	maxTotalBytes int64
	mu            sync.Mutex
}

// NewMediaService 初始化图床服务并确保目录存在。
func NewMediaService(dir string) (*MediaService, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("图床目录不能为空")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("创建图床目录失败: %w", err)
	}
	return &MediaService{
		dir:           dir,
		maxFileBytes:  MediaMaxFileBytes,
		maxTotalBytes: MediaMaxTotalBytes,
	}, nil
}

// Dir 返回底层存储目录路径。
func (s *MediaService) Dir() string {
	return s.dir
}

// SetQuotas 供单元测试覆盖容量上限。
func (s *MediaService) SetQuotas(maxFileBytes, maxTotalBytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if maxFileBytes > 0 {
		s.maxFileBytes = maxFileBytes
	}
	if maxTotalBytes > 0 {
		s.maxTotalBytes = maxTotalBytes
	}
}

// Upload 校验、归一化并保存单张图片（name 为可选备注名称，存于同目录 meta.json）。
// PNG/JPEG 使用 Go 标准库重编码以剥离 EXIF 与尾部多义负载（polyglot）；
// GIF 与 WebP 在校验魔数与像素尺寸后原样保存（保留 GIF 动图与 WebP 压缩率）。
func (s *MediaService) Upload(r io.Reader, declaredSize int64, name string) (*MediaUploadResult, error) {
	if declaredSize > s.maxFileBytes {
		return nil, ErrMediaTooLarge
	}

	raw, err := io.ReadAll(io.LimitReader(r, s.maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取图片数据失败: %w", err)
	}
	if int64(len(raw)) > s.maxFileBytes {
		return nil, ErrMediaTooLarge
	}
	if len(raw) < 12 {
		return nil, ErrMediaUnsupportedFormat
	}

	ext, err := detectImageFormat(raw)
	if err != nil {
		return nil, err
	}

	outBytes, width, height, err := validateAndNormalizeImage(raw, ext, s.maxFileBytes)
	if err != nil {
		return nil, err
	}

	cleanName := sanitizeMediaName(name)
	sum := sha256.Sum256(outBytes)
	filename := hex.EncodeToString(sum[:])[:24] + "." + ext
	targetPath := filepath.Join(s.dir, filename)

	s.mu.Lock()
	defer s.mu.Unlock()

	meta := s.loadMetaLocked()

	// 内容哈希已存在：直接复用（去重），不重复占用配额；若原图无名称且本次传入了名称，顺手补写
	if st, statErr := os.Stat(targetPath); statErr == nil && !st.IsDir() {
		existingName := meta[filename].Name
		if existingName == "" && cleanName != "" {
			meta[filename] = mediaMetaEntry{Name: cleanName}
			_ = s.saveMetaLocked(meta)
			existingName = cleanName
		}
		return &MediaUploadResult{
			Item: MediaItem{
				Filename:  filename,
				Name:      existingName,
				URL:       MediaURLPrefix + filename,
				Ext:       ext,
				MIME:      mediaMIME(ext),
				Size:      st.Size(),
				Width:     width,
				Height:    height,
				CreatedAt: st.ModTime().UTC(),
			},
			Deduplicated: true,
		}, nil
	}

	totalBytes, err := s.totalBytesLocked()
	if err != nil {
		return nil, err
	}
	if totalBytes+int64(len(outBytes)) > s.maxTotalBytes {
		return nil, ErrMediaQuotaExceeded
	}

	if err := atomicWriteFile(s.dir, targetPath, outBytes); err != nil {
		return nil, err
	}

	if cleanName != "" {
		meta[filename] = mediaMetaEntry{Name: cleanName}
		if err := s.saveMetaLocked(meta); err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC()
	if st, statErr := os.Stat(targetPath); statErr == nil {
		now = st.ModTime().UTC()
	}

	return &MediaUploadResult{
		Item: MediaItem{
			Filename:  filename,
			Name:      cleanName,
			URL:       MediaURLPrefix + filename,
			Ext:       ext,
			MIME:      mediaMIME(ext),
			Size:      int64(len(outBytes)),
			Width:     width,
			Height:    height,
			CreatedAt: now,
		},
		Deduplicated: false,
	}, nil
}

// List 列出图床目录内全部合法图片，按修改时间倒序排列。
func (s *MediaService) List() (*MediaListResult, error) {
	s.mu.Lock()
	meta := s.loadMetaLocked()
	s.mu.Unlock()

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("读取图床目录失败: %w", err)
	}

	items := make([]MediaItem, 0, len(entries))
	var totalBytes int64

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !mediaFilenameRe.MatchString(name) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		ext := strings.TrimPrefix(filepath.Ext(name), ".")
		w, h := readImageDimensionsFromFile(filepath.Join(s.dir, name), ext)
		size := info.Size()
		totalBytes += size
		items = append(items, MediaItem{
			Filename:  name,
			Name:      meta[name].Name,
			URL:       MediaURLPrefix + name,
			Ext:       ext,
			MIME:      mediaMIME(ext),
			Size:      size,
			Width:     w,
			Height:    h,
			CreatedAt: info.ModTime().UTC(),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		}
		return items[i].Filename < items[j].Filename
	})

	return &MediaListResult{
		Items:         items,
		TotalCount:    len(items),
		TotalBytes:    totalBytes,
		MaxTotalBytes: s.maxTotalBytes,
		MaxFileBytes:  s.maxFileBytes,
	}, nil
}

// Rename 更新指定图片的名称/备注（存入 meta.json，不改动磁盘文件名与外链 URL）。
func (s *MediaService) Rename(filename, name string) (*MediaItem, error) {
	if !mediaFilenameRe.MatchString(filename) {
		return nil, ErrMediaInvalidName
	}
	cleanName := sanitizeMediaName(name)

	s.mu.Lock()
	defer s.mu.Unlock()

	fullPath := filepath.Join(s.dir, filename)
	st, err := os.Stat(fullPath)
	if err != nil || st.IsDir() {
		return nil, ErrMediaNotFound
	}

	meta := s.loadMetaLocked()
	if cleanName == "" {
		delete(meta, filename)
	} else {
		meta[filename] = mediaMetaEntry{Name: cleanName}
	}
	if err := s.saveMetaLocked(meta); err != nil {
		return nil, err
	}

	ext := strings.TrimPrefix(filepath.Ext(filename), ".")
	w, h := readImageDimensionsFromFile(fullPath, ext)
	return &MediaItem{
		Filename:  filename,
		Name:      cleanName,
		URL:       MediaURLPrefix + filename,
		Ext:       ext,
		MIME:      mediaMIME(ext),
		Size:      st.Size(),
		Width:     w,
		Height:    h,
		CreatedAt: st.ModTime().UTC(),
	}, nil
}

// Delete 删除指定图片文件，并同步清理 meta.json 中对应的备注条目。
func (s *MediaService) Delete(filename string) error {
	if !mediaFilenameRe.MatchString(filename) {
		return ErrMediaInvalidName
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	err := os.Remove(filepath.Join(s.dir, filename))
	if err != nil {
		if os.IsNotExist(err) {
			return ErrMediaNotFound
		}
		return fmt.Errorf("删除图片失败: %w", err)
	}

	meta := s.loadMetaLocked()
	if _, exists := meta[filename]; exists {
		delete(meta, filename)
		_ = s.saveMetaLocked(meta)
	}
	return nil
}

func (s *MediaService) metaPath() string {
	return filepath.Join(s.dir, MediaMetaFilename)
}

func (s *MediaService) loadMetaLocked() map[string]mediaMetaEntry {
	data, err := os.ReadFile(s.metaPath())
	if err != nil || len(data) == 0 {
		return map[string]mediaMetaEntry{}
	}
	var out map[string]mediaMetaEntry
	if err := json.Unmarshal(data, &out); err != nil || out == nil {
		return map[string]mediaMetaEntry{}
	}
	return out
}

func (s *MediaService) saveMetaLocked(meta map[string]mediaMetaEntry) error {
	encoded, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化图床元数据失败: %w", err)
	}
	return atomicWriteFile(s.dir, s.metaPath(), encoded)
}

func sanitizeMediaName(raw string) string {
	// 去掉首尾空白与换行/控制字符，并截断到最大字符数
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(s) > MediaMaxNameRunes {
		runes := []rune(s)
		s = string(runes[:MediaMaxNameRunes])
	}
	return s
}

// ResolveFile 校验白名单文件名并返回安全的本地绝对/相对路径与 MIME 类型。
func (s *MediaService) ResolveFile(filename string) (string, string, error) {
	if !mediaFilenameRe.MatchString(filename) {
		return "", "", ErrMediaNotFound
	}
	fullPath := filepath.Join(s.dir, filename)
	st, err := os.Stat(fullPath)
	if err != nil || st.IsDir() {
		return "", "", ErrMediaNotFound
	}
	ext := strings.TrimPrefix(filepath.Ext(filename), ".")
	return fullPath, mediaMIME(ext), nil
}

func (s *MediaService) totalBytesLocked() (int64, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0, fmt.Errorf("统计图床空间失败: %w", err)
	}
	var total int64
	for _, e := range entries {
		if e.IsDir() || !mediaFilenameRe.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil {
			total += info.Size()
		}
	}
	return total, nil
}

func atomicWriteFile(dir, targetPath string, data []byte) error {
	tmp, err := os.CreateTemp(dir, ".media-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入图片文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时文件失败: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o640); err != nil {
		return fmt.Errorf("设置图片权限失败: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("落盘图片文件失败: %w", err)
	}
	cleanup = false
	return nil
}

func detectImageFormat(raw []byte) (string, error) {
	if len(raw) >= 8 && bytes.Equal(raw[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "png", nil
	}
	if len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff {
		return "jpg", nil
	}
	if len(raw) >= 6 && (bytes.Equal(raw[:6], []byte("GIF87a")) || bytes.Equal(raw[:6], []byte("GIF89a"))) {
		return "gif", nil
	}
	if len(raw) >= 12 && bytes.Equal(raw[:4], []byte("RIFF")) && bytes.Equal(raw[8:12], []byte("WEBP")) {
		return "webp", nil
	}
	return "", ErrMediaUnsupportedFormat
}

func checkDimensions(w, h int) error {
	if w <= 0 || h <= 0 {
		return ErrMediaInvalidImage
	}
	if w > MediaMaxDimension || h > MediaMaxDimension || int64(w)*int64(h) > MediaMaxPixels {
		return ErrMediaDimensionTooLarge
	}
	return nil
}

func validateAndNormalizeImage(raw []byte, ext string, maxBytes int64) ([]byte, int, int, error) {
	switch ext {
	case "png":
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return nil, 0, 0, ErrMediaInvalidImage
		}
		if err := checkDimensions(cfg.Width, cfg.Height); err != nil {
			return nil, 0, 0, err
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, 0, 0, ErrMediaInvalidImage
		}
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&buf, img); err != nil {
			return nil, 0, 0, ErrMediaInvalidImage
		}
		if int64(buf.Len()) > maxBytes {
			return nil, 0, 0, ErrMediaTooLarge
		}
		return buf.Bytes(), cfg.Width, cfg.Height, nil

	case "jpg":
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return nil, 0, 0, ErrMediaInvalidImage
		}
		if err := checkDimensions(cfg.Width, cfg.Height); err != nil {
			return nil, 0, 0, err
		}
		img, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, 0, 0, ErrMediaInvalidImage
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, 0, 0, ErrMediaInvalidImage
		}
		if int64(buf.Len()) > maxBytes {
			return nil, 0, 0, ErrMediaTooLarge
		}
		return buf.Bytes(), cfg.Width, cfg.Height, nil

	case "gif":
		cfg, err := gif.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return nil, 0, 0, ErrMediaInvalidImage
		}
		if err := checkDimensions(cfg.Width, cfg.Height); err != nil {
			return nil, 0, 0, err
		}
		return raw, cfg.Width, cfg.Height, nil

	case "webp":
		w, h, err := parseWebPDimensions(raw)
		if err != nil {
			return nil, 0, 0, ErrMediaInvalidImage
		}
		if err := checkDimensions(w, h); err != nil {
			return nil, 0, 0, err
		}
		return raw, w, h, nil

	default:
		return nil, 0, 0, ErrMediaUnsupportedFormat
	}
}

// parseWebPDimensions 按 RFC 9649 解析 RIFF/WEBP 的 VP8 / VP8L / VP8X 头部像素尺寸（零外部依赖）。
func parseWebPDimensions(raw []byte) (int, int, error) {
	if len(raw) < 30 || !bytes.Equal(raw[:4], []byte("RIFF")) || !bytes.Equal(raw[8:12], []byte("WEBP")) {
		return 0, 0, ErrMediaInvalidImage
	}
	chunkType := string(raw[12:16])
	chunkSize := int(binary.LittleEndian.Uint32(raw[16:20]))
	payload := raw[20:]
	if chunkSize <= 0 || len(payload) < 10 {
		return 0, 0, ErrMediaInvalidImage
	}

	switch chunkType {
	case "VP8X":
		// 24-bit little-endian canvas width-1 at [4..6], height-1 at [7..9]
		w := 1 + (int(payload[4]) | int(payload[5])<<8 | int(payload[6])<<16)
		h := 1 + (int(payload[7]) | int(payload[8])<<8 | int(payload[9])<<16)
		return w, h, nil

	case "VP8L":
		if payload[0] != 0x2f {
			return 0, 0, ErrMediaInvalidImage
		}
		bits := binary.LittleEndian.Uint32(payload[1:5])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, nil

	case "VP8 ":
		// Keyframe bit must be 0, followed by 3-byte start code 0x9d 0x01 0x2a
		if payload[0]&1 != 0 || payload[3] != 0x9d || payload[4] != 0x01 || payload[5] != 0x2a {
			return 0, 0, ErrMediaInvalidImage
		}
		w := int(binary.LittleEndian.Uint16(payload[6:8]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(payload[8:10]) & 0x3fff)
		return w, h, nil

	default:
		return 0, 0, ErrMediaInvalidImage
	}
}

func readImageDimensionsFromFile(path, ext string) (int, int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()

	if ext == "webp" {
		var hdr [64]byte
		n, _ := io.ReadFull(f, hdr[:])
		if n >= 30 {
			w, h, err := parseWebPDimensions(hdr[:n])
			if err == nil {
				return w, h
			}
		}
		return 0, 0
	}

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

func mediaMIME(ext string) string {
	switch ext {
	case "png":
		return "image/png"
	case "jpg":
		return "image/jpeg"
	case "webp":
		return "image/webp"
	case "gif":
		return "image/gif"
	default:
		return "application/octet-stream"
	}
}
