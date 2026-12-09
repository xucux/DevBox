package git

import "strings"

// iniEntry 是 gitconfig 里的一条键值。
type iniEntry struct {
	Section    string // 小写
	Subsection string // 原样（git 的 subsection 区分大小写）
	Key        string // 小写
	Value      string
	Line       int
}

// iniFile 是只读的 gitconfig 解析结果。
//
// 只用于「没装 git 时展示」与 includeIf 展示；写操作始终走 git 命令，
// 以免破坏 include、注释与多值语义。
type iniFile struct {
	EOL     string
	Lines   []string
	Entries []iniEntry
}

// parseIni 解析 gitconfig 文本。
func parseIni(raw string) *iniFile {
	f := &iniFile{EOL: "\n"}
	if strings.Contains(raw, "\r\n") {
		f.EOL = "\r\n"
	}
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text != "" {
		f.Lines = strings.Split(text, "\n")
	}

	var section, subsection string
	for idx, line := range f.Lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			end := strings.LastIndex(trimmed, "]")
			if end <= 1 {
				continue
			}
			section, subsection = splitSection(trimmed[1:end])
			continue
		}
		if section == "" {
			continue
		}
		key, value := splitKeyValue(trimmed)
		if key == "" {
			continue
		}
		f.Entries = append(f.Entries, iniEntry{
			Section:    section,
			Subsection: subsection,
			Key:        strings.ToLower(key),
			Value:      value,
			Line:       idx,
		})
	}
	return f
}

// splitSection 解析 [section "subsection"] 的内部。
func splitSection(inside string) (section, subsection string) {
	inside = strings.TrimSpace(inside)
	idx := strings.IndexAny(inside, " \t")
	if idx < 0 {
		return strings.ToLower(inside), ""
	}
	section = strings.ToLower(strings.TrimSpace(inside[:idx]))
	rest := strings.TrimSpace(inside[idx:])
	if len(rest) >= 2 && rest[0] == '"' && rest[len(rest)-1] == '"' {
		rest = rest[1 : len(rest)-1]
	}
	return section, rest
}

// splitKeyValue 拆 key = value；没有等号时按 git 的隐式 true 处理。
func splitKeyValue(line string) (key, value string) {
	if idx := strings.IndexByte(line, '='); idx >= 0 {
		key = strings.TrimSpace(line[:idx])
		value = strings.TrimSpace(line[idx+1:])
		return key, value
	}
	return strings.TrimSpace(line), "true"
}

// Values 返回某个键的全部值（按出现顺序）。
func (f *iniFile) Values(section, key string) []string {
	if f == nil {
		return nil
	}
	section = strings.ToLower(section)
	key = strings.ToLower(key)
	var out []string
	for _, entry := range f.Entries {
		if entry.Section == section && entry.Subsection == "" && entry.Key == key {
			out = append(out, entry.Value)
		}
	}
	return out
}

// Last 返回某个键最后一次出现的值（git 的生效值）。
func (f *iniFile) Last(section, key string) (string, bool) {
	values := f.Values(section, key)
	if len(values) == 0 {
		return "", false
	}
	return values[len(values)-1], true
}

// mapValues 把全部条目拍平成「section.key → 最后值」，subsection 以 section.sub.key 参与。
func (f *iniFile) mapValues() map[string]string {
	out := make(map[string]string, len(f.Entries))
	for _, entry := range f.Entries {
		key := entry.Section
		if entry.Subsection != "" {
			key += "." + entry.Subsection
		}
		key += "." + entry.Key
		out[strings.ToLower(key)] = entry.Value
	}
	return out
}
