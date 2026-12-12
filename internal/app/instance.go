package app

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

// instanceAddr 是单实例用的本机回环端口：绑定成功即「我是唯一实例」。
//
// 用 TCP 绑定而不是命名互斥量，是为了 Windows / Linux 一套代码，且进程崩溃后
// 端口随进程释放，不会留下需要手工清理的锁文件。端口选不常见值，避免撞车；
// 绑定失败时再握手一次，能连上就说明对方确实是 DevBox。
const instanceAddr = "127.0.0.1:52731"

// Instance 是单实例句柄。第一个实例持有监听；第二个实例只负责唤醒它然后退出。
//
// 监听可以在运行期被临时释放再抢回：以管理员身份重启时，当前进程必须先
// 交出端口，否则提权副本会把自己当成第二实例、唤醒旧进程后直接退出。
type Instance struct {
	mu        sync.Mutex
	ln        net.Listener
	secondary bool
	// onShow 是唤醒请求的处理函数，抢回端口后要重新接受连接，所以得记住它。
	onShow func()
}

// AcquireInstance 尝试成为唯一实例。
func AcquireInstance() (*Instance, error) {
	// 同机多开联调：跳过互斥（配合 DEVBOX_DATA_DIR / DEVBOX_LANCHAT_* 端口变量）。
	if os.Getenv("DEVBOX_ALLOW_MULTI") == "1" {
		return &Instance{}, nil
	}
	ln, err := net.Listen("tcp", instanceAddr)
	if err == nil {
		return &Instance{ln: ln}, nil
	}

	conn, dialErr := net.DialTimeout("tcp", instanceAddr, 300*time.Millisecond)
	if dialErr == nil {
		_ = conn.Close()
		return &Instance{secondary: true}, nil
	}
	return nil, fmt.Errorf("端口 %s 被占用且无法连接: %w", instanceAddr, err)
}

// Secondary 报告本进程是否是第二实例。
func (i *Instance) Secondary() bool { return i != nil && i.secondary }

// Wake 让已经运行的实例把主窗口带到前台。
func (i *Instance) Wake() error {
	conn, err := net.DialTimeout("tcp", instanceAddr, time.Second)
	if err != nil {
		return fmt.Errorf("唤醒已有实例失败: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	_, err = conn.Write([]byte("show\n"))
	return err
}

// Serve 在首个实例里接受唤醒请求。onShow 由调用方切到窗口线程后执行。
func (i *Instance) Serve(onShow func()) {
	if i == nil {
		return
	}
	i.mu.Lock()
	i.onShow = onShow
	ln := i.ln
	i.mu.Unlock()
	i.accept(ln, onShow)
}

// accept 在 ln 上接受唤醒连接；ln 为空（已是第二实例）时什么都不做。
func (i *Instance) accept(ln net.Listener, onShow func()) {
	if ln == nil {
		return
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadString('\n')
			_, _ = conn.Write([]byte("ok\n"))
			_ = conn.Close()
			if onShow != nil && strings.TrimSpace(line) == "show" {
				onShow()
			}
		}
	}()
}

// Reacquire 重新抢回监听端口，供「提权被取消/启动失败」时回滚。
//
// 抢回成功后会重新开始接受唤醒请求；抢不回来（别的进程正好启动）只返回错误，
// 进程继续运行，代价是下一次启动可能多开一个实例。
func (i *Instance) Reacquire() error {
	if i == nil {
		return nil
	}
	ln, err := net.Listen("tcp", instanceAddr)
	if err != nil {
		return fmt.Errorf("重新监听 %s 失败: %w", instanceAddr, err)
	}
	i.mu.Lock()
	i.ln = ln
	i.secondary = false
	onShow := i.onShow
	i.mu.Unlock()
	i.accept(ln, onShow)
	return nil
}

// Close 释放监听端口。
func (i *Instance) Close() error {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	ln := i.ln
	i.ln = nil
	i.mu.Unlock()
	if ln == nil {
		return nil
	}
	return ln.Close()
}
