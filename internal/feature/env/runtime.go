package env

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/platform"
)

// runtimeInfo 是 Python / Go / Maven 的探测结果。
type runtimeInfo struct {
	Name    string
	Found   bool
	Version string
	Path    string
	Output  string
}

// collectRuntimes 从 PATH 查找并读取三个运行时的版本信息。
//
// 命令都带超时：某个运行时损坏或卡住时不能让整页扫描挂起。
func collectRuntimes() []runtimeInfo {
	return []runtimeInfo{probePython(), probeGo(), probeMaven()}
}

func probePython() runtimeInfo {
	for _, name := range []string{"python", "python3", "py"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		output := runRuntimeCommand(path, "--version")
		return runtimeInfo{
			Name: "Python", Found: output != "", Version: firstRuntimeLine(output),
			Path: path, Output: output,
		}
	}
	return runtimeInfo{Name: "Python"}
}

func probeGo() runtimeInfo {
	path, err := exec.LookPath("go")
	if err != nil {
		return runtimeInfo{Name: "Go"}
	}
	output := runRuntimeCommand(path, "version")
	if goroot := runRuntimeCommand(path, "env", "GOROOT"); goroot != "" {
		output += "\nGOROOT=" + goroot
	}
	if gopath := runRuntimeCommand(path, "env", "GOPATH"); gopath != "" {
		output += "\nGOPATH=" + gopath
	}
	return runtimeInfo{
		Name: "Go", Found: output != "", Version: firstRuntimeLine(output),
		Path: path, Output: output,
	}
}

func probeMaven() runtimeInfo {
	path, err := exec.LookPath("mvn")
	if err != nil {
		return runtimeInfo{Name: "Maven"}
	}
	output := runRuntimeCommand(path, "-version")
	return runtimeInfo{
		Name: "Maven", Found: output != "", Version: firstRuntimeLine(output),
		Path: path, Output: output,
	}
}

func runRuntimeCommand(exe string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	// 发行版是 GUI 进程，起控制台子进程会闪窗口（python/go/mvn 各闪一次）。
	platform.HideConsole(cmd)
	out, _ := cmd.CombinedOutput()
	return strings.TrimSpace(string(out))
}

func firstRuntimeLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// runtimeDetails 去掉已在标题里展示的首行版本，只留其余信息（GOROOT、Maven home 等）。
func runtimeDetails(output, version string) string {
	lines := strings.Split(output, "\n")
	version = strings.TrimSpace(version)
	for i, line := range lines {
		if version != "" && strings.TrimSpace(line) == version {
			lines = lines[i+1:]
			break
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
