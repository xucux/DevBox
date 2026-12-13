package lanchat

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/skip2/go-qrcode"
	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/assets"
)

const (
	h5PairTTL = 5 * time.Minute
	// h5SessionTTL 是配对凭证的有效期：固定 30 天，不随使用滑动。
	// 手机上不必天天重扫码；到期时间在颁发时就定死，用户能预期，也不必为每次请求写盘。
	h5SessionTTL  = 30 * 24 * time.Hour
	h5MaxSessions = 6
	h5MaxUpload   = maxIncomingFileSize

	// 凭证落盘文件（与 lanchat/config.json 同目录）：DevBox 重启后手机仍是已配对状态。
	// 只存凭证，不参与 WebDAV 备份——它比聊天记录更私密。
	h5SessionsFileName = "h5_sessions.json"
	h5SessionsVersion  = 1
)

// h5Session 是一部已配对的手机。
type h5Session struct {
	Token    string    `json:"token"`
	Name     string    `json:"name"`
	MobileID string    `json:"mobileId"`
	Since    time.Time `json:"since"`
	Expires  time.Time `json:"expires"`
	LastSeen time.Time `json:"lastSeen"`
}

// h5SessionDoc 是 h5_sessions.json 的根结构；带版本号便于以后改结构。
type h5SessionDoc struct {
	Version  int          `json:"version"`
	Sessions []*h5Session `json:"sessions"`
}

// H5SessionInfo 是给设置页展示的会话摘要。
type H5SessionInfo struct {
	Token       string
	Name        string
	Since       time.Time
	LastSeen    time.Time
	Connections int
}

// H5Info 是设备互联页面的快照。
type H5Info struct {
	Running  bool
	URL      string
	Code     string
	Expires  time.Time
	Sessions []H5SessionInfo
	Err      string
}

type h5Conn struct {
	ws *websocket.Conn
	mu sync.Mutex
}

func (c *h5Conn) write(payload []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = c.ws.WriteMessage(websocket.TextMessage, payload)
}

type h5Server struct {
	feature *Feature
	ip      string
	port    int
	key     string
	// sessionsPath 是凭证落盘路径；测试或没有数据目录时为空，退化成纯内存会话。
	sessionsPath string

	server   *http.Server
	listener net.Listener
	upgrader websocket.Upgrader

	mu         sync.Mutex
	pairToken  string
	pairCode   string
	pairExpiry time.Time
	url        string
	qrPNG      []byte
	qrBitmap   *gfx.Bitmap
	sessions   map[string]*h5Session
	conns      map[*h5Conn]string
	errText    string

	stopOnce sync.Once
	stopCh   chan struct{}
}

func h5ConfigKey(cfg H5Config) string {
	return fmt.Sprintf("%s|%d", strings.TrimSpace(cfg.IP), cfg.Port)
}

func newH5Server(feature *Feature, cfg H5Config) *h5Server {
	server := &h5Server{
		feature:  feature,
		ip:       strings.TrimSpace(cfg.IP),
		port:     cfg.Port,
		key:      h5ConfigKey(cfg),
		sessions: map[string]*h5Session{},
		conns:    map[*h5Conn]string{},
		stopCh:   make(chan struct{}),
		upgrader: websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }},
	}
	if feature != nil && strings.TrimSpace(feature.deps.Paths.Root) != "" {
		server.sessionsPath = filepath.Join(Dir(feature.deps.Paths.Root), h5SessionsFileName)
	}
	return server
}

func (s *h5Server) Start() error {
	if s.ip == "" {
		s.ip = firstIPv4()
	}
	if s.ip == "" {
		s.ip = "127.0.0.1"
	}
	if s.port < 0 || s.port > 65535 {
		s.port = DefaultH5Port
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(s.ip, strconv.Itoa(s.port)))
	if err != nil {
		return fmt.Errorf("手机互联端口 %s 不可用: %w", net.JoinHostPort(s.ip, strconv.Itoa(s.port)), err)
	}
	actual := listener.Addr().(*net.TCPAddr).Port
	s.port = actual
	s.listener = listener
	s.url = fmt.Sprintf("http://%s/", net.JoinHostPort(s.ip, strconv.Itoa(actual)))
	// 先恢复上一轮落盘的凭证，再换新配对码：已配对的手机不受重启影响。
	s.loadSessions()
	s.rotatePair()
	go s.pruneLoop()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/pair", s.handlePair)
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/conversations", s.auth(s.handleConversations))
	mux.HandleFunc("/api/messages", s.auth(s.handleMessages))
	mux.HandleFunc("/api/send", s.auth(s.handleSend))
	mux.HandleFunc("/api/upload", s.auth(s.handleUpload))
	mux.HandleFunc("/api/file", s.auth(s.handleFile))
	mux.HandleFunc("/ws", s.handleWS)

	sub, err := fs.Sub(assets.H5, "h5")
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("H5 资源不可用: %w", err)
	}
	// 表情与表情包资源：必须在兜底的 "/" 之前注册，且不需要鉴权（手机端 <img> 直接取）。
	if emojiFS, subErr := fs.Sub(assets.Emoji, "emoji"); subErr == nil {
		mux.Handle("/emoji/", http.StripPrefix("/emoji/", http.FileServer(http.FS(emojiFS))))
	}
	if stickerFS, subErr := fs.Sub(assets.Sticker, "sticker"); subErr == nil {
		mux.Handle("/sticker/", http.StripPrefix("/sticker/", http.FileServer(http.FS(stickerFS))))
	}
	mux.Handle("/", http.FileServer(http.FS(sub)))

	s.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if serveErr := s.server.Serve(listener); serveErr != nil && serveErr != http.ErrServerClosed {
			s.mu.Lock()
			s.errText = serveErr.Error()
			s.mu.Unlock()
		}
	}()
	return nil
}

func (s *h5Server) Stop() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.mu.Lock()
		conns := make([]*h5Conn, 0, len(s.conns))
		for conn := range s.conns {
			conns = append(conns, conn)
		}
		s.conns = map[*h5Conn]string{}
		// 内存会话随服务一起清掉，但**不删**落盘凭证：关掉手机互联再打开，
		// 已配对的手机仍是已配对状态（30 天内都算数）。
		s.sessions = map[string]*h5Session{}
		s.mu.Unlock()
		for _, conn := range conns {
			_ = conn.ws.Close()
		}
		if s.server != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.server.Shutdown(ctx)
			cancel()
		}
		if s.listener != nil {
			_ = s.listener.Close()
		}
	})
}

func (s *h5Server) Info() H5Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	info := H5Info{
		Running: s.server != nil,
		URL:     s.url,
		Code:    s.pairCode,
		Expires: s.pairExpiry,
		Err:     s.errText,
	}
	connCount := map[string]int{}
	for _, token := range s.conns {
		connCount[token]++
	}
	now := time.Now()
	for token, session := range s.sessions {
		if now.After(session.Expires) {
			continue
		}
		info.Sessions = append(info.Sessions, H5SessionInfo{
			Token:       token,
			Name:        session.Name,
			Since:       session.Since,
			LastSeen:    session.LastSeen,
			Connections: connCount[token],
		})
	}
	return info
}

func (s *h5Server) QRBitmap() *gfx.Bitmap {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.qrBitmap
}

// loadSessions 读回落盘的配对凭证，丢掉已过期的条目。
//
// 文件缺失、损坏、版本不认识都当作「没有凭证」：这只会让手机重新配对一次，
// 绝不能因此让手机互联服务起不来。
func (s *h5Server) loadSessions() {
	if s.sessionsPath == "" {
		return
	}
	data, err := os.ReadFile(s.sessionsPath)
	if err != nil {
		return
	}
	var doc h5SessionDoc
	if err := json.Unmarshal(data, &doc); err != nil || doc.Version != h5SessionsVersion {
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, session := range doc.Sessions {
		if session == nil || session.Token == "" || now.After(session.Expires) {
			continue
		}
		s.sessions[session.Token] = session
	}
}

// persistSessionsLocked 把全部凭证整份重写到磁盘；调用方必须持有 s.mu。
//
// 只有「凭证集合变了」（新配对、断开、过期清理）时才调用：LastSeen 顺带落盘，
// 但不为每次请求写盘。先写临时文件再 rename，避免写一半断电留下半个 JSON。
func (s *h5Server) persistSessionsLocked() {
	if s.sessionsPath == "" {
		return
	}
	doc := h5SessionDoc{Version: h5SessionsVersion, Sessions: make([]*h5Session, 0, len(s.sessions))}
	for _, session := range s.sessions {
		doc.Sessions = append(doc.Sessions, session)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.sessionsPath), 0o755); err != nil {
		return
	}
	target := s.sessionsPath + ".tmp"
	if err := os.WriteFile(target, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(target, s.sessionsPath)
}

func (s *h5Server) rotatePair() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rotatePairLocked()
}

func (s *h5Server) rotatePairLocked() {
	token, err := randomHex()
	if err != nil {
		return
	}
	if len(token) > 24 {
		token = token[:24]
	}
	s.pairToken = token
	s.pairCode = randomCode()
	s.pairExpiry = time.Now().Add(h5PairTTL)
	if s.url != "" {
		url := s.url + "#t=" + token
		if png, qrErr := qrcode.Encode(url, qrcode.Medium, 240); qrErr == nil {
			s.qrPNG = png
			s.qrBitmap = decodeThumbBitmap(png, 240)
		}
	}
}

func (s *h5Server) RefreshPair() {
	s.rotatePair()
	if s.feature != nil {
		s.feature.invalidate()
	}
}

func (s *h5Server) DropSession(token string) {
	s.mu.Lock()
	delete(s.sessions, token)
	s.persistSessionsLocked()
	var closeConns []*h5Conn
	for conn, connToken := range s.conns {
		if connToken == token {
			closeConns = append(closeConns, conn)
		}
	}
	s.mu.Unlock()
	for _, conn := range closeConns {
		_ = conn.ws.Close()
	}
	s.broadcastChanged()
}

func (s *h5Server) pruneLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			now := time.Now()
			s.mu.Lock()
			removed := false
			for token, session := range s.sessions {
				if now.After(session.Expires) {
					delete(s.sessions, token)
					removed = true
				}
			}
			if removed {
				// 过期条目也要从文件里删掉，否则凭证文件会永久保留死令牌。
				s.persistSessionsLocked()
			}
			s.mu.Unlock()
		}
	}
}

func (s *h5Server) broadcastChanged() {
	s.mu.Lock()
	conns := make([]*h5Conn, 0, len(s.conns))
	for conn := range s.conns {
		conns = append(conns, conn)
	}
	s.mu.Unlock()
	payload := []byte(`{"type":"changed"}`)
	for _, conn := range conns {
		conn.write(payload)
	}
}

func (s *h5Server) session(r *http.Request) *h5Session {
	token := sessionToken(r)
	if token == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session := s.sessions[token]
	if session == nil {
		return nil
	}
	if time.Now().After(session.Expires) {
		delete(s.sessions, token)
		return nil
	}
	session.LastSeen = time.Now()
	return session
}

func (s *h5Server) auth(next func(http.ResponseWriter, *http.Request, *h5Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session := s.session(r)
		if session == nil {
			http.Error(w, "未配对或会话已过期", http.StatusUnauthorized)
			return
		}
		next(w, r, session)
	}
}

func (s *h5Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Token string `json:"token"`
		Code  string `json:"code"`
		Name  string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, "请求格式错误", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if time.Now().After(s.pairExpiry) {
		s.mu.Unlock()
		http.Error(w, "配对码已过期，请刷新电脑上的二维码", http.StatusForbidden)
		return
	}
	validToken := body.Token != "" && subtle.ConstantTimeCompare([]byte(body.Token), []byte(s.pairToken)) == 1
	validCode := body.Code != "" && subtle.ConstantTimeCompare([]byte(body.Code), []byte(s.pairCode)) == 1
	if !validToken && !validCode {
		s.mu.Unlock()
		http.Error(w, "配对码不正确", http.StatusForbidden)
		return
	}
	if len(s.sessions) >= h5MaxSessions {
		s.mu.Unlock()
		http.Error(w, "已连接设备过多，请先在电脑上断开一台", http.StatusTooManyRequests)
		return
	}
	token, err := randomHex()
	if err != nil {
		s.mu.Unlock()
		http.Error(w, "生成会话失败", http.StatusInternalServerError)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "手机"
	}
	if len([]rune(name)) > 24 {
		name = string([]rune(name)[:24])
	}
	now := time.Now()
	session := &h5Session{
		Token:    token,
		Name:     name,
		MobileID: s.feature.ident.NodeID + "#m" + token[:6],
		Since:    now,
		Expires:  now.Add(h5SessionTTL),
		LastSeen: now,
	}
	s.sessions[token] = session
	s.rotatePairLocked()
	// 新凭证立刻落盘：重启后手机不用重新扫码。
	s.persistSessionsLocked()
	s.mu.Unlock()

	s.feature.ensureDeviceConversation()
	s.feature.invalidate()
	s.broadcastChanged()

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"session":   token,
		"pcName":    s.feature.pcNickname(),
		"nodeId":    s.feature.ident.NodeID,
		"expiresAt": session.Expires.UnixMilli(),
	})
}

func (s *h5Server) handleConversations(w http.ResponseWriter, _ *http.Request, _ *h5Session) {
	list, err := s.feature.h5Conversations()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSONResponse(w, http.StatusOK, list)
}

func (s *h5Server) handleMessages(w http.ResponseWriter, r *http.Request, session *h5Session) {
	convID := strings.TrimSpace(r.URL.Query().Get("conv"))
	if convID == "" {
		http.Error(w, "缺少会话", http.StatusBadRequest)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	messages, err := s.feature.h5Messages(session, convID, limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSONResponse(w, http.StatusOK, messages)
}

func (s *h5Server) handleSend(w http.ResponseWriter, r *http.Request, session *h5Session) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Conv string `json:"conv"`
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, "请求格式错误", http.StatusBadRequest)
		return
	}
	if err := s.feature.h5SendText(session, strings.TrimSpace(body.Conv), body.Text); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.broadcastChanged()
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *h5Server) handleUpload(w http.ResponseWriter, r *http.Request, session *h5Session) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	convID := strings.TrimSpace(r.URL.Query().Get("conv"))
	if convID == "" {
		http.Error(w, "缺少会话", http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, h5MaxUpload+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		http.Error(w, "上传失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "缺少文件", http.StatusBadRequest)
		return
	}
	defer file.Close()
	name := sanitizeFileName(header.Filename)
	target := filepath.Join(s.feature.tmpDir(), "h5-"+shortHash(name+time.Now().String())+"-"+name)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	out, err := os.Create(target)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if _, err := io.Copy(out, file); err != nil {
		_ = out.Close()
		_ = os.Remove(target)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := out.Close(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	isImage := r.FormValue("image") == "1" || strings.HasPrefix(header.Header.Get("Content-Type"), "image/")
	prepared, err := prepareOutgoingFile(target, s.feature.tmpDir(), isImage)
	if err != nil {
		_ = os.Remove(target)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.feature.h5SendFile(session, convID, prepared, isImage); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.broadcastChanged()
	writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *h5Server) handleFile(w http.ResponseWriter, r *http.Request, _ *h5Session) {
	msgID := strings.TrimSpace(r.URL.Query().Get("msg"))
	if msgID == "" {
		http.Error(w, "缺少消息", http.StatusBadRequest)
		return
	}
	path, name, err := s.feature.h5FilePath(msgID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(name)))
	http.ServeFile(w, r, path)
}

func (s *h5Server) handleWS(w http.ResponseWriter, r *http.Request) {
	session := s.session(r)
	if session == nil {
		http.Error(w, "未配对或会话已过期", http.StatusUnauthorized)
		return
	}
	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn := &h5Conn{ws: ws}
	s.mu.Lock()
	s.conns[conn] = session.Token
	s.mu.Unlock()
	conn.write([]byte(`{"type":"ready"}`))
	s.broadcastChanged()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = ws.Close()
	}()
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			return
		}
	}
}

func sessionToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if strings.HasPrefix(header, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	}
	return strings.TrimSpace(r.URL.Query().Get("session"))
}

func writeJSONResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func randomCode() string {
	value, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "000000"
	}
	return fmt.Sprintf("%06d", value.Int64())
}

func firstIPv4() string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if ip := ipnet.IP.To4(); ip != nil {
				return ip.String()
			}
		}
	}
	return ""
}

func localIPv4s() []string {
	var out []string
	seen := map[string]bool{}
	interfaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP.To4()
			if ip == nil || seen[ip.String()] {
				continue
			}
			seen[ip.String()] = true
			out = append(out, ip.String())
		}
	}
	return out
}
