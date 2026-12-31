package tools

import (
	"crypto/cipher"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatalf("非法十六进制 %q: %v", s, err)
	}
	return b
}

// encryptBlock 用分组实例加密一个分组（ECB 语义）。
func encryptBlock(t *testing.T, b cipher.Block, pt []byte) []byte {
	t.Helper()
	out := make([]byte, len(pt))
	b.Encrypt(out, pt)
	return out
}

func TestSymBlockVectors(t *testing.T) {
	cases := []struct {
		name string
		algo symAlgo
		key  string
		pt   string
		ct   string
	}{
		{"SM4", symSM4, "0123456789abcdeffedcba9876543210", "0123456789abcdeffedcba9876543210", "681edf34d206965e86b3e94f536e4246"},
		{"AES-128", symAES, "000102030405060708090a0b0c0d0e0f", "00112233445566778899aabbccddeeff", "69c4e0d86a7b0430d8cdb78070b4c55a"},
		{"DES", symDES, "133457799bbcdff1", "0123456789abcdef", "85e813540f0ab405"},
		{"Blowfish", symBlowfish, "0000000000000000", "0000000000000000", "4ef997456198dd78"},
	}
	for _, tc := range cases {
		block, err := symBlock(tc.algo, mustHex(t, tc.key))
		if err != nil {
			t.Fatalf("%s 构造失败: %v", tc.name, err)
		}
		got := encryptBlock(t, block, mustHex(t, tc.pt))
		if hex.EncodeToString(got) != tc.ct {
			t.Errorf("%s 向量不符:\n got %x\nwant %s", tc.name, got, tc.ct)
		}
		dec := make([]byte, len(got))
		block.Decrypt(dec, got)
		if hex.EncodeToString(dec) != strings.ReplaceAll(tc.pt, " ", "") {
			t.Errorf("%s 解密回不到明文: %x", tc.name, dec)
		}
	}
}

// TestRC2Vectors 覆盖 RFC 2268 附带的各有效密钥位数与长度向量。
func TestRC2Vectors(t *testing.T) {
	cases := []struct {
		key  string
		bits int
		pt   string
		ct   string
	}{
		{"0000000000000000", 63, "0000000000000000", "ebb773f993278eff"},
		{"ffffffffffffffff", 64, "ffffffffffffffff", "278b27e42e2f0d49"},
		{"3000000000000000", 64, "1000000000000001", "30649edf9be7d2c2"},
		{"88", 64, "0000000000000000", "61a8a244adacccf0"},
		{"88bca90e90875a", 64, "0000000000000000", "6ccf4308974c267f"},
		{"88bca90e90875a7f0f79c384627bafb2", 64, "0000000000000000", "1a807d272bbe5db1"},
		{"88bca90e90875a7f0f79c384627bafb2", 128, "0000000000000000", "2269552ab0f85ca6"},
		{"88bca90e90875a7f0f79c384627bafb216f80a6f85920584c42fceb0be255daf1e", 129, "0000000000000000", "5b78d3a43dfff1f1"},
		// 工具默认 T1 = 1024：无收缩，用零密钥/全 1 明文往返即可。
		{"0000000000000000", 1024, "0000000000000000", ""},
	}
	for _, tc := range cases {
		block, err := newRC2Cipher(mustHex(t, tc.key), tc.bits)
		if err != nil {
			t.Fatalf("RC2(%s, T1=%d) 构造失败: %v", tc.key, tc.bits, err)
		}
		got := encryptBlock(t, block, mustHex(t, tc.pt))
		if tc.ct != "" && hex.EncodeToString(got) != tc.ct {
			t.Errorf("RC2 T1=%d key=%s:\n got %x\nwant %s", tc.bits, tc.key, got, tc.ct)
		}
		dec := make([]byte, len(got))
		block.Decrypt(dec, got)
		if hex.EncodeToString(dec) != strings.ReplaceAll(tc.pt, " ", "") {
			t.Errorf("RC2 T1=%d 解密不符: %x", tc.bits, dec)
		}
	}
}

// TestRC5Vectors 取 RFC 2040 §9.3 中 IV=0（等价单分组加密）的结果。
func TestRC5Vectors(t *testing.T) {
	cases := []struct {
		key    string
		rounds int
		pt     string
		ct     string
	}{
		{"0102030405", 12, "ffffffffffffffff", "97e0787837ed317f"},
		{"0102030405060708", 12, "ffffffffffffffff", "e493f1c1bb4d6e8c"},
		{"0102030405", 8, "ffffffffffffffff", "7875dbf6738c6478"},
	}
	for _, tc := range cases {
		block, err := newRC5Cipher(mustHex(t, tc.key), tc.rounds)
		if err != nil {
			t.Fatalf("RC5 构造失败: %v", err)
		}
		got := encryptBlock(t, block, mustHex(t, tc.pt))
		if hex.EncodeToString(got) != tc.ct {
			t.Errorf("RC5 r=%d key=%s:\n got %x\nwant %s", tc.rounds, tc.key, got, tc.ct)
		}
		dec := make([]byte, len(got))
		block.Decrypt(dec, got)
		if hex.EncodeToString(dec) != tc.pt {
			t.Errorf("RC5 r=%d 解密不符: %x", tc.rounds, dec)
		}
	}
}

// TestRC6Vectors 覆盖零密钥向量、IETF draft 向量与 24 / 32 字节密钥。
func TestRC6Vectors(t *testing.T) {
	cases := []struct {
		key string
		pt  string
		ct  string
	}{
		{"00000000000000000000000000000000", "00000000000000000000000000000000", "8fc3a53656b1f778c129df4e9848a41e"},
		{"000102030405060708090a0b0c0d0e0f", "000102030405060708090a0b0c0d0e0f", "3a96f9c7f6755cfe46f00e3dcd5d2a3c"},
		{"000102030405060708090a0b0c0d0e0f1011121314151617", "00112233445566778899aabbccddeeff", "37e13fb5351bd78d3e7912fdc5f80fcd"},
		{"000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f", "00112233445566778899aabbccddeeff", "e5c82d388ed59b96ee87e3f48a6e879e"},
	}
	for _, tc := range cases {
		block, err := newRC6Cipher(mustHex(t, tc.key), 20)
		if err != nil {
			t.Fatalf("RC6 构造失败: %v", err)
		}
		got := encryptBlock(t, block, mustHex(t, tc.pt))
		if hex.EncodeToString(got) != tc.ct {
			t.Errorf("RC6 key=%s:\n got %x\nwant %s", tc.key, got, tc.ct)
		}
		dec := make([]byte, len(got))
		block.Decrypt(dec, got)
		if hex.EncodeToString(dec) != tc.pt {
			t.Errorf("RC6 解密不符: %x", dec)
		}
	}
}

// TestRabbitVectors 取 RFC 4503 附录 A 的密钥流向量。
func TestRabbitVectors(t *testing.T) {
	cases := []struct {
		key string
		iv  string
		ks  string
	}{
		{
			"00000000000000000000000000000000", "",
			"b15754f036a5d6ecf56b45261c4af702" +
				"88e8d815c59c0c397b696c4789c68aa7" +
				"f416a1c3700cd451da68d1881673d696",
		},
		{
			"912813292e3d36fe3bfc62f1dc51c3ac", "",
			"3d2df3c83ef627a1e97fc38487e2519c" +
				"f576cd61f4405b8896bf53aa8554fc19" +
				"e5547473fbdb43508ae53b20204d4c5e",
		},
		{
			"00000000000000000000000000000000", "0000000000000000",
			"c6a7275ef85495d87ccd5d376705b7ed" +
				"5f29a6ac04f5efd47b8f293270dc4a8d" +
				"2ade822b29de6c1ee52bdb8a47bf8f66",
		},
		{
			"00000000000000000000000000000000", "c373f575c1267e59",
			"1fcd4eb9580012e2e0dccc9222017d6d" +
				"a75f4e10d12125017b2499ffed936f2e" +
				"ebc112c393e738392356bdd012029ba7",
		},
		{
			"00000000000000000000000000000000", "a6eb561ad2f41727",
			"445ad8c805858dbf70b6af23a151104d" +
				"96c8f27947f42c5baeae67c6acc35b03" +
				"9fcbfc895fa71c17313df034f01551cb",
		},
	}
	for _, tc := range cases {
		var iv []byte
		if tc.iv != "" {
			iv = mustHex(t, tc.iv)
		}
		r, err := newRabbitCipher(mustHex(t, tc.key), iv)
		if err != nil {
			t.Fatalf("Rabbit 构造失败: %v", err)
		}
		zeros := make([]byte, 48)
		out := make([]byte, 48)
		r.xorKeyStream(out, zeros)
		if got := hex.EncodeToString(out); got != tc.ks {
			t.Errorf("Rabbit key=%s iv=%s 密钥流不符:\n got %s\nwant %s", tc.key, tc.iv, got, tc.ks)
		}
	}
}

func TestRC4Keystream(t *testing.T) {
	s := symState{algo: symRC4, key: "Key", input: "Plaintext", outFmt: symOutHex}
	got, err := symDo(s, true, mustI18n(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(got, "bbf316e8d940af0ad3") {
		t.Fatalf("RC4 = %s", got)
	}
	back, err := symDo(symState{algo: symRC4, key: "Key", input: got, outFmt: symOutHex}, false, mustI18n(t))
	if err != nil {
		t.Fatal(err)
	}
	if back != "Plaintext" {
		t.Fatalf("RC4 解密 = %q", back)
	}
}

// TestSymRoundTrips 覆盖工具层所有对称算法的加密→解密往返。
func TestSymRoundTrips(t *testing.T) {
	i18n := mustI18n(t)
	cases := []struct {
		name string
		st   symState
	}{
		{"AES-ECB", symState{algo: symAES, key: "0123456789abcdef", mode: symModeECB, pad: symPadPKCS7}},
		{"AES-CBC", symState{algo: symAES, key: "0123456789abcdef", iv: "0123456789abcdef", mode: symModeCBC, pad: symPadPKCS7}},
		{"AES-CBC-zero", symState{algo: symAES, key: "0123456789abcdef", iv: "0123456789abcdef", mode: symModeCBC, pad: symPadZero}},
		{"AES-CBC-none", symState{algo: symAES, key: "0123456789abcdef", iv: "0123456789abcdef", mode: symModeCBC, pad: symPadNone}},
		{"AES-CFB", symState{algo: symAES, key: "0123456789abcdef", iv: "0123456789abcdef", mode: symModeCFB}},
		{"AES-OFB", symState{algo: symAES, key: "0123456789abcdef", iv: "0123456789abcdef", mode: symModeOFB}},
		{"AES-CTR", symState{algo: symAES, key: "0123456789abcdef", iv: "0123456789abcdef", mode: symModeCTR}},
		{"AES-GCM", symState{algo: symAES, key: "0123456789abcdef", iv: "0123456789ab", mode: symModeGCM}},
		{"AES-hex", symState{algo: symAES, key: "00112233445566778899aabbccddeeff", keyFmt: symFmtHex, mode: symModeECB, pad: symPadPKCS7, outFmt: symOutHex}},
		{"SM4", symState{algo: symSM4, key: "0123456789abcdef"}},
		{"DES", symState{algo: symDES, key: "12345678", mode: symModeCBC, iv: "87654321"}},
		{"3DES-24", symState{algo: symTripleDES, key: "0123456789abcdef01234567", mode: symModeCBC, iv: "12345678"}},
		{"3DES-16", symState{algo: symTripleDES, key: "0123456789abcdef", mode: symModeECB}},
		{"RC2", symState{algo: symRC2, key: "secret", mode: symModeCBC, iv: "12345678"}},
		{"RC5", symState{algo: symRC5, key: "secret", mode: symModeCBC, iv: "12345678"}},
		{"RC6", symState{algo: symRC6, key: "0123456789abcdef", mode: symModeCBC, iv: "0123456789abcdef"}},
		{"Blowfish", symState{algo: symBlowfish, key: "secret", mode: symModeCBC, iv: "12345678"}},
		{"RC4", symState{algo: symRC4, key: "secret"}},
		{"Rabbit-noiv", symState{algo: symRabbit, key: "0123456789abcdef"}},
		{"Rabbit-iv", symState{algo: symRabbit, key: "0123456789abcdef", iv: "12345678"}},
		{"XOR", symState{algo: symXOR, key: "k3y", outFmt: symOutHex}},
		{"Morse", symState{algo: symMorse}},
		{"Caesar", symState{algo: symCaesar, shift: 3}},
	}
	plain := "Hello, DevBox! 你好，世界 0123456789"
	for _, tc := range cases {
		st := tc.st
		st.input = plain
		if st.algo == symMorse {
			st.input = "Hello, DevBox 0123456789"
		}
		if st.algo == symAES && st.pad == symPadNone {
			st.input = "0123456789abcdef" // 不填充要求长度为块大小整数倍
		}
		if st.algo == symRC2 || st.algo == symRC5 || st.algo == symRC6 || st.algo == symBlowfish {
			st.pad = symPadPKCS7
		}
		enc, err := symDo(st, true, i18n)
		if err != nil {
			t.Fatalf("%s 加密失败: %v", tc.name, err)
		}
		if enc == "" || enc == st.input {
			t.Fatalf("%s 输出可疑: %q", tc.name, enc)
		}
		decState := st
		decState.input = enc
		dec, err := symDo(decState, false, i18n)
		if err != nil {
			t.Fatalf("%s 解密失败: %v", tc.name, err)
		}
		want := st.input
		if st.algo == symMorse {
			want = strings.ToUpper(want) // 摩斯码表只有大写
		}
		if dec != want {
			t.Errorf("%s 往返不一致:\n got %q\nwant %q", tc.name, dec, want)
		}
	}
}

func TestClassicCiphers(t *testing.T) {
	if got := caesarShift("Hello, 世界!", 3); got != "Khoor, 世界!" {
		t.Fatalf("凯撒加密 = %q", got)
	}
	if got := caesarShift("Khoor, 世界!", -3); got != "Hello, 世界!" {
		t.Fatalf("凯撒解密 = %q", got)
	}
	if got := xorBytes([]byte{0x01, 0x02, 0x03}, []byte{0x01}); string(got) != string([]byte{0x00, 0x03, 0x02}) {
		t.Fatalf("异或 = %x", got)
	}

	code, err := morseEncode("SOS help 42")
	if err != nil {
		t.Fatal(err)
	}
	if code != "... --- ... / .... . .-.. .--. / ....- ..---" {
		t.Fatalf("摩斯编码 = %q", code)
	}
	text, err := morseDecode(code)
	if err != nil {
		t.Fatal(err)
	}
	if text != "SOS HELP 42" {
		t.Fatalf("摩斯解码 = %q", text)
	}
	if _, err := morseEncode("你好"); err == nil {
		t.Fatal("中文应报不支持")
	}
	if _, err := morseDecode("...... ...."); err == nil {
		t.Fatal("非法摩斯码应报错")
	}
}

// TestSymErrors 检查常见误操作给出的提示，避免直接暴露 panic 或英文底层错误。
func TestSymErrors(t *testing.T) {
	i18n := mustI18n(t)
	cases := []struct {
		name    string
		st      symState
		decrypt bool
		want    string
	}{
		{"empty-input", symState{algo: symAES, key: "0123456789abcdef"}, false, "输入"},
		{"empty-key", symState{algo: symAES, input: "hi"}, false, "密钥"},
		{"short-aes-key", symState{algo: symAES, key: "short", input: "hi"}, false, "AES"},
		{"short-des-key", symState{algo: symDES, key: "short", input: "hi"}, false, "8"},
		{"bad-hex-key", symState{algo: symAES, key: "zz", keyFmt: symFmtHex, input: "hi"}, false, "Hex"},
		{"missing-iv", symState{algo: symAES, key: "0123456789abcdef", mode: symModeCBC, input: "hi"}, false, "IV"},
		{"short-iv", symState{algo: symAES, key: "0123456789abcdef", iv: "abc", mode: symModeCBC, input: "hi"}, false, "16"},
		{"gcm-iv", symState{algo: symAES, key: "0123456789abcdef", iv: "0123456789abcdef", mode: symModeGCM, input: "hi"}, false, "12"},
		{"bad-base64-cipher", symState{algo: symAES, key: "0123456789abcdef", input: "!!!not-base64!!!"}, true, "Base64"},
	}
	for _, tc := range cases {
		_, err := symDo(tc.st, !tc.decrypt, i18n)
		if err == nil {
			t.Fatalf("%s 应报错", tc.name)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s 错误文案 %q 不含 %q", tc.name, err.Error(), tc.want)
		}
	}

	if _, err := symDo(symState{algo: symMorse, input: "你好"}, true, i18n); err == nil || !strings.Contains(err.Error(), "摩斯") {
		t.Fatalf("摩斯非法字符错误 = %v", err)
	}

	// 错误密钥解 PKCS#7 数据应给出填充校验失败。
	enc, err := symDo(symState{algo: symAES, key: "0123456789abcdef", input: "hello"}, true, i18n)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := symDo(symState{algo: symAES, key: "fedcba9876543210", input: enc}, false, i18n); err == nil {
		t.Fatal("错误密钥解密应报错")
	}

	// 不填充且长度非块整数倍。
	if _, err := symDo(symState{algo: symAES, key: "0123456789abcdef", pad: symPadNone, input: "abc"}, true, i18n); err == nil {
		t.Fatal("不填充长度不符应报错")
	}
}

// TestSM2KeygenAndCrypt 覆盖 SM2 密钥 PEM 与 C1C3C2 / C1C2C3 两种拼接顺序。
func TestSM2KeygenAndCrypt(t *testing.T) {
	priv, pub, err := generateSM2Key()
	if err != nil {
		t.Fatalf("生成 SM2 密钥失败: %v", err)
	}
	if !strings.Contains(priv, "BEGIN PRIVATE KEY") || !strings.Contains(pub, "BEGIN PUBLIC KEY") {
		t.Fatalf("PEM 头不对:\n%s\n%s", priv, pub)
	}
	if _, err := parseSM2PublicKey(pub); err != nil {
		t.Fatalf("解析 SM2 公钥失败: %v", err)
	}
	if _, err := parseSM2PrivateKey(priv); err != nil {
		t.Fatalf("解析 SM2 私钥失败: %v", err)
	}
	for _, c1c2c3 := range []bool{false, true} {
		ct, err := sm2Encrypt(pub, []byte("hello sm2 你好"), c1c2c3)
		if err != nil {
			t.Fatalf("c1c2c3=%v 加密失败: %v", c1c2c3, err)
		}
		pt, err := sm2Decrypt(priv, ct, c1c2c3)
		if err != nil {
			t.Fatalf("c1c2c3=%v 解密失败: %v", c1c2c3, err)
		}
		if string(pt) != "hello sm2 你好" {
			t.Fatalf("c1c2c3=%v 往返 = %q", c1c2c3, pt)
		}
	}
	if _, err := parseSM2PublicKey("not a key"); err == nil {
		t.Fatal("非法公钥应报错")
	}
}

// TestSymUISwitch 在无头会话里确认对称工具页：算法列表点击切换、参数区随模式变化。
func TestSymUISwitch(t *testing.T) {
	f := newTestFeature(t)
	f.active = toolSym
	f.sym.algo = symAES
	f.sym.key = "0123456789abcdef"
	f.sym.iv = "0123456789ab"
	f.sym.mode = symModeGCM
	f.sym.input = "hello"
	f.runSym(true)
	if f.sym.output == "" || f.sym.err != "" {
		t.Fatalf("AES-GCM 加密失败: out=%q err=%q", f.sym.output, f.sym.err)
	}

	s := openToolPage(t, f, kit.ThemeDeepSeek, false, 1040, 760)
	if !s.HasText("对称加密/解密") || !s.HasText("摩斯密码") || !s.HasText("凯撒密码") {
		t.Fatal("对称工具页缺少标题或算法列表")
	}
	if err := s.ClickLabel("DES"); err != nil {
		t.Fatalf("点击算法 DES 失败: %v", err)
	}
	if f.sym.algo != symDES {
		t.Fatalf("点击 DES 后算法 = %v", f.sym.algo)
	}
	if f.sym.mode == symModeGCM {
		t.Fatal("8 字节分组不应保留 GCM 模式")
	}
	if f.sym.output != "" || f.sym.err != "" {
		t.Fatalf("切换算法应清空结果与错误: %q %q", f.sym.output, f.sym.err)
	}
}

// TestAsymUISwitch 在无头会话里确认非对称工具页：算法列表含 RSA/SM2，可切到 SM2 并生成密钥。
func TestAsymUISwitch(t *testing.T) {
	f := newTestFeature(t)
	f.active = toolRSA
	s := openToolPage(t, f, kit.ThemeDeepSeek, false, 1040, 760)
	if !s.HasText("非对称加密/解密") || !s.HasText("生成密钥") {
		t.Fatal("非对称工具页缺少标题或标签")
	}
	if err := s.ClickLabel("SM2"); err != nil {
		t.Fatalf("点击 SM2 失败: %v", err)
	}
	if f.asym.algo != asymSM2 {
		t.Fatalf("点击 SM2 后算法 = %v", f.asym.algo)
	}
	if err := s.ClickLabel("生成密钥对"); err != nil {
		t.Fatalf("点击生成密钥对失败: %v", err)
	}
	if !strings.Contains(f.asym.sm2.privPEM, "BEGIN PRIVATE KEY") || !strings.Contains(f.asym.sm2.pubPEM, "BEGIN PUBLIC KEY") {
		t.Fatalf("SM2 密钥未生成: %q %q", f.asym.sm2.privPEM, f.asym.sm2.pubPEM)
	}

	// 走一遍界面状态上的加密 / 解密。
	f.asym.tab = 1
	f.asym.sm2.pubKey = f.asym.sm2.pubPEM
	f.asym.sm2.plain = "ui sm2"
	f.runSM2Encrypt()
	if f.asym.sm2.cipher == "" || f.asym.err != "" {
		t.Fatalf("SM2 界面加密失败: %q %q", f.asym.sm2.cipher, f.asym.err)
	}
	f.asym.tab = 2
	f.asym.sm2.privKey = f.asym.sm2.privPEM
	f.asym.sm2.cipherIn = f.asym.sm2.cipher
	f.runSM2Decrypt()
	if f.asym.sm2.decrypted != "ui sm2" || f.asym.err != "" {
		t.Fatalf("SM2 界面解密失败: %q %q", f.asym.sm2.decrypted, f.asym.err)
	}
}

// TestSM2SignVerify 覆盖 SM2 签名/验签：默认与自定义 UID、改消息、篡改签名、错误公钥。
func TestSM2SignVerify(t *testing.T) {
	priv, pub, err := generateSM2Key()
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("sign me 你好")
	sig, err := sm2Sign(priv, msg, nil)
	if err != nil {
		t.Fatalf("签名失败: %v", err)
	}
	if ok, err := sm2Verify(pub, msg, nil, sig); err != nil || !ok {
		t.Fatalf("默认 UID 验签失败: ok=%v err=%v", ok, err)
	}
	if ok, _ := sm2Verify(pub, msg, []byte(sm2DefaultUID), sig); !ok {
		t.Fatal("显式默认 UID 应与留空一致")
	}
	if ok, _ := sm2Verify(pub, []byte("tampered"), nil, sig); ok {
		t.Fatal("改消息后不应验签通过")
	}
	bad := append([]byte{}, sig...)
	bad[len(bad)-1] ^= 0xff
	if ok, _ := sm2Verify(pub, msg, nil, bad); ok {
		t.Fatal("篡改签名不应验签通过")
	}

	uid := []byte("alice@example.com")
	sig2, err := sm2Sign(priv, msg, uid)
	if err != nil {
		t.Fatalf("自定义 UID 签名失败: %v", err)
	}
	if ok, _ := sm2Verify(pub, msg, uid, sig2); !ok {
		t.Fatal("自定义 UID 验签失败")
	}
	if ok, _ := sm2Verify(pub, msg, nil, sig2); ok {
		t.Fatal("UID 不同不应验签通过")
	}

	otherPriv, otherPub, err := generateSM2Key()
	if err != nil {
		t.Fatal(err)
	}
	_ = otherPriv
	if ok, _ := sm2Verify(otherPub, msg, nil, sig); ok {
		t.Fatal("换公钥不应验签通过")
	}
	if _, err := sm2Verify("not a key", msg, nil, sig); err == nil {
		t.Fatal("非法公钥应报错")
	}
	if _, err := sm2Sign("not a key", msg, nil); err == nil {
		t.Fatal("非法私钥应报错")
	}
}

// TestSM2SignVerifyUI 走界面状态：切到 SM2 出现签名/验签标签，签名→验签→篡改失败；切回 RSA 回落标签。
func TestSM2SignVerifyUI(t *testing.T) {
	f := newTestFeature(t)
	f.active = toolRSA
	s := openToolPage(t, f, kit.ThemeDeepSeek, false, 1040, 760)
	if err := s.ClickLabel("SM2"); err != nil {
		t.Fatalf("点击 SM2 失败: %v", err)
	}
	if !s.HasText("验签") || !s.HasText("签名") {
		t.Fatal("SM2 应显示签名 / 验签标签")
	}
	if err := s.ClickLabel("签名"); err != nil {
		t.Fatalf("点击签名标签失败: %v", err)
	}
	if f.asym.tab != 3 {
		t.Fatalf("点击签名标签后 tab = %d", f.asym.tab)
	}

	priv, pub, err := generateSM2Key()
	if err != nil {
		t.Fatal(err)
	}
	f.asym.sm2.signPrivKey = priv
	f.asym.sm2.signMsg = "hello sign"
	f.runSM2Sign()
	if f.asym.sm2.signature == "" || f.asym.err != "" {
		t.Fatalf("SM2 签名失败: sig=%q err=%q", f.asym.sm2.signature, f.asym.err)
	}

	f.asym.tab = 4
	f.asym.sm2.verifyPubKey = pub
	f.asym.sm2.verifyMsg = "hello sign"
	f.asym.sm2.verifySig = f.asym.sm2.signature
	f.runSM2Verify()
	if f.asym.sm2.verifyResult != 1 || f.asym.err != "" {
		t.Fatalf("SM2 验签应通过: result=%d err=%q", f.asym.sm2.verifyResult, f.asym.err)
	}
	f.asym.sm2.verifyMsg = "tampered"
	f.runSM2Verify()
	if f.asym.sm2.verifyResult != 2 {
		t.Fatalf("篡改消息后应验签不通过: result=%d", f.asym.sm2.verifyResult)
	}
	f.asym.sm2.verifySig = "not-base64!!"
	f.runSM2Verify()
	if f.asym.err == "" || f.asym.sm2.verifyResult != 0 {
		t.Fatalf("非法签名格式应报错且清空结果: err=%q result=%d", f.asym.err, f.asym.sm2.verifyResult)
	}

	// 切回 RSA：签名/验签标签不存在，tab 回落到生成密钥。
	f.asym.err = ""
	f.asymPick(asymRSA)
	if f.asym.tab != 0 {
		t.Fatalf("切回 RSA 后 tab 应回落到 0，得到 %d", f.asym.tab)
	}
}

// TestSymSwitchModeFallback 确认小分组算法切回后不会残留 GCM，且 ECB 时不需要 IV。
func TestSymSwitchModeFallback(t *testing.T) {
	f := newTestFeature(t)
	f.sym.mode = symModeGCM
	f.symPick(symDES)
	if f.sym.mode != symModeECB {
		t.Fatalf("切到 DES 后 mode = %d，应为 ECB", f.sym.mode)
	}
	f.sym.key = "12345678"
	f.sym.input = "abc"
	f.runSym(true)
	if f.sym.output == "" || f.sym.err != "" {
		t.Fatalf("DES-ECB 不需要 IV: out=%q err=%q", f.sym.output, f.sym.err)
	}
	if got := symModesFor(symDES); len(got) != 5 {
		t.Fatalf("DES 模式数 = %d", len(got))
	}
}
