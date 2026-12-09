package backup

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// CreateArchive 按清单把文件打成一个 zip；manifest.json 放在最前。
func CreateArchive(dest string, manifest Manifest, dataDir string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	file, err := os.Create(dest)
	if err != nil {
		return fmt.Errorf("创建备份包失败: %w", err)
	}
	defer file.Close()

	zw := zip.NewWriter(file)
	metaHeader := &zip.FileHeader{Name: "manifest.json", Method: zip.Deflate, Modified: manifest.CreatedAt}
	metaHeader.SetMode(0o600)
	metaWriter, err := zw.CreateHeader(metaHeader)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if _, err := metaWriter.Write(append(raw, '\n')); err != nil {
		return err
	}

	for _, entry := range manifest.Files {
		src, err := safeJoin(dataDir, entry.Path)
		if err != nil {
			return err
		}
		in, err := os.Open(src)
		if err != nil {
			return fmt.Errorf("读取 %s 失败: %w", entry.Path, err)
		}
		header := &zip.FileHeader{Name: entry.Path, Method: zip.Deflate, Modified: entry.MTime}
		header.SetMode(0o644)
		out, err := zw.CreateHeader(header)
		if err != nil {
			in.Close()
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			in.Close()
			return fmt.Errorf("写入 %s 失败: %w", entry.Path, err)
		}
		in.Close()
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return file.Close()
}

// ReadManifest 读取 zip 里的清单。
func ReadManifest(zipPath string) (Manifest, error) {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("打开备份包失败: %w", err)
	}
	defer reader.Close()
	for _, file := range reader.File {
		if file.Name != "manifest.json" {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return Manifest{}, err
		}
		defer rc.Close()
		var manifest Manifest
		if err := json.NewDecoder(rc).Decode(&manifest); err != nil {
			return Manifest{}, fmt.Errorf("解析清单失败: %w", err)
		}
		if manifest.Version <= 0 {
			return Manifest{}, fmt.Errorf("清单版本无效")
		}
		return manifest, nil
	}
	return Manifest{}, fmt.Errorf("备份包缺少 manifest.json")
}

// Preview 是恢复前的单文件对比。
type Preview struct {
	ManifestFile
	LocalExists bool
	LocalNewer  bool
}

// PreviewArchive 对比备份包与本地文件。
func PreviewArchive(zipPath, dataDir string) ([]Preview, error) {
	manifest, err := ReadManifest(zipPath)
	if err != nil {
		return nil, err
	}
	out := make([]Preview, 0, len(manifest.Files))
	for _, entry := range manifest.Files {
		p := Preview{ManifestFile: entry}
		local, err := safeJoin(dataDir, entry.Path)
		if err == nil {
			if info, statErr := os.Stat(local); statErr == nil {
				p.LocalExists = true
				p.LocalNewer = info.ModTime().After(entry.MTime)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// Extract 按清单恢复文件。
//
// overwriteNewer=false 时跳过「本地修改时间晚于备份」的文件，
// 避免用旧备份覆盖用户刚改过的笔记。
func Extract(zipPath, dataDir string, overwriteNewer bool) (restored, skipped int, err error) {
	manifest, err := ReadManifest(zipPath)
	if err != nil {
		return 0, 0, err
	}
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0, 0, fmt.Errorf("打开备份包失败: %w", err)
	}
	defer reader.Close()
	entries := make(map[string]*zip.File, len(reader.File))
	for _, file := range reader.File {
		entries[file.Name] = file
	}

	for _, entry := range manifest.Files {
		// data.db 由 bbolt 持有，运行中覆盖会损坏库；留待用户退出后手动恢复。
		if entry.Path == "data.db" {
			skipped++
			continue
		}
		file, ok := entries[entry.Path]
		if !ok {
			return restored, skipped, fmt.Errorf("备份包缺少 %s", entry.Path)
		}
		dest, err := safeJoin(dataDir, entry.Path)
		if err != nil {
			return restored, skipped, err
		}
		if info, statErr := os.Stat(dest); statErr == nil && !overwriteNewer {
			if info.ModTime().After(entry.MTime) {
				skipped++
				continue
			}
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return restored, skipped, err
		}
		rc, err := file.Open()
		if err != nil {
			return restored, skipped, err
		}
		out, err := os.Create(dest)
		if err != nil {
			rc.Close()
			return restored, skipped, err
		}
		if _, err := io.Copy(out, rc); err != nil {
			out.Close()
			rc.Close()
			return restored, skipped, err
		}
		out.Close()
		rc.Close()
		if !entry.MTime.IsZero() {
			_ = os.Chtimes(dest, time.Now(), entry.MTime)
		}
		restored++
	}
	return restored, skipped, nil
}
