package platform

import "strings"

// NormalizeThumbprint 归一化证书指纹：只保留十六进制字符并转大写
// （用户/文档里常见带空格或冒号的写法，与 certutil 查询、比较时统一成紧凑大写）。
func NormalizeThumbprint(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r >= 'a' && r <= 'f':
			b.WriteRune(r - 'a' + 'A')
		case r >= 'A' && r <= 'F':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// outputContainsThumb 判断命令输出里是否出现给定指纹（两边都归一化）。
func outputContainsThumb(output, thumb string) bool {
	norm := NormalizeThumbprint(thumb)
	if norm == "" {
		return false
	}
	return strings.Contains(NormalizeThumbprint(output), norm)
}

// certutilNotFound 判断 certutil 的输出是否表示「没找到」而不是命令本身执行失败。
func certutilNotFound(err error, output string) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(output + "\n" + err.Error())
	for _, marker := range []string{
		"0x80092004", "crypt_e_not_found", "cannot find", "not found",
		"找不到", "未找到", "不存在",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
