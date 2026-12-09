package env

import (
	"testing"

	"github.com/xucux/devbox/internal/platform"
)

// fakeStore 是内存版环境变量存储，单测不碰真实注册表与用户配置。
type fakeStore struct {
	values   map[string]platform.EnvVar
	elevated bool
	sep      string
	// writes 记录写入顺序，用于断言「先快照后写」的编排。
	writes []string
}

func newFakeStore() *fakeStore {
	return &fakeStore{values: map[string]platform.EnvVar{}, sep: ";"}
}

func fakeKey(scope platform.EnvScope, name string) string { return scope.String() + "/" + name }

func (f *fakeStore) Read(scope platform.EnvScope, name string) (platform.EnvVar, error) {
	if v, ok := f.values[fakeKey(scope, name)]; ok {
		return v, nil
	}
	return platform.EnvVar{Name: name, Missing: true}, nil
}

func (f *fakeStore) Write(scope platform.EnvScope, name, value string, expandable bool) error {
	f.values[fakeKey(scope, name)] = platform.EnvVar{Name: name, Value: value, Expandable: expandable}
	f.writes = append(f.writes, scope.String()+"/"+name)
	return nil
}

func (f *fakeStore) Delete(scope platform.EnvScope, name string) error {
	delete(f.values, fakeKey(scope, name))
	return nil
}

func (f *fakeStore) Elevated() bool { return f.elevated }

func (f *fakeStore) Separator() string { return f.sep }

func (f *fakeStore) Expand(value string, vars map[string]string) string {
	return platform.ExpandVariables(value, vars)
}

// mustSet 预置一条环境变量。
func (f *fakeStore) mustSet(scope platform.EnvScope, name, value string, expandable bool) {
	f.values[fakeKey(scope, name)] = platform.EnvVar{Name: name, Value: value, Expandable: expandable}
}

var _ Store = (*fakeStore)(nil)

func TestFakeStoreRoundTrip(t *testing.T) {
	store := newFakeStore()
	if _, ok := store.values[fakeKey(platform.EnvUser, "X")]; ok {
		t.Fatal("new store should be empty")
	}
	if err := store.Write(platform.EnvUser, "X", "1", false); err != nil {
		t.Fatal(err)
	}
	v, err := store.Read(platform.EnvUser, "X")
	if err != nil || v.Missing || v.Value != "1" {
		t.Fatalf("Read = %+v, %v", v, err)
	}
	if err := store.Delete(platform.EnvUser, "X"); err != nil {
		t.Fatal(err)
	}
	v, _ = store.Read(platform.EnvUser, "X")
	if !v.Missing {
		t.Fatalf("after delete Read = %+v", v)
	}
}
