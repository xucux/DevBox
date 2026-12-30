package core

import (
	"strconv"
	"strings"
)

// Hotkey 是一条全局快捷键的解析结果。
//
// 可接受的键位与框架 RegisterGlobalShortcut 一致：至少一个修饰键，
// 主键只能是字母、数字、F1–F24 或 SPACE/ENTER/ESCAPE/TAB。
// 这里只做字符串层面的解析，不认识 gfx.Modifiers——core 不依赖 UI 包。
type Hotkey struct {
	Ctrl  bool
	Alt   bool
	Shift bool
	Meta  bool
	Key   string // 规范化大写：A-Z、0-9、F1–F24、SPACE/ENTER/ESCAPE/TAB
}

// ParseHotkey 解析 "ctrl+alt+n" 这类写法；大小写、修饰键别名与顺序都不敏感。
func ParseHotkey(spec string) (Hotkey, bool) {
	var h Hotkey
	key := ""
	for part := range strings.SplitSeq(strings.ToLower(strings.TrimSpace(spec)), "+") {
		part = strings.TrimSpace(part)
		if part == "" {
			// "ctrl+" 这类残缺写法直接判非法，避免把空段当成修饰键。
			return Hotkey{}, false
		}
		switch part {
		case "ctrl", "control":
			h.Ctrl = true
		case "alt", "option", "opt":
			h.Alt = true
		case "shift":
			h.Shift = true
		case "meta", "win", "super", "cmd", "command":
			h.Meta = true
		default:
			if key != "" {
				// 两个主键（"ctrl+a+b"）不是一条快捷键。
				return Hotkey{}, false
			}
			normalized, ok := normalizeHotkeyKey(part)
			if !ok {
				return Hotkey{}, false
			}
			key = normalized
		}
	}
	// 框架要求修饰键至少一个：裸按键注册出去会拦截全局输入。
	if key == "" || (!h.Ctrl && !h.Alt && !h.Shift && !h.Meta) {
		return Hotkey{}, false
	}
	h.Key = key
	return h, true
}

// normalizeHotkeyKey 把主键解析成规范大写写法。
func normalizeHotkeyKey(part string) (string, bool) {
	switch part {
	case "space", "enter", "escape", "tab":
		return strings.ToUpper(part), true
	}
	if len(part) == 1 {
		ch := part[0]
		if ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' {
			return strings.ToUpper(part), true
		}
	}
	if strings.HasPrefix(part, "f") {
		if n, err := strconv.Atoi(part[1:]); err == nil && n >= 1 && n <= 24 {
			return "F" + strconv.Itoa(n), true
		}
	}
	return "", false
}

// String 输出规范化写法：修饰键按 ctrl、alt、shift、meta 排序，主键小写。
//
// 落盘与界面都用这一份写法，避免同一组合出现多种字符串。
func (h Hotkey) String() string {
	parts := make([]string, 0, 5)
	if h.Ctrl {
		parts = append(parts, "ctrl")
	}
	if h.Alt {
		parts = append(parts, "alt")
	}
	if h.Shift {
		parts = append(parts, "shift")
	}
	if h.Meta {
		parts = append(parts, "meta")
	}
	parts = append(parts, strings.ToLower(h.Key))
	return strings.Join(parts, "+")
}

// NormalizeHotkey 返回规范写法；无法解析时返回空串（调用方据此回退默认值或报错）。
func NormalizeHotkey(spec string) string {
	h, ok := ParseHotkey(spec)
	if !ok {
		return ""
	}
	return h.String()
}
