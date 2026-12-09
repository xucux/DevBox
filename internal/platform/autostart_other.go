//go:build !windows && !linux

package platform

import "fmt"

func autoStartEnabled() (bool, error) {
	return false, fmt.Errorf("当前平台不支持开机自启")
}

func setAutoStart(enabled bool) error {
	return fmt.Errorf("当前平台不支持开机自启")
}
