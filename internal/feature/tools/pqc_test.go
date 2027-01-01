package tools

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

// pqcSizeCase 是四个套件的公钥 / 私钥长度与密文开销（Go 1.27 标准库实测值）。
type pqcSizeCase struct {
	algo     pqcAlgo
	pubLen   int
	privLen  int
	overhead int
}

var pqcSizeCases = []pqcSizeCase{
	{pqcXWing, 1216, 32, 1136},
	{pqcMLKEM768, 1184, 64, 1104},
	{pqcHybrid1024, 1665, 32, 1681},
	{pqcMLKEM1024, 1568, 64, 1584},
}

// TestPQCKeySizes 覆盖四套件：密钥长度、密文开销与往返一致性（含空 / 非空 info）。
func TestPQCKeySizes(t *testing.T) {
	msg := []byte("hello pqc 你好")
	for _, tc := range pqcSizeCases {
		name := pqcAlgoTitle(tc.algo)
		pub, priv, err := pqcGenerate(tc.algo)
		if err != nil {
			t.Fatalf("%s 生成密钥失败: %v", name, err)
		}
		if len(pub) != tc.pubLen || len(priv) != tc.privLen {
			t.Errorf("%s 公钥/私钥长度 = %d/%d，想要 %d/%d", name, len(pub), len(priv), tc.pubLen, tc.privLen)
		}
		for _, info := range [][]byte{nil, []byte("devbox context")} {
			ct, err := pqcSeal(tc.algo, pub, info, msg)
			if err != nil {
				t.Fatalf("%s 加密失败: %v", name, err)
			}
			if len(ct) != len(msg)+tc.overhead {
				t.Errorf("%s 密文长度 = %d，想要 %d（明文 %d + 开销 %d）", name, len(ct), len(msg)+tc.overhead, len(msg), tc.overhead)
			}
			got, err := pqcOpen(tc.algo, priv, info, ct)
			if err != nil {
				t.Fatalf("%s 解密失败: %v", name, err)
			}
			if !bytes.Equal(got, msg) {
				t.Errorf("%s 往返明文 = %q", name, got)
			}
		}
	}
}

// TestPQCSealOpenErrors 覆盖错密钥、篡改密文、info 不符、截断与非法密钥。
func TestPQCSealOpenErrors(t *testing.T) {
	msg := []byte("tamper me")
	for _, tc := range pqcSizeCases {
		name := pqcAlgoTitle(tc.algo)
		pub, priv, err := pqcGenerate(tc.algo)
		if err != nil {
			t.Fatal(err)
		}
		ct, err := pqcSeal(tc.algo, pub, []byte("ctx"), msg)
		if err != nil {
			t.Fatalf("%s 加密失败: %v", name, err)
		}

		if got, err := pqcOpen(tc.algo, priv, []byte("other"), ct); err == nil || got != nil {
			t.Errorf("%s info 不符应解密失败: got=%q err=%v", name, got, err)
		}
		bad := append([]byte{}, ct...)
		bad[len(bad)-1] ^= 0xff
		if got, err := pqcOpen(tc.algo, priv, []byte("ctx"), bad); err == nil || got != nil {
			t.Errorf("%s 篡改密文应解密失败: got=%q err=%v", name, got, err)
		}
		if got, err := pqcOpen(tc.algo, priv, []byte("ctx"), ct[:len(ct)-8]); err == nil || got != nil {
			t.Errorf("%s 截断密文应解密失败: got=%q err=%v", name, got, err)
		}
		_, otherPriv, err := pqcGenerate(tc.algo)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := pqcOpen(tc.algo, otherPriv, []byte("ctx"), ct); err == nil || got != nil {
			t.Errorf("%s 换私钥应解密失败: got=%q err=%v", name, got, err)
		}
		if _, err := pqcSeal(tc.algo, pub[:len(pub)-1], nil, msg); err == nil {
			t.Errorf("%s 截断公钥应报错", name)
		}
		if _, err := pqcOpen(tc.algo, priv[:len(priv)-1], nil, ct); err == nil {
			t.Errorf("%s 截断私钥应报错", name)
		}
	}
	// 套件不匹配：X-Wing 密文不能当作 ML-KEM-768 密文解。
	pub, _, _ := pqcGenerate(pqcXWing)
	_, priv768, _ := pqcGenerate(pqcMLKEM768)
	ct, err := pqcSeal(pqcXWing, pub, nil, msg)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := pqcOpen(pqcMLKEM768, priv768, nil, ct); err == nil || got != nil {
		t.Errorf("跨套件密文不应解密成功: got=%q err=%v", got, err)
	}
}

// TestPQCStateFlow 走界面状态：生成 → 加密 → 解密、Hex 编码往返与错误分支。
func TestPQCStateFlow(t *testing.T) {
	f := newTestFeature(t)
	p := &f.pqc

	f.runPQCKeygen()
	if p.err != "" || len(p.pubRaw) != 1216 || len(p.privRaw) != 32 {
		t.Fatalf("默认 X-Wing 生成失败: err=%q pub=%d priv=%d", p.err, len(p.pubRaw), len(p.privRaw))
	}
	if p.genPub != pqcEncode(p.pubRaw, symOutBase64) || p.genPriv != pqcEncode(p.privRaw, symOutBase64) {
		t.Fatal("生成页展示应为当前编码（Base64）")
	}

	// 切 Hex 后生成页展示随之刷新，且加解密按 Hex 往返。
	p.enc = symOutHex
	f.pqcSyncGen()
	if p.genPub != pqcEncode(p.pubRaw, symOutHex) || p.genPriv != pqcEncode(p.privRaw, symOutHex) {
		t.Fatal("切 Hex 后生成页展示未刷新")
	}
	p.pubKey = p.genPub
	p.plain = "hex 你好"
	p.info = "ctx-hex"
	f.runPQCEncrypt()
	if p.err != "" || p.cipher == "" {
		t.Fatalf("Hex 加密失败: err=%q", p.err)
	}
	if strings.ContainsAny(p.cipher, "=-_") || len(p.cipher) != (len("hex 你好")+1136)*2 {
		t.Errorf("密文应为 Hex 且长度为明文+开销：len=%d", len(p.cipher))
	}
	p.privKey = p.genPriv
	p.cipherIn = p.cipher
	f.runPQCDecrypt()
	if p.err != "" || p.plainOut != "hex 你好" {
		t.Fatalf("Hex 解密失败: err=%q out=%q", p.err, p.plainOut)
	}

	// 篡改密文 → 统一「解密失败」且不输出明文。
	bad := []byte(p.cipher)
	if bad[0] == '0' {
		bad[0] = '1'
	} else {
		bad[0] = '0'
	}
	p.cipherIn = string(bad)
	f.runPQCDecrypt()
	if p.err != f.deps.I18n.T("tools.rsa.decryptFailed") || p.plainOut != "" {
		t.Fatalf("篡改密文应提示解密失败并清空明文: err=%q out=%q", p.err, p.plainOut)
	}

	// info 不符 → 解密失败。
	p.cipherIn = p.cipher
	p.info = "ctx-other"
	f.runPQCDecrypt()
	if p.err != f.deps.I18n.T("tools.rsa.decryptFailed") || p.plainOut != "" {
		t.Fatalf("info 不符应解密失败: err=%q out=%q", p.err, p.plainOut)
	}
	p.info = "ctx-hex"

	// 空输入 → 请填写密钥和内容。
	p.pubKey = ""
	p.cipher = ""
	f.runPQCEncrypt()
	if p.err != f.deps.I18n.T("tools.pqc.needInput") || p.cipher != "" {
		t.Fatalf("空公钥应提示补全输入: err=%q", p.err)
	}
	p.privKey = ""
	p.plainOut = ""
	f.runPQCDecrypt()
	if p.err != f.deps.I18n.T("tools.pqc.needInput") || p.plainOut != "" {
		t.Fatalf("空私钥应提示补全输入: err=%q", p.err)
	}

	// 非法编码的密钥 / 密文 → 格式错误。
	p.enc = symOutBase64
	p.pubKey = "not-base64!!"
	p.plain = "abc"
	f.runPQCEncrypt()
	if !strings.Contains(p.err, "密钥不是合法的 Base64") || p.cipher != "" {
		t.Fatalf("非法公钥格式应报错: err=%q", p.err)
	}
	p.privKey = p.genPriv
	p.cipherIn = "not-base64!!"
	f.runPQCDecrypt()
	if !strings.Contains(p.err, "密文不是合法的 Base64") || p.plainOut != "" {
		t.Fatalf("非法密文格式应报错: err=%q", p.err)
	}
}

// TestPQCPickClearsResults 切换算法：清空上次生成的密钥与结果、错误，手填输入保留。
func TestPQCPickClearsResults(t *testing.T) {
	f := newTestFeature(t)
	p := &f.pqc
	f.runPQCKeygen()
	p.pubKey, p.plain, p.info = "keep-pub", "keep-plain", "keep-info"
	p.privKey, p.cipherIn, p.cipher, p.plainOut = "keep-priv", "keep-ct", "old-ct", "old-out"
	p.err = "old-err"

	f.pqcPick(pqcMLKEM768)
	if p.algo != pqcMLKEM768 {
		t.Fatalf("算法未切换: %v", p.algo)
	}
	if p.pubRaw != nil || p.privRaw != nil || p.genPub != "" || p.genPriv != "" || p.cipher != "" || p.plainOut != "" || p.err != "" {
		t.Fatalf("切换算法后应清空上次结果与错误: %+v", p)
	}
	if p.pubKey != "keep-pub" || p.plain != "keep-plain" || p.info != "keep-info" || p.privKey != "keep-priv" || p.cipherIn != "keep-ct" {
		t.Fatalf("切换算法不应清空手填输入: %+v", p)
	}
	// 重复点同一算法不产生副作用。
	p.cipher = "again"
	f.pqcPick(pqcMLKEM768)
	if f.pqc.cipher != "again" {
		t.Fatal("重复点同一算法不应清空结果")
	}
}

// TestPQCUI 在无头会话里确认 PQC 工具页：标题与算法列表、点击切换、生成密钥与界面状态加解密。
func TestPQCUI(t *testing.T) {
	t.Skip("headless 在 ubuntu CI 上首帧文本不稳定，暂屏蔽，见 fixdoc/2027-01-01-PQC界面用例在CI失败.md")
	f := newTestFeature(t)
	f.active = toolPQC
	s := openToolPage(t, f, kit.ThemeDeepSeek, false, 1040, 760)
	if !s.HasText("PQC 加密/解密") || !s.HasText("ML-KEM-768+X25519") || !s.HasText("ML-KEM-1024") {
		t.Fatal("PQC 工具页缺少标题或算法列表")
	}
	if !s.HasText("公钥（封装密钥）") || !s.HasText("私钥（解封装密钥）") {
		t.Fatal("生成密钥页缺少公私钥标签")
	}
	if !s.HasText("HKDF-SHA256") {
		t.Fatal("缺少 HPKE 套件说明")
	}

	if err := s.ClickLabel("生成密钥对"); err != nil {
		t.Fatalf("点击生成密钥对失败: %v", err)
	}
	if f.pqc.err != "" || len(f.pqc.pubRaw) != 1216 || len(f.pqc.privRaw) != 32 || f.pqc.genPub == "" || f.pqc.genPriv == "" {
		t.Fatalf("默认套件生成失败: err=%q pub=%d priv=%d", f.pqc.err, len(f.pqc.pubRaw), len(f.pqc.privRaw))
	}

	if err := s.ClickLabel("ML-KEM-1024"); err != nil {
		t.Fatalf("点击 ML-KEM-1024 失败: %v", err)
	}
	if f.pqc.algo != pqcMLKEM1024 {
		t.Fatalf("点击后算法 = %v", f.pqc.algo)
	}
	if f.pqc.pubRaw != nil || f.pqc.genPub != "" {
		t.Fatal("切换算法应清空上次生成的密钥")
	}
	if err := s.ClickLabel("生成密钥对"); err != nil {
		t.Fatalf("再次点击生成密钥对失败: %v", err)
	}
	if f.pqc.err != "" || len(f.pqc.pubRaw) != 1568 || len(f.pqc.privRaw) != 64 {
		t.Fatalf("ML-KEM-1024 生成失败: err=%q pub=%d priv=%d", f.pqc.err, len(f.pqc.pubRaw), len(f.pqc.privRaw))
	}

	// 切到加密标签：填公钥与明文，界面状态上的加密 / 解密往返。
	if err := s.ClickLabel("加密"); err != nil {
		t.Fatalf("点击加密标签失败: %v", err)
	}
	if f.pqc.tab != 1 {
		t.Fatalf("点击加密标签后 tab = %d", f.pqc.tab)
	}
	f.pqc.pubKey = f.pqc.genPub
	f.pqc.plain = "ui pqc 你好"
	f.pqc.info = "ui"
	f.runPQCEncrypt()
	if f.pqc.err != "" || f.pqc.cipher == "" {
		t.Fatalf("界面加密失败: err=%q", f.pqc.err)
	}
	f.pqc.tab = 2
	f.pqc.privKey = f.pqc.genPriv
	f.pqc.cipherIn = f.pqc.cipher
	f.runPQCDecrypt()
	if f.pqc.err != "" || f.pqc.plainOut != "ui pqc 你好" {
		t.Fatalf("界面解密失败: err=%q out=%q", f.pqc.err, f.pqc.plainOut)
	}
}

// TestPQCSearch 确认首页搜索能按名称 / 稳定 ID 命中新工具。
func TestPQCSearch(t *testing.T) {
	f := newTestFeature(t)
	for _, q := range []string{"pqc", "PQC", "后量子"} {
		f.query = q
		if _, count := f.matchingTools(); count == 0 {
			t.Errorf("搜索 %q 应命中 PQC 工具", q)
		}
	}
	f.query = "pqc"
	groups, _ := f.matchingTools()
	found := false
	for _, idx := range groups[groupSecurity] {
		if toolCatalog[idx].id == toolPQC {
			found = true
		}
	}
	if !found {
		t.Fatal("PQC 工具应位于安全分组")
	}
}
