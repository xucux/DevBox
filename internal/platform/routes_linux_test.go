//go:build linux

package platform

import (
	"reflect"
	"testing"
)

func TestLinuxAddRouteArgs(t *testing.T) {
	got := linuxAddRouteArgs("10.77.0.0", 24, "192.168.1.1", "eth0", 5)
	want := []string{"route", "add", "10.77.0.0/24", "via", "192.168.1.1", "dev", "eth0", "metric", "5"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("参数 = %v，期望 %v", got, want)
	}
	// 直连网关 0.0.0.0 不带 via；metric 0 省略。
	got = linuxAddRouteArgs("10.88.0.0", 16, "0.0.0.0", "eth0", 0)
	want = []string{"route", "add", "10.88.0.0/16", "dev", "eth0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("直连参数 = %v，期望 %v", got, want)
	}
}

func TestLinuxDelRouteArgs(t *testing.T) {
	got := linuxDelRouteArgs("10.77.0.0", 24, "192.168.1.1", "eth0", 5)
	want := []string{"route", "del", "10.77.0.0/24", "via", "192.168.1.1", "dev", "eth0", "metric", "5"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("参数 = %v，期望 %v", got, want)
	}
}
