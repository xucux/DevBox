package lanchat

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/gfx"
)

const (
	maxIncomingFileSize  = 4 << 30
	imageCompressSize    = 300 << 10
	imageCompressDim     = 1920
	thumbMaxDim          = 320
	thumbMaxBytes        = 96 << 10
	thumbGenerateQuality = 80
)

// preparedFile 是发送前准备好的文件信息。
type preparedFile struct {
	Path   string
	Name   string
	Size   int64
	MIME   string
	SHA256 string
	Width  int
	Height int
	Thumb  []byte
	Temp   bool
}

// prepareOutgoingFile 读取文件；图片会按需压缩并生成缩略图。
func prepareOutgoingFile(path, tmpDir string, wantImage bool) (preparedFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return preparedFile{}, fmt.Errorf("读取文件失败: %w", err)
	}
	if info.IsDir() {
		return preparedFile{}, fmt.Errorf("不能发送文件夹")
	}
	if info.Size() > maxIncomingFileSize {
		return preparedFile{}, fmt.Errorf("文件超过 4GB 上限")
	}

	name := sanitizeFileName(filepath.Base(path))
	source := path
	copied := false
	// 微信 RWTemp / 系统临时目录里的文件随时会被宿主清理：发出去之前先拷一份到
	// DevBox 自己的 tmp。否则「消息发出去时文件还在、对方点接收时路径已不存在」，
	// 发送方只能报 open <对方看不到的本机路径> 的错误（接收方看到一串英文路径）。
	if isVolatileSourcePath(path, tmpDir) {
		target, copyErr := copySourceToTmp(path, tmpDir, name)
		if copyErr != nil {
			return preparedFile{}, fmt.Errorf("读取文件失败: %w", copyErr)
		}
		source, copied = target, true
	}

	out := preparedFile{Path: source, Name: name, Size: info.Size(), Temp: copied}
	if wantImage {
		prepared, imageErr := prepareImage(source, tmpDir, name)
		if imageErr == nil {
			if copied {
				if prepared.Path == source {
					// 图片原样发送：LocalPath 指向我们自己的临时副本，销毁时可删。
					prepared.Temp = true
				} else {
					// 压缩后换了新文件，源临时副本不再需要。
					_ = os.Remove(source)
				}
			}
			return prepared, nil
		}
		// 图片解码失败时按普通文件发送，避免用户选错扩展名就发不出去。
	}
	out.MIME = mimeForPath(source)
	hash, size, err := hashFile(source)
	if err != nil {
		return preparedFile{}, err
	}
	out.SHA256 = hash
	out.Size = size
	return out, nil
}

// isVolatileSourcePath 判断文件是否位于会被其它程序随时清理的临时目录。
//
// 只看路径段与系统临时目录：ownTmpDir 是 DevBox 自己的缓存目录，粘贴/涂鸦/H5
// 上传再走 prepareOutgoingFile 时不能再复制一份。
func isVolatileSourcePath(path, ownTmpDir string) bool {
	clean := filepath.Clean(path)
	if ownTmpDir != "" && pathWithinDir(clean, filepath.Clean(ownTmpDir)) {
		return false
	}
	if tmp := os.TempDir(); tmp != "" && pathWithinDir(clean, filepath.Clean(tmp)) {
		return true
	}
	for _, seg := range strings.Split(clean, string(filepath.Separator)) {
		switch strings.ToLower(seg) {
		case "temp", "tmp", "rwtemp":
			return true
		}
	}
	return false
}

// pathWithinDir 报告 path 是否就在 dir 之下（含 dir 本身）。
func pathWithinDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// copySourceToTmp 把源文件复制到 DevBox 的临时目录，保留扩展名以便 MIME 判定。
func copySourceToTmp(path, tmpDir, name string) (string, error) {
	in, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	out, err := os.CreateTemp(tmpDir, "send-"+shortHash(path)+"-*"+ext)
	if err != nil {
		return "", err
	}
	target := out.Name()
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(target)
		return "", err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(target)
		return "", err
	}
	return target, nil
}

func prepareImage(path, tmpDir, name string) (preparedFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return preparedFile{}, err
	}
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return preparedFile{}, err
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return preparedFile{}, fmt.Errorf("图片尺寸无效")
	}

	// Path 必须先指向原图：只有触发压缩时才会改成 tmp 里的副本。
	// 少了这一步，小图（不超过 300KB 且长边不超过 1920）会在 hashFile 收到空路径后
	// 报「打开文件失败」，整条图片链路退回普通文件——尺寸、缩略图全丢。
	out := preparedFile{Path: path, Width: width, Height: height, Name: name}
	out.Temp = false
	// GIF 原样发送：重编码成 JPEG 会把动图压成一张静态图。
	// 缩略图仍取首帧，供待发送条和未下载时的占位使用。
	preserve := format == "gif"
	if !preserve && (len(raw) > imageCompressSize || max(width, height) > imageCompressDim) {
		scaled := fitImage(img, imageCompressDim)
		encoded := encodeJPEG(scaled, 82)
		if len(encoded) > 0 {
			target := filepath.Join(tmpDir, "send-"+shortHash(path)+".jpg")
			if err := os.MkdirAll(tmpDir, 0o755); err == nil {
				if err := os.WriteFile(target, encoded, 0o644); err == nil {
					out.Path = target
					out.Temp = true
					out.Name = strings.TrimSuffix(name, filepath.Ext(name)) + ".jpg"
				}
			}
		}
	}

	out.Thumb = makeThumb(img)
	hash, size, err := hashFile(out.Path)
	if err != nil {
		return preparedFile{}, err
	}
	out.SHA256 = hash
	out.Size = size
	out.MIME = mimeForPath(out.Path)
	if preserve {
		out.MIME = "image/gif"
	} else if out.MIME == "" {
		if format == "jpeg" || format == "jpg" {
			out.MIME = "image/jpeg"
		} else {
			out.MIME = "image/" + format
		}
	}
	return out, nil
}

func makeThumb(img image.Image) []byte {
	thumb := fitImage(img, thumbMaxDim)
	data := encodeJPEG(thumb, thumbGenerateQuality)
	if len(data) > thumbMaxBytes {
		thumb = fitImage(img, 220)
		data = encodeJPEG(thumb, 70)
	}
	if len(data) > thumbMaxBytes {
		return nil
	}
	return data
}

func fitImage(img image.Image, maxDim int) image.Image {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= maxDim && height <= maxDim {
		return img
	}
	if width >= height {
		newHeight := max(height*maxDim/width, 1)
		return resizeBilinear(img, maxDim, newHeight)
	}
	newWidth := max(width*maxDim/height, 1)
	return resizeBilinear(img, newWidth, maxDim)
}

func encodeJPEG(img image.Image, quality int) []byte {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil
	}
	return buf.Bytes()
}

// decodeThumbBitmap 把 JPEG/PNG 缩略图转成保留宽高比的位图。
func decodeThumbBitmap(data []byte, maxDim int) *gfx.Bitmap {
	if len(data) == 0 {
		return nil
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		img, err = png.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil
	}
	return bitmapFromImage(img, maxDim)
}

// decodeLocalImage 读取本地图片并缩放到 maxDim，用于聊天气泡和预览。
func decodeLocalImage(path string, maxDim int) *gfx.Bitmap {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	img, _, err := image.Decode(file)
	if err != nil {
		return nil
	}
	return bitmapFromImage(img, maxDim)
}

func bitmapFromImage(img image.Image, maxDim int) *gfx.Bitmap {
	scaled := fitImage(img, maxDim)
	bounds := scaled.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	pix := make([]byte, width*height*4)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			r, g, b, a := scaled.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			i := (y*width + x) * 4
			pix[i+0] = byte(b >> 8)
			pix[i+1] = byte(g >> 8)
			pix[i+2] = byte(r >> 8)
			pix[i+3] = byte(a >> 8)
		}
	}
	return &gfx.Bitmap{Pix: pix, Width: width, Height: height, Stride: width * 4}
}

// encodeImageFilePNG 读取本地图片文件并重新编码成 PNG 字节，
// 供「复制图片内容」把它放进剪贴板（剪贴板通道只收 PNG）。
func encodeImageFilePNG(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func hashFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, fmt.Errorf("打开文件失败: %w", err)
	}
	defer file.Close()
	hasher := sha256.New()
	size, err := io.Copy(hasher, file)
	if err != nil {
		return "", 0, fmt.Errorf("读取文件失败: %w", err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), size, nil
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func shortHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

func mimeForPath(path string) string {
	if value := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); value != "" {
		return value
	}
	return "application/octet-stream"
}

// sanitizeFileName 去掉路径分隔符与 Windows 非法字符，避免下载文件写出目录。
func sanitizeFileName(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	invalid := `<>:"/\|?*`
	var builder strings.Builder
	for _, r := range name {
		if r < 32 || strings.ContainsRune(invalid, r) {
			builder.WriteRune('_')
			continue
		}
		builder.WriteRune(r)
	}
	out := strings.TrimSpace(builder.String())
	if out == "" {
		return "file"
	}
	return out
}

func humanFileSize(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	div, exp := int64(unit), 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(size)/float64(div), "KMGTPE"[exp])
}
