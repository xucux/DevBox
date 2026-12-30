package platform

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// Linux 走 GNOME 的 gsettings 读写 org.gnome.system.proxy。
//
// 只覆盖桌面代理（GNOME/Ubuntu 系）；没有 gsettings 或非 GNOME 环境时
// ReadSystemProxy 返回 Supported=false，界面改给手动配置指引与 http_proxy 环境变量提示。
// 环境变量（http_proxy 等）不在接管范围：改了只影响新进程，且容易和桌面代理打架。

const gschemaProxy = "org.gnome.system.proxy"

// ReadSystemProxy 读取 GNOME 桌面代理；不存在 gsettings 时返回 Supported=false。
func ReadSystemProxy() (SystemProxy, error) { return readSystemProxy() }

// WriteSystemProxy 把 GNOME 桌面代理设为手动并指向 server。
func WriteSystemProxy(server string) error { return writeSystemProxy(server) }

// RestoreSystemProxy 还原 GNOME 桌面代理设置。
func RestoreSystemProxy(snap SystemProxy) error { return restoreSystemProxy(snap) }

func hasGSettings() bool {
	_, err := exec.LookPath("gsettings")
	return err == nil
}

func gsettingsGet(schema, key string) (string, error) {
	cmd := exec.Command("gsettings", "get", schema, key)
	HideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func gsettingsSet(schema, key, value string) error {
	cmd := exec.Command("gsettings", "set", schema, key, value)
	HideConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("gsettings set %s %s 失败: %v %s", schema, key, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func readSystemProxy() (SystemProxy, error) {
	if !hasGSettings() {
		return SystemProxy{}, nil
	}
	mode, err := gsettingsGet(gschemaProxy, "mode")
	if err != nil {
		return SystemProxy{}, err
	}
	snap := SystemProxy{Supported: true}
	if strings.Trim(mode, "'") != "manual" {
		return snap, nil
	}
	host, err := gsettingsGet(gschemaProxy+".http", "host")
	if err != nil {
		return SystemProxy{}, err
	}
	portRaw, err := gsettingsGet(gschemaProxy+".http", "port")
	if err != nil {
		return SystemProxy{}, err
	}
	port, err := strconv.Atoi(strings.TrimSpace(portRaw))
	if err != nil {
		port = 0
	}
	host = strings.Trim(host, "'")
	if host != "" && port > 0 {
		snap.Enable = true
		snap.Server = host + ":" + strconv.Itoa(port)
	}
	return snap, nil
}

func writeSystemProxy(server string) error {
	if !hasGSettings() {
		return wrapErr(ErrUnsupported, "当前桌面环境没有 gsettings，请手动设置系统代理为 %s", server)
	}
	host, port, err := splitHostPort(server)
	if err != nil {
		return err
	}
	if err := gsettingsSet(gschemaProxy, "mode", "'manual'"); err != nil {
		return err
	}
	for _, proto := range []string{".http", ".https"} {
		if err := gsettingsSet(gschemaProxy+proto, "host", host); err != nil {
			return err
		}
		if err := gsettingsSet(gschemaProxy+proto, "port", port); err != nil {
			return err
		}
	}
	return nil
}

func restoreSystemProxy(snap SystemProxy) error {
	if !hasGSettings() {
		return wrapErr(ErrUnsupported, "当前桌面环境没有 gsettings，请手动关闭系统代理")
	}
	if snap.Enable && snap.Server != "" {
		return writeSystemProxy(snap.Server)
	}
	return gsettingsSet(gschemaProxy, "mode", "'none'")
}

// splitHostPort 把 127.0.0.1:8888 拆成 gsettings 需要的两段。
func splitHostPort(server string) (host, port string, err error) {
	idx := strings.LastIndexByte(server, ':')
	if idx <= 0 || idx == len(server)-1 {
		return "", "", fmt.Errorf("代理地址格式不对: %s", server)
	}
	host = server[:idx]
	port = server[idx+1:]
	if _, convErr := strconv.Atoi(port); convErr != nil {
		return "", "", fmt.Errorf("代理端口不是数字: %s", port)
	}
	return host, port, nil
}
