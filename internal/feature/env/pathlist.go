package env

import (
	"os"
	"strings"
)

// Path 条目的解析与规整。
//
// 这里只处理字符串层面的事，不碰环境变量展开（那是 platform 的职责）；
// 界面负责把条目展开后再调 pathEntryExists 判断失效。

// splitPathList 按分隔符拆分，去空白、去空项，并去掉 Windows 常见的包裹引号。
func splitPathList(raw, separator string) []string {
	if separator == "" || raw == "" {
		return nil
	}
	parts := strings.Split(raw, separator)
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		entry := cleanPathEntry(part)
		if entry != "" {
			out = append(out, entry)
		}
	}
	return out
}

// joinPathList 用分隔符把条目接回去。
func joinPathList(entries []string, separator string) string {
	clean := make([]string, 0, len(entries))
	for _, entry := range entries {
		entry = cleanPathEntry(entry)
		if entry != "" {
			clean = append(clean, entry)
		}
	}
	return strings.Join(clean, separator)
}

// cleanPathEntry 去掉首尾空白与一层引号。
func cleanPathEntry(entry string) string {
	entry = strings.TrimSpace(entry)
	if len(entry) >= 2 && entry[0] == '"' && entry[len(entry)-1] == '"' {
		entry = strings.TrimSpace(entry[1 : len(entry)-1])
	}
	return entry
}

// dedupePathList 去重，保留第一次出现的顺序。
//
// Windows 的 Path 不区分大小写：C:\Tools 与 c:\tools 是同一个目录。
func dedupePathList(entries []string, caseInsensitive bool) []string {
	out := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		entry = cleanPathEntry(entry)
		if entry == "" {
			continue
		}
		key := entry
		if caseInsensitive {
			key = strings.ToLower(key)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, entry)
	}
	return out
}

// pathEntryExists 判断展开后的条目是否指向存在的文件或目录。
func pathEntryExists(expanded string) bool {
	expanded = strings.TrimSpace(expanded)
	if expanded == "" {
		return false
	}
	_, err := os.Stat(expanded)
	return err == nil
}

// containsEntry 报告列表里是否已有该条目（按平台大小写规则）。
func containsEntry(entries []string, target string, caseInsensitive bool) bool {
	target = cleanPathEntry(target)
	for _, entry := range entries {
		if caseInsensitive {
			if strings.EqualFold(cleanPathEntry(entry), target) {
				return true
			}
			continue
		}
		if cleanPathEntry(entry) == target {
			return true
		}
	}
	return false
}

// diffEntries 返回新增与删除的条目，用于保存前的 diff 提示。
func diffEntries(oldEntries, newEntries []string, caseInsensitive bool) (added, removed []string) {
	oldSet := make(map[string]bool, len(oldEntries))
	for _, entry := range oldEntries {
		key := cleanPathEntry(entry)
		if caseInsensitive {
			key = strings.ToLower(key)
		}
		oldSet[key] = true
	}
	newSet := make(map[string]bool, len(newEntries))
	for _, entry := range newEntries {
		key := cleanPathEntry(entry)
		if caseInsensitive {
			key = strings.ToLower(key)
		}
		if !oldSet[key] {
			added = append(added, cleanPathEntry(entry))
		}
		newSet[key] = true
	}
	for _, entry := range oldEntries {
		key := cleanPathEntry(entry)
		if caseInsensitive {
			key = strings.ToLower(key)
		}
		if !newSet[key] {
			removed = append(removed, cleanPathEntry(entry))
		}
	}
	return added, removed
}
