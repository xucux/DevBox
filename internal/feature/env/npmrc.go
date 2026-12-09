package env

import (
	"os"
	"path/filepath"
	"strings"
)

// Npmrc 是 ~/.npmrc 的可编辑视图。
//
// 只认识 prefix / cache 两个键；其余键、注释与行顺序原样保留，
// 避免一次保存把用户手写的 registry/token 配置冲掉。
type Npmrc struct {
	Path   string
	Exists bool
	Lines  []string
	Prefix string
	Cache  string
}

// npmrcPath 返回用户的 .npmrc 路径。
func npmrcPath(homeDir string) string { return filepath.Join(homeDir, ".npmrc") }

// loadNpmrc 读取 .npmrc；文件不存在返回空视图（首次写入时创建）。
func loadNpmrc(path string) (*Npmrc, error) {
	n := &Npmrc{Path: path}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return n, nil
	}
	if err != nil {
		return n, err
	}
	n.Exists = true
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return n, nil
	}
	n.Lines = strings.Split(text, "\n")
	for _, line := range n.Lines {
		key, value, ok := splitNpmrcLine(line)
		if !ok {
			continue
		}
		switch key {
		case "prefix":
			n.Prefix = value
		case "cache":
			n.Cache = value
		}
	}
	return n, nil
}

// Set 更新一个键：value 为空表示删除该行；键不存在时追加到末尾。
func (n *Npmrc) Set(key, value string) {
	value = strings.TrimSpace(value)
	out := make([]string, 0, len(n.Lines)+1)
	replaced := false
	for _, line := range n.Lines {
		k, _, ok := splitNpmrcLine(line)
		if ok && k == key {
			if value != "" && !replaced {
				out = append(out, key+"="+value)
				replaced = true
			}
			continue
		}
		out = append(out, line)
	}
	if value != "" && !replaced {
		out = append(out, key+"="+value)
	}
	n.Lines = out
	switch key {
	case "prefix":
		n.Prefix = value
	case "cache":
		n.Cache = value
	}
}

// Content 返回写回文件的完整文本。
func (n *Npmrc) Content() string {
	if len(n.Lines) == 0 {
		return ""
	}
	return strings.Join(n.Lines, "\n") + "\n"
}

// splitNpmrcLine 解析 key=value；注释（# / ;）与空行返回 ok=false。
func splitNpmrcLine(line string) (key, value string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
		return "", "", false
	}
	idx := strings.IndexByte(trimmed, '=')
	if idx <= 0 {
		return "", "", false
	}
	key = strings.TrimSpace(trimmed[:idx])
	value = strings.TrimSpace(trimmed[idx+1:])
	if len(value) >= 2 && (value[0] == '"' && value[len(value)-1] == '"' || value[0] == '\'' && value[len(value)-1] == '\'') {
		value = value[1 : len(value)-1]
	}
	return key, value, true
}

// writeNpmrc 原子写入 .npmrc，权限沿用原文件（新文件 0600）。
func writeNpmrc(path, content string) error {
	return writeFileAtomic(path, []byte(content))
}
