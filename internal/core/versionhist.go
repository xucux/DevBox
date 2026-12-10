package core

import (
	"encoding/json"
	"fmt"
	"strings"

	devbox "github.com/xucux/devbox"
)

// VersionEntry 是 ver-history.json 里的一条版本迭代记录。
//
// Title/Notes 为中文（默认文案），TitleEN/NotesEN 可选；英文缺失时界面回落中文。
type VersionEntry struct {
	Version string `json:"version"`
	Date    string `json:"date"`
	Title   string `json:"title"`
	TitleEN string `json:"title_en"`
	Notes   string `json:"notes"`
	NotesEN string `json:"notes_en"`
}

// versionHistoryFile 是 ver-history.json 的顶层结构。
type versionHistoryFile struct {
	Versions []VersionEntry `json:"versions"`
}

// LoadVersionHistory 解析内嵌的版本迭代记录。
//
// 文件按「新的在前」维护；条目缺少 version 时跳过，避免界面上出现空行。
// 解析失败返回 error，由调用方记日志并降级为空列表（「关于」页不显示历史）。
func LoadVersionHistory() ([]VersionEntry, error) {
	var f versionHistoryFile
	if err := json.Unmarshal(devbox.VersionHistoryJSON, &f); err != nil {
		return nil, fmt.Errorf("解析版本历史失败: %w", err)
	}
	out := make([]VersionEntry, 0, len(f.Versions))
	for _, entry := range f.Versions {
		entry.Version = strings.TrimSpace(entry.Version)
		if entry.Version == "" {
			continue
		}
		out = append(out, entry)
	}
	return out, nil
}
