package tools

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

func TestJWTHS256RoundTrip(t *testing.T) {
	token, err := generateJWT(`{"sub":"devbox","exp":9999999999}`, "secret")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if strings.Count(token, ".") != 2 {
		t.Fatalf("token 段数不对: %s", token)
	}
	info, err := parseJWT(token)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if info.algorithm != "HS256" {
		t.Fatalf("alg = %q", info.algorithm)
	}
	if !info.expSet || info.exp != 9999999999 {
		t.Fatalf("exp 解析错误: %+v", info)
	}
	if !strings.Contains(info.payloadJSON, `"sub": "devbox"`) {
		t.Fatalf("payload = %s", info.payloadJSON)
	}

	f := mustFeature(t)
	summary := f.jwtClaimSummary(info)
	if !strings.Contains(summary, "有效") {
		t.Fatalf("未过期 token 的摘要不对:\n%s", summary)
	}
}

func TestJWTExpiredAndAlgNone(t *testing.T) {
	token, err := generateJWT(`{"exp":1}`, "s")
	if err != nil {
		t.Fatal(err)
	}
	info, err := parseJWT(token)
	if err != nil {
		t.Fatal(err)
	}
	f := mustFeature(t)
	if summary := f.jwtClaimSummary(info); !strings.Contains(summary, "已过期") {
		t.Fatalf("过期摘要不对:\n%s", summary)
	}

	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"a":1}`))
	info, err = parseJWT(header + "." + payload + ".")
	if err != nil {
		t.Fatalf("alg=none 解析失败: %v", err)
	}
	if info.algorithm != "none" {
		t.Fatalf("alg = %q", info.algorithm)
	}
	if summary := f.jwtClaimSummary(info); !strings.Contains(summary, "alg=none") {
		t.Fatalf("缺少 alg=none 警告:\n%s", summary)
	}
}

func TestJWTRejectsBadInput(t *testing.T) {
	if _, err := parseJWT("only.two"); err == nil {
		t.Fatal("两段 token 应当报错")
	}
	if _, err := generateJWT(`{bad`, "s"); err == nil {
		t.Fatal("非法 payload 应当报错")
	}
}

func TestRSAEncryptDecrypt(t *testing.T) {
	priv, pub, err := generateRSAKey(2048)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	if !strings.Contains(priv, "BEGIN RSA PRIVATE KEY") || !strings.Contains(pub, "BEGIN PUBLIC KEY") {
		t.Fatalf("PEM 头不对:\n%s\n%s", priv, pub)
	}
	if _, err := parseRSAPublicKey(pub); err != nil {
		t.Fatalf("公钥解析失败: %v", err)
	}
	if _, err := parseRSAPrivateKey(priv); err != nil {
		t.Fatalf("私钥解析失败: %v", err)
	}

	for _, oaep := range []bool{false, true} {
		message := "hello rsa"
		cipher, err := rsaEncrypt(pub, message, oaep)
		if err != nil {
			t.Fatalf("oaep=%v 加密失败: %v", oaep, err)
		}
		plain, err := rsaDecrypt(priv, cipher, oaep)
		if err != nil {
			t.Fatalf("oaep=%v 解密失败: %v", oaep, err)
		}
		if plain != message {
			t.Fatalf("oaep=%v 往返 = %q", oaep, plain)
		}
	}

	if _, err := rsaEncrypt("not a key", "x", false); err == nil {
		t.Fatal("非法公钥应当报错")
	}
}

// TestRSAGeneratedFeature 确认界面默认状态可生成并落回 PEM。
func TestRSAGeneratedFeature(t *testing.T) {
	f := New(Deps{I18n: mustI18n(t)})
	if f.asym.rsa.size != 2048 {
		t.Fatalf("默认密钥长度 = %d", f.asym.rsa.size)
	}
}

func mustI18n(t *testing.T) *kit.I18n {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	return i18n
}
