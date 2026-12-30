package platform

import "testing"

func TestMergeProxyOverride(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"空串补全默认跳过表", "", "localhost;127.*;[::1];<local>"},
		{"已有条目保留并去重", "corp.local;localhost", "corp.local;localhost;127.*;[::1];<local>"},
		{"空白与重复项清理", " a.local ;; A.LOCAL; ; ", "a.local;A.LOCAL;localhost;127.*;[::1];<local>"},
		{"大小写不重复追加", "LOCALHOST;127.*", "LOCALHOST;127.*;[::1];<local>"},
	}
	for _, tc := range cases {
		if got := mergeProxyOverride(tc.in); got != tc.want {
			t.Errorf("%s: mergeProxyOverride(%q) = %q, 想要 %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestSplitOverride(t *testing.T) {
	got := splitOverride("localhost; 127.* ;; <local> ")
	want := []string{"localhost", "127.*", "<local>"}
	if len(got) != len(want) {
		t.Fatalf("splitOverride = %v, 想要 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("splitOverride[%d] = %q, 想要 %q", i, got[i], want[i])
		}
	}
}
