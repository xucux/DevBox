package tools

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
)

// jwtState 是 JWT 工具的状态。
type jwtState struct {
	tab int // 0 解析，1 生成

	token   string
	header  string
	payload string
	claims  string
	err     string

	genPayload string
	secret     string
	generated  string
}

// jwtInfo 是解析后的 JWT。
type jwtInfo struct {
	headerJSON  string
	payloadJSON string
	algorithm   string
	exp, iat    int64
	nbf         int64
	expSet      bool
	iatSet      bool
	nbfSet      bool
}

// jwtView 是 JWT 解析与 HS256 生成。
func (f *Feature) jwtView(c ui.C) {
	i18n := f.deps.I18n
	tabs := []int{0, 1}
	ui.Tabs(c, &f.jwt.tab, tabs, func(v int) string {
		if v == 1 {
			return i18n.T("tools.jwt.generateTab")
		}
		return i18n.T("tools.jwt.parseTab")
	}).Line()

	f.errorBar(c, &f.jwt.err)

	if f.jwt.tab == 1 {
		f.jwtGenerateView(c)
		return
	}

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.jwt.parse")).Clicked() {
			f.runJWTParse()
		}
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(f.jwt.payload, &f.jwt.err)
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.clear")).Ghost().Small().Clicked() {
			f.jwt.token, f.jwt.header, f.jwt.payload, f.jwt.claims, f.jwt.err = "", "", "", "", ""
		}
	})

	ui.TextArea(c, &f.jwt.token, "", i18n.T("tools.jwt.tokenPlaceholder")).
		FillWidth().Height(70).Mono()
	ui.Text(c, f.jwt.claims).FontSize(11).Muted()

	ui.Text(c, i18n.T("tools.jwt.header")).FontSize(11).Muted()
	ui.TextArea(c, &f.jwt.header, "", "").FillWidth().Height(90).Mono().ReadOnly(true)
	ui.Text(c, i18n.T("tools.jwt.payload")).FontSize(11).Muted()
	ui.TextArea(c, &f.jwt.payload, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// jwtGenerateView 是 HS256 生成：payload + 密钥 → token。
func (f *Feature) jwtGenerateView(c ui.C) {
	i18n := f.deps.I18n

	if f.jwt.genPayload == "" {
		// 默认给一个能直接生成的最小载荷。
		f.jwt.genPayload = "{\n  \"sub\": \"devbox\"\n}"
	}

	ui.Text(c, i18n.T("tools.jwt.payloadInput")).FontSize(11).Muted()
	ui.TextArea(c, &f.jwt.genPayload, "", "").FillWidth().Grow(1).Mono()

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.TextField(c, &f.jwt.secret, "", i18n.T("tools.jwt.secret")).FillWidth().Grow(1)
		if ui.Button(c, i18n.T("tools.jwt.generate")).Clicked() {
			f.runJWTGenerate()
		}
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(f.jwt.generated, &f.jwt.err)
		}
	})

	ui.TextArea(c, &f.jwt.generated, "", "").FillWidth().Height(90).Mono().ReadOnly(true)
}

// runJWTParse 解析当前 token。
func (f *Feature) runJWTParse() {
	info, err := parseJWT(f.jwt.token)
	if err != nil {
		f.jwt.header, f.jwt.payload, f.jwt.claims = "", "", ""
		f.jwt.err = err.Error()
		f.invalidate()
		return
	}
	f.jwt.header = info.headerJSON
	f.jwt.payload = info.payloadJSON
	f.jwt.claims = f.jwtClaimSummary(info)
	f.jwt.err = ""
	f.invalidate()
}

// jwtClaimSummary 把 alg/exp/iat/nbf 排成人话。
func (f *Feature) jwtClaimSummary(info *jwtInfo) string {
	i18n := f.deps.I18n
	now := time.Now()
	lines := []string{"alg: " + info.algorithm}
	if info.algorithm == "none" {
		lines = append(lines, "⚠ "+i18n.T("tools.jwt.algNone"))
	}
	lines = append(lines, "exp: "+timeClaim(info.exp, info.expSet))
	if info.expSet {
		switch {
		case now.After(time.Unix(info.exp, 0)):
			lines = append(lines, i18n.T("tools.jwt.expired"))
		case info.nbfSet && now.Before(time.Unix(info.nbf, 0)):
			lines = append(lines, i18n.T("tools.jwt.notYet"))
		default:
			lines = append(lines, i18n.T("tools.jwt.valid"))
		}
	}
	lines = append(lines, "iat: "+timeClaim(info.iat, info.iatSet))
	lines = append(lines, "nbf: "+timeClaim(info.nbf, info.nbfSet))
	return strings.Join(lines, "\n")
}

// timeClaim 格式化一个时间声明；未设置时给出占位。
func timeClaim(ts int64, set bool) string {
	if !set {
		return "—"
	}
	return time.Unix(ts, 0).Format("2006-01-02 15:04:05")
}

// runJWTGenerate 生成 HS256 token。
func (f *Feature) runJWTGenerate() {
	token, err := generateJWT(f.jwt.genPayload, f.jwt.secret)
	if err != nil {
		f.jwt.generated = ""
		f.jwt.err = err.Error()
		f.invalidate()
		return
	}
	f.jwt.generated = token
	f.jwt.err = ""
	f.invalidate()
}

// parseJWT 解析 header.payload.signature 三段。
func parseJWT(token string) (*jwtInfo, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("请先粘贴 JWT")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("JWT 应为 header.payload.signature 三段")
	}
	headerRaw, err := decodeJWTPart(parts[0])
	if err != nil {
		return nil, fmt.Errorf("header 解码失败: %w", err)
	}
	payloadRaw, err := decodeJWTPart(parts[1])
	if err != nil {
		return nil, fmt.Errorf("payload 解码失败: %w", err)
	}
	headerJSON, err := formatJSON(string(headerRaw))
	if err != nil {
		return nil, fmt.Errorf("header 不是合法 JSON: %w", err)
	}
	payloadJSON, err := formatJSON(string(payloadRaw))
	if err != nil {
		return nil, fmt.Errorf("payload 不是合法 JSON: %w", err)
	}

	info := &jwtInfo{headerJSON: headerJSON, payloadJSON: payloadJSON}
	var hdr map[string]any
	if err := json.Unmarshal(headerRaw, &hdr); err == nil {
		if alg, ok := hdr["alg"].(string); ok {
			info.algorithm = alg
		}
	}
	var claims map[string]any
	if err := json.Unmarshal(payloadRaw, &claims); err != nil {
		return nil, fmt.Errorf("payload 不是 JSON 对象: %w", err)
	}
	info.exp, info.expSet = numberClaim(claims, "exp")
	info.iat, info.iatSet = numberClaim(claims, "iat")
	info.nbf, info.nbfSet = numberClaim(claims, "nbf")
	return info, nil
}

// decodeJWTPart 兼容有无填充的 base64url。
func decodeJWTPart(s string) ([]byte, error) {
	if out, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return out, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

// numberClaim 读取一个数字声明（JSON 数字在 Go 里是 float64）。
func numberClaim(m map[string]any, key string) (int64, bool) {
	v, ok := m[key]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	}
	return 0, false
}

// generateJWT 用 HS256 生成 token；payload 必须是合法 JSON。
func generateJWT(payload, secret string) (string, error) {
	compact, err := minifyJSON(strings.TrimSpace(payload))
	if err != nil {
		return "", fmt.Errorf("payload 不是合法 JSON: %w", err)
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	body := base64.RawURLEncoding.EncodeToString([]byte(compact))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(header + "." + body))
	signature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return header + "." + body + "." + signature, nil
}
