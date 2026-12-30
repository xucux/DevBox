package platform

import "testing"

func TestNormalizeThumbprint(t *testing.T) {
	cases := map[string]string{
		"aa:bb:cc:dd":      "AABBCCDD",
		"A1 b2\tC3\nd4":    "A1B2C3D4",
		"  --AABB--  ":     "AABB",
		"":                 "",
		"not-hex-xyz":      "E",
		"0123456789abcdef": "0123456789ABCDEF",
	}
	for in, want := range cases {
		if got := NormalizeThumbprint(in); got != want {
			t.Errorf("NormalizeThumbprint(%q) = %q，想要 %q", in, got, want)
		}
	}
}

func TestOutputContainsThumb(t *testing.T) {
	thumb := "A1B2C3D4E5F60718293A4B5C6D7E8F9012345678"
	out := "================ 证书 0 ================\n证书哈希(sha1): a1 b2 c3 d4 e5 f6 07 18 29 3a 4b 5c 6d 7e 8f 90 12 34 56 78\n"
	if !outputContainsThumb(out, thumb) {
		t.Fatal("带空格的指纹输出应命中")
	}
	if !outputContainsThumb(out, "a1:b2:c3:d4:e5:f6:07:18:29:3a:4b:5c:6d:7e:8f:90:12:34:56:78") {
		t.Fatal("带冒号的指纹应命中")
	}
	if outputContainsThumb(out, "FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF") {
		t.Fatal("不相关指纹不应命中")
	}
	if outputContainsThumb("", thumb) {
		t.Fatal("空输出不应命中")
	}
}

func TestCertutilNotFound(t *testing.T) {
	if !certutilNotFound(fakeErr("exit status 1"), "CertUtil: -store 命令失败: 0x80092004 CRYPT_E_NOT_FOUND") {
		t.Fatal("应识别 certutil 找不到证书")
	}
	if certutilNotFound(nil, "0x80092004") {
		t.Fatal("命令成功时不该判成没找到")
	}
	if certutilNotFound(fakeErr("exit status 1"), "拒绝访问") {
		t.Fatal("权限错误不是没找到")
	}
}

type fakeErr string

func (e fakeErr) Error() string { return string(e) }
