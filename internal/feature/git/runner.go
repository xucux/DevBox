// Package git 是「Git 与 SSH」页：全局 Git 配置、SSH 密钥、~/.ssh/config。
//
// 设计约束（见 plan/2026-12-05-Git与SSH配置.md 与 D-19）：
//   - 只写用户级配置，不自动提权；
//   - 所有文件写入先备份，删除密钥移入备份；
//   - SSH config 保序编辑，只改被编辑的 Host 块，保留未知选项与注释。

package git

import (
	"bytes"
	"context"
	"errors"
	"os/exec"

	"github.com/xucux/devbox/internal/platform"
)

// Result 是一次命令执行的结果。Code 是退出码；进程正常启动时 err 为 nil。
type Result struct {
	Stdout string
	Stderr string
	Code   int
}

// Runner 是页面依赖的命令执行器，测试可注入假实现。
type Runner interface {
	Look(name string) (string, error)
	Run(ctx context.Context, name string, args ...string) (Result, error)
	RunInput(ctx context.Context, name string, args []string, stdin string) (Result, error)
}

// systemRunner 是真实实现：PATH/常见安装目录查找 + os/exec。
type systemRunner struct{}

func (systemRunner) Look(name string) (string, error) { return platform.LookTool(name) }

func (systemRunner) Run(ctx context.Context, name string, args ...string) (Result, error) {
	return run(ctx, name, args, "")
}

func (systemRunner) RunInput(ctx context.Context, name string, args []string, stdin string) (Result, error) {
	return run(ctx, name, args, stdin)
}

func run(ctx context.Context, name string, args []string, stdin string) (Result, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	// 发行版是 GUI 进程，git 这类控制台程序会闪窗口。
	platform.HideConsole(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if stdin != "" {
		cmd.Stdin = bytes.NewBufferString(stdin)
	}
	err := cmd.Run()
	result := Result{Stdout: stdout.String(), Stderr: stderr.String()}
	if err == nil {
		return result, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		// 非零退出是正常结果（ssh 测试连接失败、git 键不存在等），交给调用方看 Code。
		result.Code = exitErr.ExitCode()
		return result, nil
	}
	return result, err
}
