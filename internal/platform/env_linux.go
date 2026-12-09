//go:build linux

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// 用户/系统环境变量的 Linux 实现。
//
// 用户级落在 ~/.config/environment.d/90-devbox.conf（systemd 用户会话与
// 桌面终端都能继承，且不污染 shell rc）；系统级读写 /etc/environment。
// 目标平台以 Windows 为准（D-03），这里保证语义一致、可编译、可单测。

// userEnvFile 返回用户级环境文件路径。
func userEnvFile() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", wrapErr(ErrUnsupported, "无法确定用户配置目录: %v", err)
	}
	return filepath.Join(dir, "environment.d", "90-devbox.conf"), nil
}

// envFilePath 返回作用域对应的文件路径。
func envFilePath(scope EnvScope) (string, error) {
	if scope == EnvSystem {
		return "/etc/environment", nil
	}
	return userEnvFile()
}

func readEnv(scope EnvScope, name string) (EnvVar, error) {
	path, err := envFilePath(scope)
	if err != nil {
		return EnvVar{}, err
	}
	value, found, err := readEnvFileValue(path, name)
	if err != nil {
		return EnvVar{}, err
	}
	if found {
		return EnvVar{Name: name, Value: value}, nil
	}
	// 用户级：配置文件里没有时回落到当前进程环境，展示用户实际生效的值。
	if scope == EnvUser {
		if value, ok := os.LookupEnv(name); ok {
			return EnvVar{Name: name, Value: value}, nil
		}
	}
	return EnvVar{Name: name, Missing: true}, nil
}

func writeEnv(scope EnvScope, name, value string, _ bool) error {
	path, err := envFilePath(scope)
	if err != nil {
		return err
	}
	if scope == EnvUser {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return wrapErr(ErrPermission, "创建环境变量目录失败: %v", err)
		}
	}
	lines, err := readLines(path)
	if err != nil {
		return err
	}
	lines = setEnvLine(lines, name, value)
	if err := writeLinesAtomic(path, lines); err != nil {
		return err
	}
	return nil
}

func deleteEnv(scope EnvScope, name string) error {
	path, err := envFilePath(scope)
	if err != nil {
		return err
	}
	lines, err := readLines(path)
	if err != nil {
		return err
	}
	out := removeEnvLine(lines, name)
	if len(out) == len(lines) {
		return nil
	}
	return writeLinesAtomic(path, out)
}

func isElevated() bool { return os.Geteuid() == 0 }

func pathListSeparator() string { return ":" }

// expandVariables 展开 $NAME / ${NAME}，与 shell 语义一致（未知变量为空）。
func expandVariables(s string, vars map[string]string) string {
	return os.Expand(s, func(name string) string { return vars[name] })
}

// readLines 读文件并按行拆分；文件不存在视为空文件。
func readLines(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, wrapErr(ErrPermission, "读取 %s 失败: %v", path, err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if text == "" {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n"), nil
}

// readEnvFileValue 在 KEY=value 行里查一个键。
func readEnvFileValue(path, name string) (string, bool, error) {
	lines, err := readLines(path)
	if err != nil {
		return "", false, err
	}
	for _, line := range lines {
		key, value, ok := splitEnvLine(line)
		if ok && key == name {
			return value, true, nil
		}
	}
	return "", false, nil
}

// splitEnvLine 解析一行 KEY=value；注释、空行与非法行返回 ok=false。
func splitEnvLine(line string) (key, value string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", "", false
	}
	idx := strings.IndexByte(trimmed, '=')
	if idx <= 0 {
		return "", "", false
	}
	key = strings.TrimSpace(trimmed[:idx])
	value = strings.TrimSpace(trimmed[idx+1:])
	// environment.d 允许引号包裹带空格的值；去掉一层引号还原真实值。
	if len(value) >= 2 && (value[0] == '"' && value[len(value)-1] == '"' || value[0] == '\'' && value[len(value)-1] == '\'') {
		if unquoted, err := strconv.Unquote(value); err == nil {
			value = unquoted
		} else {
			value = value[1 : len(value)-1]
		}
	}
	return key, value, true
}

// setEnvLine 替换同名键；没有则追加。其它行（注释/别的键）原样保留。
func setEnvLine(lines []string, name, value string) []string {
	entry := name + "=" + quoteEnvValue(value)
	out := make([]string, 0, len(lines)+1)
	replaced := false
	for _, line := range lines {
		key, _, ok := splitEnvLine(line)
		if ok && key == name {
			if !replaced {
				out = append(out, entry)
				replaced = true
			}
			continue
		}
		out = append(out, line)
	}
	if !replaced {
		out = append(out, entry)
	}
	return out
}

// removeEnvLine 删除同名键。
func removeEnvLine(lines []string, name string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		key, _, ok := splitEnvLine(line)
		if ok && key == name {
			continue
		}
		out = append(out, line)
	}
	return out
}

// quoteEnvValue 给含空格/引号的值加引号，避免被 systemd 当成多个词。
func quoteEnvValue(value string) string {
	if strings.ContainsAny(value, " \t\"'") {
		return strconv.Quote(value)
	}
	return value
}

// writeLinesAtomic 先写同目录临时文件再 rename，0600 避免环境变量里的令牌被别的用户读到。
func writeLinesAtomic(path string, lines []string) error {
	text := strings.Join(lines, "\n")
	if text != "" {
		text += "\n"
	}
	// 沿用原权限：/etc/environment 通常是 0644，改成 0600 会影响其它用户。
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), mode); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return wrapErr(ErrPermission, "写入 %s 失败: %v", path, err)
		}
		return fmt.Errorf("写入 %s 失败: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		if errors.Is(err, os.ErrPermission) {
			return wrapErr(ErrPermission, "替换 %s 失败: %v", path, err)
		}
		return fmt.Errorf("替换 %s 失败: %w", path, err)
	}
	return nil
}
