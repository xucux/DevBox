package tools

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
)

// RSA 基础能力：生成密钥对、公钥加密、私钥解密。
// 非对称工具页（RSA / SM2 切换）见 asym.go。

// rsaState 是 RSA 面板的状态（字段只在窗口线程读写）。
type rsaState struct {
	size       int
	generating bool
	padding    int // 0 PKCS#1 v1.5，1 OAEP-SHA256

	privPEM string
	pubPEM  string

	pubKey string
	plain  string
	cipher string

	privKey   string
	cipherIn  string
	decrypted string
}

// generateRSAKey 生成密钥对：私钥 PKCS#1、公钥 PKIX，都是 PEM。
func generateRSAKey(bits int) (privPEM, pubPEM string, err error) {
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return "", "", err
	}
	privDER := x509.MarshalPKCS1PrivateKey(key)
	privPEM = string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: privDER}))

	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", "", err
	}
	pubPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))
	return privPEM, pubPEM, nil
}

// parseRSAPublicKey 接受 PKIX 或 PKCS#1 公钥。
func parseRSAPublicKey(text string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("未找到 PEM 公钥")
	}
	if parsed, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		if key, ok := parsed.(*rsa.PublicKey); ok {
			return key, nil
		}
	}
	if key, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return key, nil
	}
	return nil, errors.New("无法解析 RSA 公钥")
}

// parseRSAPrivateKey 接受 PKCS#1 或 PKCS#8 私钥。
func parseRSAPrivateKey(text string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("未找到 PEM 私钥")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if key, ok := parsed.(*rsa.PrivateKey); ok {
			return key, nil
		}
	}
	return nil, errors.New("无法解析 RSA 私钥")
}

// rsaEncrypt 加密后输出标准 Base64。
func rsaEncrypt(pubText, plain string, oaep bool) (string, error) {
	key, err := parseRSAPublicKey(pubText)
	if err != nil {
		return "", err
	}
	var cipher []byte
	if oaep {
		cipher, err = rsa.EncryptOAEP(sha256.New(), rand.Reader, key, []byte(plain), nil)
	} else {
		cipher, err = rsa.EncryptPKCS1v15(rand.Reader, key, []byte(plain))
	}
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(cipher), nil
}

// rsaDecrypt 解密标准 Base64 密文。
func rsaDecrypt(privText, cipherB64 string, oaep bool) (string, error) {
	key, err := parseRSAPrivateKey(privText)
	if err != nil {
		return "", err
	}
	decoded, err := decodeBase64(cipherB64)
	if err != nil {
		return "", fmt.Errorf("密文不是合法 Base64: %w", err)
	}
	var plain []byte
	if oaep {
		plain, err = rsa.DecryptOAEP(sha256.New(), rand.Reader, key, []byte(decoded), nil)
	} else {
		plain, err = rsa.DecryptPKCS1v15(rand.Reader, key, []byte(decoded))
	}
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
