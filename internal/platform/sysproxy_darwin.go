package platform

import (
	"fmt"
	"os/exec"
	"strings"
)

// macOS 的系统代理写在网络服务里（networksetup）：取第一个可用服务（通常是 Wi-Fi），
// 读 -getwebproxy 的 Enabled/Server/Port，写 -setwebproxy / -setsecurewebproxy。
// 认证代理（需要账号密码的代理）不接管：读取时忽略 Authenticated 字段。
// 本期只保证编译与尽力而为（没有 macOS 机器实机验证过，失败时界面给手动指引）。

// ReadSystemProxy 读取第一个可用网络服务的网页代理设置。
func ReadSystemProxy() (SystemProxy, error) { return readSystemProxy() }

// WriteSystemProxy 把第一个可用网络服务的 HTTP/HTTPS 代理设为 server。
func WriteSystemProxy(server string) error { return writeSystemProxy(server) }

// RestoreSystemProxy 还原网页代理：原快照启用则写回原地址，否则关闭网页代理。
func RestoreSystemProxy(snap SystemProxy) error { return restoreSystemProxy(snap) }

func runNetworkSetup(args ...string) (string, error) {
	cmd := exec.Command("networksetup", args...)
	HideConsole(cmd)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func activeNetworkService() (string, error) {
	out, err := runNetworkSetup("-listallnetworkservices")
	if err != nil {
		return "", fmt.Errorf("networksetup 列出网络服务失败: %w", err)
	}
	svc := pickNetworkService(out)
	if svc == "" {
		return "", fmt.Errorf("networksetup 没有可用网络服务")
	}
	return svc, nil
}

func readSystemProxy() (SystemProxy, error) {
	if _, err := exec.LookPath("networksetup"); err != nil {
		return SystemProxy{}, nil
	}
	svc, err := activeNetworkService()
	if err != nil {
		return SystemProxy{}, err
	}
	out, err := runNetworkSetup("-getwebproxy", svc)
	if err != nil {
		return SystemProxy{}, fmt.Errorf("读取网页代理失败: %w", err)
	}
	enabled, server := parseNetworkSetupProxy(out)
	return SystemProxy{Enable: enabled, Server: server, Supported: true}, nil
}

func writeSystemProxy(server string) error {
	if _, err := exec.LookPath("networksetup"); err != nil {
		return wrapErr(ErrUnsupported, "macOS 没有 networksetup，请手动设置系统代理为 %s", server)
	}
	host, port, err := splitHostPort(server)
	if err != nil {
		return err
	}
	svc, err := activeNetworkService()
	if err != nil {
		return err
	}
	for _, args := range [][]string{
		{"-setwebproxy", svc, host, port},
		{"-setsecurewebproxy", svc, host, port},
	} {
		if out, err := runNetworkSetup(args...); err != nil {
			return fmt.Errorf("networksetup %s 失败: %v（%s）", args[0], err, out)
		}
	}
	return nil
}

func restoreSystemProxy(snap SystemProxy) error {
	if _, err := exec.LookPath("networksetup"); err != nil {
		return wrapErr(ErrUnsupported, "macOS 没有 networksetup，请手动关闭系统代理")
	}
	if snap.Enable && snap.Server != "" {
		return writeSystemProxy(snap.Server)
	}
	svc, err := activeNetworkService()
	if err != nil {
		return err
	}
	for _, args := range [][]string{
		{"-setwebproxystate", svc, "off"},
		{"-setsecurewebproxystate", svc, "off"},
	} {
		if out, err := runNetworkSetup(args...); err != nil {
			return fmt.Errorf("networksetup %s 失败: %v（%s）", args[0], err, out)
		}
	}
	return nil
}
