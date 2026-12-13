package translate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// 腾讯云 TC3 的固定向量（SecretID/SecretKey/时间戳/请求体都写死）。
//
// 期望值同样由独立实现算出。canonical request 里 content-type 的**空格**是最常见的
// 签名失败点，这条向量会把它钉住。
const (
	tencentVectorPayload   = `{"ProjectId":0,"Source":"en","SourceText":"Hello","Target":"zh"}`
	tencentVectorURI       = "/"
	tencentVectorHost      = "tmt.tencentcloudapi.com"
	tencentVectorSecretID  = "AKIDEXAMPLEdevbox0000000000000000"
	tencentVectorSecretKey = "devbox-example-secret-key"
	tencentVectorTS        = int64(1700000000)
	tencentVectorDate      = "2023-11-14"
	tencentVectorSignature = "c4e3499be1b8f6002ea1ea90913a0c2ac2b4f395b9589c9e4a04605311c99e74"
	tencentVectorCanonical = "POST\n/\n\ncontent-type:application/json; charset=utf-8\nhost:tmt.tencentcloudapi.com\n\ncontent-type;host\na624e9b235032fe8a4481ded4c7933179af7f51ee0da3c6e5141b7efd90f567b"
	tencentVectorToSign    = "TC3-HMAC-SHA256\n1700000000\n2023-11-14/tmt/tc3_request\n50ff225565dc86175cc30ac0c3e504505137054e03284dc780ae405deeac941a"
)

func TestTencentSignatureVector(t *testing.T) {
	canonical := tencentCanonicalRequest(tencentVectorURI, tencentVectorHost, tencentContentType, []byte(tencentVectorPayload))
	if canonical != tencentVectorCanonical {
		t.Fatalf("canonical 不一致:\n got %q\nwant %q", canonical, tencentVectorCanonical)
	}
	toSign := tencentStringToSign(tencentVectorTS, tencentVectorDate, canonical)
	if toSign != tencentVectorToSign {
		t.Fatalf("待签名串不一致:\n got %q\nwant %q", toSign, tencentVectorToSign)
	}
	sig := tencentSignature(tencentVectorSecretKey, tencentVectorDate, toSign)
	if sig != tencentVectorSignature {
		t.Fatalf("签名不一致: got %s want %s", sig, tencentVectorSignature)
	}
	wantAuth := "TC3-HMAC-SHA256 Credential=" + tencentVectorSecretID + "/2023-11-14/tmt/tc3_request, " +
		"SignedHeaders=content-type;host, Signature=" + tencentVectorSignature
	if got := tencentAuthorization(tencentVectorSecretID, tencentVectorDate, sig); got != wantAuth {
		t.Fatalf("Authorization 不一致:\n got %s\nwant %s", got, wantAuth)
	}
}

// 端到端：请求体字段顺序、Header、路径都要对（腾讯云业务错误也返回 200，所以成功分支必须先过）。
func TestTencentTranslateRequestShape(t *testing.T) {
	var (
		gotBody   string
		gotHeader http.Header
		gotPath   string
		gotHost   string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		gotBody, gotHeader, gotPath, gotHost = string(raw), r.Header.Clone(), r.URL.Path, r.Host
		_, _ = w.Write([]byte(`{"Response":{"Source":"en","Target":"zh","TargetText":"你好","RequestId":"r1"}}`))
	}))
	defer srv.Close()

	e := NewTencent(TencentOptions{
		SecretID:  tencentVectorSecretID,
		SecretKey: tencentVectorSecretKey,
		Endpoint:  srv.URL,
		Now:       func() time.Time { return time.Unix(tencentVectorTS, 0) },
	})
	res, err := e.Translate(context.Background(), Request{Text: "Hello", Source: LangEN, Target: LangZH})
	if err != nil {
		t.Fatalf("翻译失败: %v", err)
	}
	if res.Text != "你好" || res.Detected != LangEN {
		t.Fatalf("结果解析不对: %+v", res)
	}
	if gotPath != "/" {
		t.Fatalf("请求路径 %q，期望 /", gotPath)
	}
	if gotBody != tencentVectorPayload {
		t.Fatalf("请求体不一致:\n got %s\nwant %s", gotBody, tencentVectorPayload)
	}
	if gotHeader.Get("Content-Type") != tencentContentType {
		t.Fatalf("Content-Type %q 必须与签名中的一致", gotHeader.Get("Content-Type"))
	}
	if gotHeader.Get("X-TC-Action") != tencentAction || gotHeader.Get("X-TC-Version") != tencentAPIVersion {
		t.Fatalf("TC 公共头不对: %v", gotHeader)
	}
	if gotHeader.Get("X-TC-Timestamp") != "1700000000" {
		t.Fatalf("时间戳不对: %q", gotHeader.Get("X-TC-Timestamp"))
	}
	if gotHeader.Get("X-TC-Region") != "ap-guangzhou" {
		t.Fatalf("缺省地域应为广州: %q", gotHeader.Get("X-TC-Region"))
	}
	auth := gotHeader.Get("Authorization")
	if !strings.HasPrefix(auth, "TC3-HMAC-SHA256 Credential="+tencentVectorSecretID+"/2023-11-14/tmt/tc3_request") {
		t.Fatalf("Authorization 前缀不对: %q", auth)
	}
	if gotHost == "" {
		t.Fatal("Host 头为空")
	}
}

// 腾讯云业务错误走 HTTP 200 + Response.Error，必须优先识别。
func TestTencentBusinessErrors(t *testing.T) {
	cases := map[string]string{
		"FailedOperation.NoFreeAmount":      "translate.err.tencent.noFreeAmount",
		"FailedOperation.UserNotRegistered": "translate.err.tencent.unregistered",
		"AuthFailure.SignatureFailure":      "translate.err.tencent.auth",
		"FailedOperation.ServiceIsolate":    "translate.err.tencent.isolated",
		"UnsupportedOperation.TextTooLong":  "translate.err.tencent.tooLong",
		"SomeBrandNew.Code":                 "translate.err.tencent.unknown",
	}
	for code, wantKey := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"` + code + `","Message":"boom"},"RequestId":"r2"}}`))
		}))
		e := NewTencent(TencentOptions{SecretID: "id", SecretKey: "key", Endpoint: srv.URL})
		_, err := e.Translate(context.Background(), Request{Text: "hi", Source: LangAuto, Target: LangZH})
		srv.Close()

		var ee *EngineError
		if !errors.As(err, &ee) {
			t.Fatalf("%s: 错误类型不对: %v", code, err)
		}
		if ee.Key != wantKey || ee.Code != code {
			t.Fatalf("%s: 映射为 %q / %q，期望 %q", code, ee.Key, ee.Code, wantKey)
		}
	}
}

// 地域由配置决定；非法地域在装配层已经被 core 归一化，这里只验证透传。
func TestTencentRegionAndEndpoint(t *testing.T) {
	e := NewTencent(TencentOptions{SecretID: "id", SecretKey: "key", Region: "ap-shanghai"}).(*tencentEngine)
	if e.region != "ap-shanghai" {
		t.Fatalf("地域未透传: %q", e.region)
	}
	if e.host != "tmt.tencentcloudapi.com" || e.uri != "/" {
		t.Fatalf("默认 host/uri 不对: %q %q", e.host, e.uri)
	}

	// Endpoint 带路径时，路径要参与签名（企业网关）。
	e2 := NewTencent(TencentOptions{SecretID: "id", SecretKey: "key", Endpoint: "https://gw.example.com/tmt"}).(*tencentEngine)
	if e2.host != "gw.example.com" || e2.uri != "/tmt" {
		t.Fatalf("覆盖域名未生效: host=%q uri=%q", e2.host, e2.uri)
	}
}

// 空 SecretKey 时不能发出注定失败的请求（装配层会先拦，但引擎自身也要有兜底语义）。
func TestTencentLabels(t *testing.T) {
	e := NewTencent(TencentOptions{})
	if e.Label() != "腾讯云翻译" {
		t.Fatalf("无 i18n 时应回中文: %q", e.Label())
	}
	if e.ID() != EngineTencent {
		t.Fatalf("ID 不对: %q", e.ID())
	}
}
