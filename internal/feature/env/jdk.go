package env

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/platform"
)

// JDK 是一个可切换的 JDK 安装。
type JDK struct {
	// Home 是 JDK 根目录（包含 bin/java）。
	Home string
	// Version 来自 release 文件的 JAVA_VERSION；取不到时为空。
	Version string
	// Source 是发现位置（javaHome / programFiles / sdkman / jvm / manual）。
	Source string
	// VersionOutput 是 `java -version` 的原始输出（stdout+stderr）。
	VersionOutput string
}

// scanJDKs 扫描全部候选 JDK，按路径排序并去重。
//
// 只读文件系统，不启动子进程：版本取自 JDK 自带的 release 文件。
// （release 缺失时才会回退 `java -version`，见 versionOutput。）
func scanJDKs(goos, homeDir, current string, manual []string) []JDK {
	return scanJDKsWithRoots(goos, current, manual, jdkRoots(goos, homeDir))
}

// scanJDKsWithRoots 用给定的父目录列表扫描；测试可注入临时目录，避免读到真实安装。
func scanJDKsWithRoots(goos, current string, manual []string, roots []jdkRoot) []JDK {
	var out []JDK
	seen := make(map[string]bool)

	add := func(home, source string) {
		home = strings.TrimSpace(home)
		if home == "" {
			return
		}
		jdk, ok := inspectJDK(home, goos)
		if !ok {
			return
		}
		key := normalizePathKey(jdk.Home, goos)
		if seen[key] {
			return
		}
		seen[key] = true
		jdk.Source = source
		jdk.VersionOutput = versionOutput(jdk, goos)
		out = append(out, jdk)
	}

	add(current, "javaHome")
	for _, home := range manual {
		add(home, "manual")
	}
	for _, root := range roots {
		for _, jdk := range findJDKsIn(root.Path, root.Source, goos) {
			key := normalizePathKey(jdk.Home, goos)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, jdk)
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Home) < strings.ToLower(out[j].Home) })
	return out
}

// jdkRoot 是一个待扫描的父目录与来源标识。
type jdkRoot struct {
	Path   string
	Source string
}

// jdkRoots 返回按平台约定扫描的父目录。
//
// 除系统环境变量（JAVA_HOME / ProgramFiles）外，还覆盖常见的手工安装位置：
// Windows 的 D:\Java、D:\Program Files\Java、D:\Program Files\Jdk 等；
// Linux 的 /usr/java、/opt/java、/opt/jdk、/usr/local/jdk 等。
func jdkRoots(goos, homeDir string) []jdkRoot {
	roots := make([]jdkRoot, 0, 16)
	seen := make(map[string]bool)
	add := func(path, source string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		key := normalizePathKey(path, goos)
		if seen[key] {
			return
		}
		seen[key] = true
		roots = append(roots, jdkRoot{Path: path, Source: source})
	}

	if goos == "windows" {
		vendors := []string{
			"Java",
			`Eclipse Adoptium`,
			"Microsoft",
			"Amazon Corretto",
			"Zulu",
			`BellSoft\LibericaJDK`,
		}
		for _, env := range []string{"ProgramFiles", "ProgramW6432", "ProgramFiles(x86)"} {
			base := os.Getenv(env)
			if base == "" {
				continue
			}
			// 直接扫 Program Files 下的一级目录，覆盖「Jdk」这类非厂商命名的目录。
			add(base, "programFiles")
			for _, name := range vendors {
				add(filepath.Join(base, name), "programFiles")
			}
		}
		// 常见手工安装路径：C/D/E 盘的 Java、Program Files\Java、Program Files\Jdk。
		for _, drive := range []string{"C:", "D:", "E:"} {
			add(filepath.Join(drive+`\`, "Java"), "common")
			add(filepath.Join(drive+`\`, "Program Files", "Java"), "common")
			add(filepath.Join(drive+`\`, "Program Files", "Jdk"), "common")
		}
		add(filepath.Join(homeDir, ".jdks"), "jdks")
		add(filepath.Join(homeDir, ".sdkman", "candidates", "java"), "sdkman")
		return roots
	}

	for _, path := range []string{
		"/usr/lib/jvm",
		"/usr/lib64/jvm",
		"/usr/java",
		"/opt/java",
		"/opt/jdk",
		"/usr/local/java",
		"/usr/local/jdk",
	} {
		add(path, "jvm")
	}
	add(filepath.Join(homeDir, ".jdks"), "jdks")
	add(filepath.Join(homeDir, ".sdkman", "candidates", "java"), "sdkman")
	return roots
}

// findJDKsIn 扫描一个父目录的直接子目录（以及目录本身）。
func findJDKsIn(root, source, goos string) []JDK {
	if root == "" {
		return nil
	}
	var out []JDK
	if jdk, ok := inspectJDK(root, goos); ok {
		jdk.Source = source
		jdk.VersionOutput = versionOutput(jdk, goos)
		out = append(out, jdk)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		jdk, ok := inspectJDK(filepath.Join(root, entry.Name()), goos)
		if !ok {
			continue
		}
		jdk.Source = source
		jdk.VersionOutput = versionOutput(jdk, goos)
		out = append(out, jdk)
	}
	return out
}

// versionOutput 返回详情行里展示的版本信息。
//
// 优先用 release 文件里的 JAVA_VERSION —— **不起子进程**，发行版（GUI 程序）下
// 不会闪控制台窗口；只有 release 缺失（自编译、被裁剪的运行时）才回退 `java -version`，
// 回退时也会隐藏窗口。
func versionOutput(jdk JDK, goos string) string {
	if version := strings.TrimSpace(jdk.Version); version != "" {
		return `java version "` + version + `"`
	}
	return javaVersionOutput(jdk.Home, goos)
}

// javaVersionOutput 运行 `java -version`，输出通常在 stderr，所以合并读取。
func javaVersionOutput(home, goos string) string {
	javaName := "java"
	if goos == "windows" {
		javaName = "java.exe"
	}
	exe := filepath.Join(home, "bin", javaName)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-version")
	// GUI 进程起控制台子进程会闪窗口；扫描多个 JDK 时就是连闪。
	platform.HideConsole(cmd)
	out, _ := cmd.CombinedOutput()
	return strings.TrimSpace(string(out))
}

// detectActiveJDK 判断系统当前实际使用的 JDK：
//
// 优先取 PATH 里 java 的真实路径（它决定命令行实际运行哪个 JDK）；
// PATH 里没有 java 时回落到 JAVA_HOME。第二个返回值是来源（path / javaHome）。
func detectActiveJDK(javaHome string) (string, string) {
	if path, err := exec.LookPath("java"); err == nil {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		}
		candidate := filepath.Dir(filepath.Dir(path))
		if _, ok := inspectJDK(candidate, runtime.GOOS); ok {
			return candidate, "path"
		}
	}
	if javaHome != "" {
		if _, ok := inspectJDK(javaHome, runtime.GOOS); ok {
			return javaHome, "javaHome"
		}
	}
	return "", ""
}

// inspectJDK 判断目录是不是 JDK 根目录，并读出可展示的信息。
func inspectJDK(home, goos string) (JDK, bool) {
	home = strings.TrimSpace(home)
	if home == "" {
		return JDK{}, false
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		abs = home
	}
	// 符号链接（sdkman 的 current）解析成真实路径，避免同一个 JDK 出现两次。
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	javaName := "java"
	if goos == "windows" {
		javaName = "java.exe"
	}
	if info, err := os.Stat(filepath.Join(abs, "bin", javaName)); err != nil || info.IsDir() {
		return JDK{}, false
	}
	return JDK{Home: abs, Version: readJDKVersion(abs)}, true
}

// readJDKVersion 从 release 文件读 JAVA_VERSION（形如 JAVA_VERSION="17.0.2"）。
func readJDKVersion(home string) string {
	raw, err := os.ReadFile(filepath.Join(home, "release"))
	if err != nil {
		return ""
	}
	return parseJavaVersion(string(raw))
}

// parseJavaVersion 解析 release 文本里的版本号。
func parseJavaVersion(release string) string {
	for _, line := range strings.Split(release, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "JAVA_VERSION=") {
			continue
		}
		value := strings.TrimPrefix(line, "JAVA_VERSION=")
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		return value
	}
	return ""
}

// normalizePathKey 生成去重键：Windows 不区分大小写。
func normalizePathKey(path, goos string) string {
	path = filepath.Clean(path)
	if goos == "windows" {
		return strings.ToLower(path)
	}
	return path
}

// currentGOOS 供页面调用；测试可直接传 goos。
func currentGOOS() string { return runtime.GOOS }
