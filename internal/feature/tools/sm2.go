package tools

import (
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/pem"
	"errors"

	"github.com/emmansun/gmsm/pkcs8"
	"github.com/emmansun/gmsm/sm2"
	"github.com/emmansun/gmsm/smx509"
)

// SM2 基于 gmsm：密钥为 PEM（私钥 PKCS#8 PRIVATE KEY，公钥 PKIX PUBLIC KEY），
// 密文为非 ASN.1 拼接格式（0x04 || X || Y || C3 || C2 或 C1C2C3）。

// generateSM2Key 生成 SM2 密钥对，返回 PKCS#8 私钥 PEM 与 PKIX 公钥 PEM。
func generateSM2Key() (privPEM, pubPEM string, err error) {
	key, err := sm2.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	privDER, err := pkcs8.MarshalPrivateKey(key, nil, nil)
	if err != nil {
		return "", "", err
	}
	privPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}))

	pubDER, err := smx509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", "", err
	}
	pubPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))
	return privPEM, pubPEM, nil
}

// parseSM2PublicKey 解析 SM2 公钥 PEM（PKIX）。
func parseSM2PublicKey(text string) (*ecdsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("未找到 PEM 公钥")
	}
	parsed, err := smx509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*ecdsa.PublicKey)
	if !ok || !sm2.IsSM2PublicKey(key) {
		return nil, errors.New("不是 SM2 公钥")
	}
	return key, nil
}

// parseSM2PrivateKey 解析 SM2 私钥 PEM：兼容 PKCS#8（PRIVATE KEY）与 SEC1（EC PRIVATE KEY）。
func parseSM2PrivateKey(text string) (*sm2.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("未找到 PEM 私钥")
	}
	if block.Type == "EC PRIVATE KEY" {
		return smx509.ParseSM2PrivateKey(block.Bytes)
	}
	key, err := pkcs8.ParsePKCS8PrivateKeySM2(block.Bytes)
	if err != nil {
		return nil, err
	}
	return key, nil
}

// sm2Encrypt 用 SM2 公钥加密；c1c2c3 为 true 时按旧拼接顺序 C1C2C3。
func sm2Encrypt(pubText string, plain []byte, c1c2c3 bool) ([]byte, error) {
	pub, err := parseSM2PublicKey(pubText)
	if err != nil {
		return nil, err
	}
	order := sm2.C1C3C2
	if c1c2c3 {
		order = sm2.C1C2C3
	}
	opts := sm2.NewPlainEncrypterOpts(sm2.MarshalUncompressed, order)
	return sm2.Encrypt(rand.Reader, pub, plain, opts)
}

// sm2Decrypt 用 SM2 私钥解密；c1c2c3 指定密文的拼接顺序。
func sm2Decrypt(privText string, cipher []byte, c1c2c3 bool) ([]byte, error) {
	priv, err := parseSM2PrivateKey(privText)
	if err != nil {
		return nil, err
	}
	order := sm2.C1C3C2
	if c1c2c3 {
		order = sm2.C1C2C3
	}
	opts := sm2.NewPlainDecrypterOpts(order)
	return priv.Decrypt(rand.Reader, cipher, opts)
}

// sm2Sign 用 SM2 私钥对原始消息签名（GB/T 32918.2），返回 ASN.1 DER 签名。
// uid 为空时使用默认用户 ID「1234567812345678」。
func sm2Sign(privText string, msg, uid []byte) ([]byte, error) {
	priv, err := parseSM2PrivateKey(privText)
	if err != nil {
		return nil, err
	}
	return priv.Sign(rand.Reader, msg, sm2.NewSM2SignerOption(true, uid))
}

// sm2Verify 验证 SM2 的 ASN.1 DER 签名；返回签名是否有效（密钥解析失败另行报错）。
func sm2Verify(pubText string, msg, uid, sig []byte) (bool, error) {
	pub, err := parseSM2PublicKey(pubText)
	if err != nil {
		return false, err
	}
	return sm2.VerifyASN1WithSM2(pub, uid, msg, sig), nil
}
