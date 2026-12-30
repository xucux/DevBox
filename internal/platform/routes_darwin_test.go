//go:build darwin

package platform

import (
	"reflect"
	"testing"
)

func TestDarwinRouteArgs(t *testing.T) {
	got := darwinRouteArgs("add", "10.77.0.0", 24, "192.168.1.1", "en0")
	want := []string{"-n", "add", "-net", "10.77.0.0/24", "192.168.1.1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("带网关参数 = %v，期望 %v", got, want)
	}
	got = darwinRouteArgs("delete", "10.88.0.0", 16, "0.0.0.0", "en0")
	want = []string{"-n", "delete", "-net", "10.88.0.0/16", "-interface", "en0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("直连参数 = %v，期望 %v", got, want)
	}
}
