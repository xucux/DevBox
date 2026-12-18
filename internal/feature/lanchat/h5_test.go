package lanchat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/xucux/devbox/assets"
)

func TestH5PairingChatAndFile(t *testing.T) {
	skipInCI(t, "H5 配对/下载走真实 HTTP 服务与轮询")
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.TCPPort = freeTCPPort(t)
	cfg.UDPPort = freeUDPPort(t)
	feature, _, _ := newFileTestFeature(t, "h5-machine", cfg)

	server := newH5Server(feature, H5Config{IP: "127.0.0.1", Port: 0})
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	feature.setH5(server)
	defer feature.stopH5()

	info := server.Info()
	if !info.Running || info.URL == "" || info.Code == "" {
		t.Fatalf("server info = %+v", info)
	}

	// Vue/Axios 必须随程序内嵌，手机不依赖外网。
	staticResp, err := http.Get(info.URL + "vendor/vue.global.prod.js")
	if err != nil {
		t.Fatal(err)
	}
	_ = staticResp.Body.Close()
	if staticResp.StatusCode != http.StatusOK {
		t.Fatalf("vue asset status = %d", staticResp.StatusCode)
	}

	// 错误配对码。
	body := fmt.Sprintf(`{"code":"000000","name":"bad"}`)
	resp, err := http.Post(info.URL+"api/pair", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad code status = %d", resp.StatusCode)
	}

	// 正确配对码。
	body = fmt.Sprintf(`{"code":"%s","name":"测试手机"}`, info.Code)
	resp, err = http.Post(info.URL+"api/pair", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("pair status = %d: %s", resp.StatusCode, data)
	}
	var paired struct {
		Session string `json:"session"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&paired); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if paired.Session == "" {
		t.Fatal("empty session")
	}

	get := func(path string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, info.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+paired.Session)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}

	// 会话列表包含「文件传输助手」。
	resp = get("api/conversations")
	var conversations []h5Conversation
	if err := json.NewDecoder(resp.Body).Decode(&conversations); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(conversations) == 0 || conversations[0].ID != feature.assistantConvID() {
		t.Fatalf("conversations = %+v", conversations)
	}

	// WebSocket 订阅。
	wsURL := "ws://" + strings.TrimPrefix(info.URL, "http://") + "ws?session=" + paired.Session
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatal(err)
	}

	// 发文本。
	payload := fmt.Sprintf(`{"conv":"%s","text":"来自手机"}`, feature.assistantConvID())
	req, _ := http.NewRequest(http.MethodPost, info.URL+"api/send", strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+paired.Session)
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send status = %d", resp.StatusCode)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatalf("no ws change: %v", err)
	}

	messages := fetchH5Messages(t, get, feature.assistantConvID())
	if len(messages) != 1 || messages[0].Text != "来自手机" || !messages[0].Own {
		t.Fatalf("messages = %+v", messages)
	}

	// 上传文件。
	var upload bytes.Buffer
	writer := multipart.NewWriter(&upload)
	part, err := writer.CreateFormFile("file", "hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("devbox h5 upload"))
	_ = writer.WriteField("image", "0")
	_ = writer.Close()
	req, _ = http.NewRequest(http.MethodPost, info.URL+"api/upload?conv="+feature.assistantConvID(), &upload)
	req.Header.Set("Authorization", "Bearer "+paired.Session)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("upload status = %d: %s", resp.StatusCode, data)
	}

	messages = fetchH5Messages(t, get, feature.assistantConvID())
	if len(messages) != 2 || messages[1].File == nil || !messages[1].File.Local {
		t.Fatalf("upload messages = %+v", messages)
	}

	// 下载文件。
	download := get("api/file?msg=" + messages[1].ID + "&session=" + paired.Session)
	if download.StatusCode != http.StatusOK {
		_ = download.Body.Close()
		t.Fatalf("download status = %d", download.StatusCode)
	}
	data, _ := io.ReadAll(download.Body)
	_ = download.Body.Close()
	if string(data) != "devbox h5 upload" {
		t.Fatalf("download = %q", data)
	}

	// 会话过期后拒绝访问。
	server.mu.Lock()
	for _, session := range server.sessions {
		session.Expires = time.Now().Add(-time.Minute)
	}
	server.mu.Unlock()
	resp = get("api/conversations")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired session status = %d", resp.StatusCode)
	}

	// 停止后端口释放。
	address := net.JoinHostPort(server.ip, fmt.Sprint(server.port))
	feature.stopH5()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("port was not released: %v", err)
	}
	_ = listener.Close()
}

// TestH5SessionPersistsAcrossRestart 覆盖「配对凭证固定 30 天 + 落盘」：
// 同一数据目录重启服务后手机不必重新配对；过期凭证在读回时被丢掉。
func TestH5SessionPersistsAcrossRestart(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.TCPPort = freeTCPPort(t)
	cfg.UDPPort = freeUDPPort(t)
	feature, _, _ := newFileTestFeature(t, "h5-persist-machine", cfg)

	start := func() *h5Server {
		t.Helper()
		server := newH5Server(feature, H5Config{IP: "127.0.0.1", Port: 0})
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
		return server
	}

	server := start()
	info := server.Info()
	body := fmt.Sprintf(`{"code":"%s","name":"持久手机"}`, info.Code)
	resp, err := http.Post(info.URL+"api/pair", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		t.Fatalf("pair status = %d: %s", resp.StatusCode, data)
	}
	var paired struct {
		Session string `json:"session"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&paired); err != nil {
		_ = resp.Body.Close()
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	server.mu.Lock()
	session := server.sessions[paired.Session]
	server.mu.Unlock()
	if session == nil {
		t.Fatal("配对后没有会话")
	}
	if got := session.Expires.Sub(session.Since); got != 30*24*time.Hour {
		t.Fatalf("凭证有效期 = %v，应为 30 天", got)
	}
	sessionsPath := filepath.Join(Dir(feature.deps.Paths.Root), h5SessionsFileName)
	if _, err := os.Stat(sessionsPath); err != nil {
		t.Fatalf("凭证没有落盘: %v", err)
	}
	server.Stop()

	// 「重启」：同一数据目录重新起服务，未过期的凭证仍然能通过鉴权。
	rebooted := start()
	check := func(server *h5Server) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, server.Info().URL+"api/conversations", nil)
		req.Header.Set("Authorization", "Bearer "+paired.Session)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	if status := check(rebooted); status != http.StatusOK {
		t.Fatalf("重启后凭证不可用，status = %d", status)
	}

	// 把凭证改到过去：重启后应当被丢掉，接口回到 401。
	rebooted.mu.Lock()
	if live := rebooted.sessions[paired.Session]; live != nil {
		live.Expires = time.Now().Add(-time.Minute)
	}
	rebooted.persistSessionsLocked()
	rebooted.mu.Unlock()
	rebooted.Stop()

	expired := start()
	defer expired.Stop()
	if status := check(expired); status != http.StatusUnauthorized {
		t.Fatalf("过期凭证重启后仍可用，status = %d", status)
	}
}

func fetchH5Messages(t *testing.T, get func(string) *http.Response, convID string) []h5Message {
	t.Helper()
	resp := get("api/messages?conv=" + convID)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("messages status = %d", resp.StatusCode)
	}
	var messages []h5Message
	if err := json.NewDecoder(resp.Body).Decode(&messages); err != nil {
		t.Fatal(err)
	}
	return messages
}

func TestH5EmojiAndStickerAssets(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.TCPPort = freeTCPPort(t)
	cfg.UDPPort = freeUDPPort(t)
	feature, _, _ := newFileTestFeature(t, "h5-emoji-machine", cfg)

	server := newH5Server(feature, H5Config{IP: "127.0.0.1", Port: 0})
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	feature.setH5(server)
	defer feature.stopH5()
	info := server.Info()

	get := func(path string) *http.Response {
		t.Helper()
		resp, err := http.Get(info.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 两个清单都要能取到，且条目数与内嵌资源一致。
	emojiResp := get("emoji/manifest.json")
	var emojiDoc emojiManifest
	if err := json.NewDecoder(emojiResp.Body).Decode(&emojiDoc); err != nil {
		t.Fatal(err)
	}
	_ = emojiResp.Body.Close()
	if emojiResp.StatusCode != http.StatusOK || len(emojiDoc.Emojis) != 109 {
		t.Fatalf("emoji manifest status=%d count=%d", emojiResp.StatusCode, len(emojiDoc.Emojis))
	}

	stickerResp := get("sticker/manifest.json")
	var stickerDoc stickerManifest
	if err := json.NewDecoder(stickerResp.Body).Decode(&stickerDoc); err != nil {
		t.Fatal(err)
	}
	_ = stickerResp.Body.Close()
	if stickerResp.StatusCode != http.StatusOK || len(stickerDoc.Stickers) != 216 {
		t.Fatalf("sticker manifest status=%d count=%d", stickerResp.StatusCode, len(stickerDoc.Stickers))
	}

	// 颜文字库与桌面端共用一份：H5 也从这个路径取，分区不能为空。
	charResp := get("emoji/kaomoji.json")
	var charDoc charEmoteManifest
	if err := json.NewDecoder(charResp.Body).Decode(&charDoc); err != nil {
		t.Fatal(err)
	}
	_ = charResp.Body.Close()
	if charResp.StatusCode != http.StatusOK || len(charDoc.Groups) < 6 {
		t.Fatalf("kaomoji status=%d groups=%d", charResp.StatusCode, len(charDoc.Groups))
	}

	// 图片本体：emoji 是 PNG，表情包是 JPEG。
	emojiImg := get("emoji/" + emojiDoc.Emojis[0].File)
	_ = emojiImg.Body.Close()
	if emojiImg.StatusCode != http.StatusOK {
		t.Fatalf("emoji image status = %d", emojiImg.StatusCode)
	}
	stickerImg := get("sticker/" + stickerDoc.Stickers[0].File)
	_ = stickerImg.Body.Close()
	if stickerImg.StatusCode != http.StatusOK {
		t.Fatalf("sticker image status = %d", stickerImg.StatusCode)
	}
	if ct := stickerImg.Header.Get("Content-Type"); !strings.Contains(ct, "image/jpeg") {
		t.Fatalf("sticker content-type = %q", ct)
	}

	// 不存在的资源 404，且兜底路由没把 API 吞掉。
	missing := get("emoji/face/nope.png")
	_ = missing.Body.Close()
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("missing asset status = %d", missing.StatusCode)
	}
	health := get("api/health")
	_ = health.Body.Close()
	if health.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", health.StatusCode)
	}
}

// H5 三维骰子资源接线：模板用 <dice-3d> 组件（不再用平面文字/emoji 兜底），
// 脚本先于 app.js 加载并注册组件，dice.js 随静态资源一起内嵌。
func TestH5DiceAssets(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		data, err := fs.ReadFile(assets.H5, "h5/"+name)
		if err != nil {
			t.Fatalf("读取 H5 资源 %s 失败: %v", name, err)
		}
		return string(data)
	}
	index := read("index.html")
	if !strings.Contains(index, `<dice-3d`) || !strings.Contains(index, `:start="diceStartAt(msg)"`) {
		t.Fatal("index.html 的骰子消息应渲染 <dice-3d> 组件并传入动画起点")
	}
	if strings.Contains(index, `🎲 骰子`) {
		t.Fatal("index.html 不应再保留平面骰子文字")
	}
	if strings.Index(index, `/dice.js`) < 0 || strings.Index(index, `/dice.js`) > strings.Index(index, `/app.js`) {
		t.Fatal("dice.js 必须在 app.js 之前加载")
	}
	script := read("dice.js")
	for _, want := range []string{"function rollPose", "function createDiceController", "function renderDice"} {
		if !strings.Contains(script, want) {
			t.Fatalf("dice.js 缺少 %q", want)
		}
	}
	app := read("app.js")
	for _, want := range []string{"app.component('dice-3d'", "noteDiceStarts", "diceStartAt"} {
		if !strings.Contains(app, want) {
			t.Fatalf("app.js 缺少 %q", want)
		}
	}
}
