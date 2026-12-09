//go:build !windows

package platform

import (
	"errors"
	"syscall"
	"time"
)

// 结束进程的非 Windows 实现，Linux 与 macOS 共用。
//
// 两边都是 POSIX 信号语义：先 SIGTERM 给 1.5 秒体面退出的机会，仍不退出再 SIGKILL。
// 这段逻辑原本写在 process_linux.go 里，抽出来的原因是 macOS 也需要，
// 而 syscall.Kill / ERRNO 在 darwin 上完全一致——复制一份只会让以后改错一边。

// killProcess 结束进程：温和模式 SIGTERM 后等 1.5 秒，仍未退出则 SIGKILL。
func killProcess(pid uint32, force bool) error {
	if pid == 0 {
		return wrapErr(ErrNotFound, "进程 0 不是可结束的目标")
	}
	if err := syscall.Kill(int(pid), syscall.SIGTERM); err != nil {
		return mapKillErr(pid, err)
	}
	if force {
		return escalateKill(pid)
	}
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		if !processAlive(pid) {
			return nil
		}
	}
	return escalateKill(pid)
}

// escalateKill 在温和失败后发 SIGKILL。
func escalateKill(pid uint32) error {
	if err := syscall.Kill(int(pid), syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return mapKillErr(pid, err)
	}
	return nil
}

// processAlive 报告进程是否还在（signal 0 只做权限/存在性检查）。
func processAlive(pid uint32) bool {
	return syscall.Kill(int(pid), 0) == nil
}

// mapKillErr 把 errno 翻成共享错误类型。
func mapKillErr(pid uint32, err error) error {
	switch {
	case errors.Is(err, syscall.EPERM):
		return wrapErr(ErrPermission, "结束进程 %d 失败（需要 root）", pid)
	case errors.Is(err, syscall.ESRCH):
		return wrapErr(ErrNotFound, "进程 %d 不存在", pid)
	}
	return wrapErr(ErrPermission, "结束进程 %d 失败: %v", pid, err)
}
