package app

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

// instanceAddr 是单实例用的本机回环端口：绑定成功即「我是唯一实例」。
//
// 用 TCP 绑定而不是命名互斥量，是为了 Windows / Linux 一套代码，且进程崩溃后
// 端口随进程释放，不会留下需要手工清理的锁文件。端口选不常见值，避免撞车；
// 绑定失败时再握手一次，能连上就说明对方确实是 DevBox。
const instanceAddr = "127.0.0.1:52731"

// Instance 是单实例句柄。第一个实例持有监听；第二个实例只负责唤醒它然后退出。
type Instance struct {
	ln        net.Listener
	secondary bool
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
	if i == nil || i.ln == nil {
		return
	}
	go func() {
		for {
			conn, err := i.ln.Accept()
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

// Close 释放监听端口。
func (i *Instance) Close() error {
	if i == nil || i.ln == nil {
		return nil
	}
	return i.ln.Close()
}
