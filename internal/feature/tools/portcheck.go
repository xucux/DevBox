package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core/store"
)

// 端口探测状态。
const (
	portStatusOpen    = "open"
	portStatusClosed  = "closed"
	portStatusTimeout = "timeout"
	portStatusError   = "error"
	portStatusPending = "pending"
)

// 端口探测的边界。
const (
	portCheckMaxPorts     = 1024 // 一次最多扫 1024 个：再多就该用 nmap 了
	portCheckWorkers      = 32   // 并发拨号数
	portCheckMinTimeout   = 300 * time.Millisecond
	portCheckMaxTimeout   = 10 * time.Second
	portBannerReadTimeout = 600 * time.Millisecond
	portBannerMaxBytes    = 256
	portCheckFlushEvery   = 16 // 每 16 条或 120ms 回写一次，避开 Post 的 256 条上限
	portCheckFlushPeriod  = 120 * time.Millisecond
)

// 端口检测页的两个 tab 与历史边界。
const (
	portTabCheck = iota
	portTabHistory
)

const (
	portHistoryMax    = 50
	portHistoryBucket = "tools.portcheck"
)

// portCheckState 是远程端口检测的状态。字段只在窗口线程读写。
type portCheckState struct {
	host     string
	ports    string
	timeoutS int
	banner   bool

	checking bool
	gen      int // 每次开跑自增，丢掉上一轮的迟到结果
	rows     []portProbeResult
	total    int
	done     int
	open     int
	elapsed  int64 // 毫秒
	err      string
	loaded   bool
	tab      int
	table    ui.TableState
	// preset 是「快捷添加」下拉当前选中的应用预设 ID。
	preset string

	// 检测历史：最近若干次完成的检测，点一条可回填参数。
	history   []portHistoryEntry
	histTable ui.TableState
	histErr   string
}

// portHistoryEntry 是一次完成的检测记录；只存回填所需的参数与摘要。
type portHistoryEntry struct {
	AtUnixMS  int64  `json:"atUnixMs"`
	Host      string `json:"host"`
	Ports     string `json:"ports"`
	TimeoutS  int    `json:"timeoutS"`
	Banner    bool   `json:"banner"`
	Open      int    `json:"open"`
	Total     int    `json:"total"`
	ElapsedMS int64  `json:"elapsedMs"`
}

// portProbeResult 是一个端口的探测结果。
type portProbeResult struct {
	Port      int
	Status    string
	LatencyMS int64
	Banner    string
	Detail    string
}

// portPreset 是「快捷添加」里的一个应用预设：应用名 + 常用端口。
type portPreset struct {
	ID    string
	Label string
	Ports []int
}

// portPresets 是快捷添加的候选表；顺序按常见程度排，端口与 commonPortServices 保持一致。
var portPresets = []portPreset{
	{ID: "ssh", Label: "SSH", Ports: []int{22}},
	{ID: "web", Label: "HTTP / HTTPS", Ports: []int{80, 443}},
	{ID: "mysql", Label: "MySQL", Ports: []int{3306}},
	{ID: "redis", Label: "Redis", Ports: []int{6379}},
	{ID: "rabbitmq", Label: "RabbitMQ", Ports: []int{5672, 15672}},
	{ID: "minio", Label: "MinIO", Ports: []int{9000, 9001}},
	{ID: "elasticsearch", Label: "Elasticsearch", Ports: []int{9200, 9300}},
	{ID: "kibana", Label: "Kibana", Ports: []int{5601}},
	{ID: "postgres", Label: "PostgreSQL", Ports: []int{5432}},
	{ID: "mongodb", Label: "MongoDB", Ports: []int{27017}},
	{ID: "memcached", Label: "Memcached", Ports: []int{11211}},
	{ID: "docker", Label: "Docker", Ports: []int{2375, 2376}},
	{ID: "kafka", Label: "Kafka", Ports: []int{9092}},
	{ID: "zookeeper", Label: "ZooKeeper", Ports: []int{2181}},
	{ID: "nacos", Label: "Nacos", Ports: []int{8848}},
	{ID: "consul", Label: "Consul", Ports: []int{8500}},
	{ID: "etcd", Label: "etcd", Ports: []int{2379, 2380}},
	{ID: "prometheus", Label: "Prometheus", Ports: []int{9090}},
	{ID: "grafana", Label: "Grafana", Ports: []int{3000}},
	{ID: "clickhouse", Label: "ClickHouse", Ports: []int{8123}},
	{ID: "influxdb", Label: "InfluxDB", Ports: []int{8086}},
	{ID: "ftp", Label: "FTP", Ports: []int{21}},
	{ID: "smtp", Label: "SMTP / SMTPS", Ports: []int{25, 465, 587}},
	{ID: "rdp", Label: "RDP", Ports: []int{3389}},
	{ID: "nfs", Label: "NFS", Ports: []int{2049}},
	{ID: "vnc", Label: "VNC", Ports: []int{5900}},
}

// portPresetIDs 返回下拉选项值列表。
func portPresetIDs() []string {
	ids := make([]string, 0, len(portPresets))
	for _, preset := range portPresets {
		ids = append(ids, preset.ID)
	}
	return ids
}

// portPresetByID 按 ID 查预设。
func portPresetByID(id string) (portPreset, bool) {
	for _, preset := range portPresets {
		if preset.ID == id {
			return preset, true
		}
	}
	return portPreset{}, false
}

// portPresetLabel 是下拉里显示的文案：应用名 + 端口列表。
func portPresetLabel(id string) string {
	preset, ok := portPresetByID(id)
	if !ok {
		return id
	}
	return preset.Label + " (" + joinPortInts(preset.Ports) + ")"
}

// joinPortInts 把端口列表拼成逗号分隔文本。
func joinPortInts(ports []int) string {
	parts := make([]string, 0, len(ports))
	for _, port := range ports {
		parts = append(parts, strconv.Itoa(port))
	}
	return strings.Join(parts, ",")
}

// mergePortSpec 把预设端口并入用户输入的端口串：保留原有写法（含区间），
// 已在现有端口集合里的跳过，返回合并后的文本与实际新增的端口。
func mergePortSpec(existing string, add []int) (string, []int) {
	existing = strings.TrimSpace(existing)
	present := map[int]bool{}
	if existing != "" {
		if parsed, err := parsePortSpec(existing); err == nil {
			for _, port := range parsed {
				present[port] = true
			}
		}
	}
	seen := map[int]bool{}
	missing := make([]int, 0, len(add))
	for _, port := range add {
		if port < 1 || port > 65535 || seen[port] || present[port] {
			continue
		}
		seen[port] = true
		missing = append(missing, port)
	}
	sort.Ints(missing)
	if existing == "" {
		if len(missing) == 0 {
			return "", nil
		}
		return joinPortInts(missing), missing
	}
	if len(missing) == 0 {
		return existing, nil
	}
	return existing + "," + joinPortInts(missing), missing
}

// addPresetPorts 把当前选中的应用预设端口并入输入框并给出提示。
func (f *Feature) addPresetPorts() {
	preset, ok := portPresetByID(f.pc.preset)
	if !ok {
		return
	}
	merged, added := mergePortSpec(f.pc.ports, preset.Ports)
	f.pc.err = ""
	if len(added) == 0 {
		f.toaster.Show(f.deps.I18n.T("tools.port.quickAdd.exists"), "", ui.ToastInfo)
		f.invalidate()
		return
	}
	f.pc.ports = merged
	f.toaster.Show(f.deps.I18n.Tf("tools.port.quickAdd.added",
		"app", preset.Label,
		"ports", joinPortInts(added),
	), "", ui.ToastSuccess)
	f.invalidate()
}

// portService 返回常见服务的名字（猜的，只按端口号约定）。
func portService(port int) string {
	if name, ok := commonPortServices[port]; ok {
		return name
	}
	return ""
}

// commonPortServices 只收最常被探测的那些，避免维护一份 /etc/services。
var commonPortServices = map[int]string{
	21:    "FTP",
	22:    "SSH",
	23:    "Telnet",
	25:    "SMTP",
	53:    "DNS",
	67:    "DHCP",
	69:    "TFTP",
	80:    "HTTP",
	110:   "POP3",
	135:   "MSRPC",
	139:   "NetBIOS",
	143:   "IMAP",
	161:   "SNMP",
	389:   "LDAP",
	443:   "HTTPS",
	445:   "SMB",
	465:   "SMTPS",
	514:   "Syslog",
	587:   "SMTP",
	636:   "LDAPS",
	873:   "Rsync",
	993:   "IMAPS",
	995:   "POP3S",
	1080:  "SOCKS",
	1433:  "SQL Server",
	1521:  "Oracle",
	1723:  "PPTP",
	2049:  "NFS",
	2181:  "ZooKeeper",
	2375:  "Docker",
	2376:  "Docker TLS",
	2379:  "etcd",
	2380:  "etcd peer",
	3000:  "Grafana / Dev",
	3128:  "HTTP proxy",
	3306:  "MySQL",
	3389:  "RDP",
	5432:  "PostgreSQL",
	5601:  "Kibana",
	5672:  "RabbitMQ",
	5900:  "VNC",
	6379:  "Redis",
	7001:  "WebLogic",
	8000:  "HTTP alt",
	8080:  "HTTP alt",
	8081:  "HTTP alt",
	8086:  "InfluxDB",
	8123:  "ClickHouse HTTP",
	8443:  "HTTPS alt",
	8500:  "Consul",
	8848:  "Nacos",
	8888:  "HTTP alt",
	9000:  "MinIO",
	9001:  "MinIO Console",
	9090:  "Prometheus",
	9092:  "Kafka",
	9200:  "Elasticsearch",
	9300:  "Elasticsearch transport",
	11211: "Memcached",
	15672: "RabbitMQ Mgmt",
	27017: "MongoDB",
	50051: "gRPC",
}

// parsePortSpec 解析 `80,443,1-100` 这样的端口列表：逗号/空白/分号分隔，
// 单端口或闭区间，去重升序，最多 1024 个。
func parsePortSpec(spec string) ([]int, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, errors.New("端口不能为空")
	}
	seen := make(map[int]struct{})
	var out []int
	appendRange := func(from, to int) {
		for p := from; p <= to; p++ {
			if _, dup := seen[p]; dup {
				continue
			}
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}

	fields := strings.FieldsFunc(spec, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		loText, hiText, isRange := strings.Cut(field, "-")
		lo, err := strconv.Atoi(strings.TrimSpace(loText))
		if err != nil {
			return nil, fmt.Errorf("无法识别的端口 %q", field)
		}
		hi := lo
		if isRange {
			hi, err = strconv.Atoi(strings.TrimSpace(hiText))
			if err != nil {
				return nil, fmt.Errorf("无法识别的端口区间 %q", field)
			}
		}
		if lo < 1 || lo > 65535 || hi < 1 || hi > 65535 {
			return nil, fmt.Errorf("端口 %q 超出 1-65535", field)
		}
		if lo > hi {
			lo, hi = hi, lo
		}
		if hi-lo+1 > portCheckMaxPorts {
			return nil, fmt.Errorf("区间 %q 超过 %d 个端口，请分批检测", field, portCheckMaxPorts)
		}
		appendRange(lo, hi)
	}

	if len(out) == 0 {
		return nil, errors.New("没有可检测的端口")
	}
	if len(out) > portCheckMaxPorts {
		return nil, fmt.Errorf("一次最多检测 %d 个端口（当前 %d）", portCheckMaxPorts, len(out))
	}
	sort.Ints(out)
	return out, nil
}

// dialPort 对单个端口做一次 TCP 拨号；banner 为真时再等对端先说一句。
func dialPort(host string, port int, timeout time.Duration, banner bool) portProbeResult {
	res := portProbeResult{Port: port}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	start := time.Now()
	conn, err := net.DialTimeout("tcp", addr, timeout)
	res.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		res.Detail = err.Error()
		switch {
		case isTimeoutErr(err):
			res.Status = portStatusTimeout
		case isRefusedErr(err):
			res.Status = portStatusClosed
		default:
			res.Status = portStatusError
		}
		return res
	}
	defer func() { _ = conn.Close() }()
	res.Status = portStatusOpen

	if banner {
		// 不写入任何字节：像 telnet 一样只看对端主动发什么（SSH/FTP/SMTP 会先打招呼）。
		_ = conn.SetReadDeadline(time.Now().Add(portBannerReadTimeout))
		buf := make([]byte, portBannerMaxBytes)
		if n, readErr := conn.Read(buf); n > 0 {
			res.Banner = printableBanner(buf[:n])
		} else if readErr == nil {
			res.Banner = ""
		}
	}
	return res
}

// isTimeoutErr 判断错误是不是超时。
func isTimeoutErr(err error) bool {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	// Windows 的 WSAETIMEDOUT 不总带 Timeout()，按文案兜底。
	return strings.Contains(strings.ToLower(err.Error()), "timed out")
}

// isRefusedErr 判断错误是不是「连接被拒绝」：端口通但没人监听。
func isRefusedErr(err error) bool {
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "refused") || strings.Contains(text, "拒绝") {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return false
	}
	return false
}

// printableBanner 去掉 banner 里的控制字符，压成一行。
func printableBanner(raw []byte) string {
	var b strings.Builder
	for _, r := range string(raw) {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7F:
			// 丢弃其它控制字符
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// runPortCheck 在后台探测端口；结果分批回写，界面立刻能看到进度。
func (f *Feature) runPortCheck() {
	if f.pc.checking {
		return
	}
	host := strings.TrimSpace(f.pc.host)
	if host == "" {
		f.pc.err = "主机不能为空"
		f.invalidate()
		return
	}
	ports, err := parsePortSpec(f.pc.ports)
	if err != nil {
		f.pc.err = err.Error()
		f.invalidate()
		return
	}
	timeout := time.Duration(f.pc.timeoutS) * time.Second
	if timeout < portCheckMinTimeout {
		timeout = portCheckMinTimeout
	}
	if timeout > portCheckMaxTimeout {
		timeout = portCheckMaxTimeout
	}

	f.pc.gen++
	gen := f.pc.gen
	f.pc.checking = true
	f.pc.err = ""
	f.pc.total = len(ports)
	f.pc.done = 0
	f.pc.open = 0
	f.pc.elapsed = 0
	f.pc.rows = make([]portProbeResult, 0, len(ports))
	banner := f.pc.banner
	portsText := strings.TrimSpace(f.pc.ports)
	timeoutS := f.pc.timeoutS
	f.invalidate()

	go func() {
		start := time.Now()
		// 主机解析单独做一次：解析失败时每个端口都会报同一个错，界面很难看。
		if _, lookupErr := net.LookupHost(host); lookupErr != nil {
			f.post(func() {
				if gen != f.pc.gen {
					return
				}
				f.pc.checking = false
				f.pc.err = fmt.Sprintf("无法解析主机 %s：%v", host, lookupErr)
				f.invalidate()
			})
			return
		}

		results := make(chan portProbeResult, len(ports))
		var wg sync.WaitGroup
		sem := make(chan struct{}, portCheckWorkers)
		for _, port := range ports {
			wg.Add(1)
			sem <- struct{}{}
			go func(port int) {
				defer wg.Done()
				defer func() { <-sem }()
				results <- dialPort(host, port, timeout, banner)
			}(port)
		}
		go func() {
			wg.Wait()
			close(results)
		}()

		var collected []portProbeResult
		pending := 0
		lastFlush := time.Now()
		flush := func() {
			if pending == 0 {
				return
			}
			snapshot := append([]portProbeResult(nil), collected...)
			sort.Slice(snapshot, func(i, j int) bool { return snapshot[i].Port < snapshot[j].Port })
			done := len(snapshot)
			elapsed := time.Since(start).Milliseconds()
			f.post(func() {
				if gen != f.pc.gen {
					return
				}
				f.pc.rows = snapshot
				f.pc.done = done
				f.pc.open = countOpen(snapshot)
				f.pc.elapsed = elapsed
				f.invalidate()
			})
			pending = 0
			lastFlush = time.Now()
		}

		for res := range results {
			collected = append(collected, res)
			pending++
			if pending >= portCheckFlushEvery || time.Since(lastFlush) >= portCheckFlushPeriod {
				flush()
			}
		}
		flush()

		elapsed := time.Since(start).Milliseconds()
		finalOpen := countOpen(collected)
		total := len(ports)
		f.post(func() {
			if gen != f.pc.gen {
				return
			}
			f.pc.checking = false
			f.pc.elapsed = elapsed
			f.pc.open = finalOpen
			f.pc.done = total
			f.recordPortHistory(portHistoryEntry{
				AtUnixMS:  time.Now().UnixMilli(),
				Host:      host,
				Ports:     portsText,
				TimeoutS:  timeoutS,
				Banner:    banner,
				Open:      finalOpen,
				Total:     total,
				ElapsedMS: elapsed,
			})
			f.invalidate()
		})
	}()
}

// recordPortHistory 把一次完成的检测记进内存历史并落库（最多 50 条，旧的先走）。
func (f *Feature) recordPortHistory(entry portHistoryEntry) {
	f.pc.history = append([]portHistoryEntry{entry}, f.pc.history...)
	if len(f.pc.history) > portHistoryMax {
		f.pc.history = f.pc.history[:portHistoryMax]
	}
	if f.deps.DB == nil {
		return
	}
	stored, err := appendPortHistory(f.deps.DB, entry)
	if err != nil {
		f.pc.histErr = fmt.Sprintf("历史写入失败：%v", err)
		return
	}
	f.pc.history = stored
	f.pc.histErr = ""
}

// loadPortHistory 从库里读历史（新的在前）；没有 DB 时保留内存里已有的记录。
func (f *Feature) loadPortHistory() {
	if f.deps.DB == nil {
		return
	}
	entries, err := readPortHistory(f.deps.DB)
	if err != nil {
		f.pc.histErr = fmt.Sprintf("历史读取失败：%v", err)
		return
	}
	f.pc.history = entries
}

// clearPortHistory 清空历史（内存 + 库）。
func (f *Feature) clearPortHistory() {
	f.pc.history = nil
	f.pc.histErr = ""
	if f.deps.DB != nil {
		if err := wipePortHistory(f.deps.DB); err != nil {
			f.pc.histErr = fmt.Sprintf("清空历史失败：%v", err)
		}
	}
	f.invalidate()
}

// applyPortHistory 把一条历史回填到检测表单：只填参数并切回检测页，不自动开跑。
func (f *Feature) applyPortHistory(entry portHistoryEntry) {
	if f.pc.checking {
		return
	}
	f.pc.host = entry.Host
	f.pc.ports = entry.Ports
	if entry.TimeoutS > 0 {
		f.pc.timeoutS = entry.TimeoutS
	} else {
		f.pc.timeoutS = 3
	}
	f.pc.banner = entry.Banner
	f.pc.tab = portTabCheck
	f.pc.err = ""
	f.pc.rows = nil
	f.pc.total, f.pc.done, f.pc.open, f.pc.elapsed = 0, 0, 0, 0
	f.toaster.Show(f.deps.I18n.T("tools.port.historyApplied"), "", ui.ToastSuccess)
	f.invalidate()
}

// portHistoryKey 用纳秒时间戳构造有序键（新的键永远比旧的大，遍历即时间序）。
func portHistoryKey(_ portHistoryEntry) string {
	return fmt.Sprintf("%019d", time.Now().UnixNano())
}

// appendPortHistory 写入一条并淘汰最旧的，返回最新的 50 条（新的在前）。
func appendPortHistory(db *store.DB, entry portHistoryEntry) ([]portHistoryEntry, error) {
	raw, err := json.Marshal(entry)
	if err != nil {
		return nil, err
	}
	var entries []portHistoryEntry
	err = db.Update(func(tx *store.Tx) error {
		bucket, err := tx.CreateBucket(portHistoryBucket)
		if err != nil {
			return err
		}
		key := portHistoryKey(entry)
		for bump := int64(1); bucket.Get(key) != nil; bump++ {
			key = fmt.Sprintf("%019d", time.Now().UnixNano()+bump)
		}
		if err := bucket.Put(key, raw); err != nil {
			return err
		}
		var keys []string
		if err := bucket.Each(func(key string, _ []byte) error {
			keys = append(keys, key)
			return nil
		}); err != nil {
			return err
		}
		for len(keys) > portHistoryMax {
			if err := bucket.Delete(keys[0]); err != nil {
				return err
			}
			keys = keys[1:]
		}
		entries = make([]portHistoryEntry, 0, len(keys))
		for i := len(keys) - 1; i >= 0; i-- {
			var item portHistoryEntry
			if json.Unmarshal(bucket.Get(keys[i]), &item) == nil {
				entries = append(entries, item)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// readPortHistory 读出全部历史（新的在前）。
func readPortHistory(db *store.DB) ([]portHistoryEntry, error) {
	var entries []portHistoryEntry
	err := db.View(func(tx *store.Tx) error {
		bucket := tx.Bucket(portHistoryBucket)
		var keys []string
		if err := bucket.Each(func(key string, _ []byte) error {
			keys = append(keys, key)
			return nil
		}); err != nil {
			return err
		}
		for i := len(keys) - 1; i >= 0; i-- {
			var item portHistoryEntry
			if json.Unmarshal(bucket.Get(keys[i]), &item) == nil {
				entries = append(entries, item)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(entries) > portHistoryMax {
		entries = entries[:portHistoryMax]
	}
	return entries, nil
}

// wipePortHistory 清空桶。
func wipePortHistory(db *store.DB) error {
	return db.Update(func(tx *store.Tx) error {
		bucket, err := tx.CreateBucket(portHistoryBucket)
		if err != nil {
			return err
		}
		var keys []string
		if err := bucket.Each(func(key string, _ []byte) error {
			keys = append(keys, key)
			return nil
		}); err != nil {
			return err
		}
		for _, key := range keys {
			if err := bucket.Delete(key); err != nil {
				return err
			}
		}
		return nil
	})
}

// portHistorySource 是检测历史表的 ui.Table 数据源。
type portHistorySource struct {
	rows    []portHistoryEntry
	resultf func(portHistoryEntry) string
}

// Len 返回行数。
func (s *portHistorySource) Len() int { return len(s.rows) }

// Cell 返回单元格文本。
func (s *portHistorySource) Cell(row, col int) string {
	if row < 0 || row >= len(s.rows) {
		return ""
	}
	e := s.rows[row]
	switch col {
	case 0:
		return time.UnixMilli(e.AtUnixMS).Format("2006-01-02 15:04:05")
	case 1:
		return e.Host
	case 2:
		return e.Ports
	case 3:
		if s.resultf != nil {
			return s.resultf(e)
		}
		return fmt.Sprintf("%d / %d", e.Open, e.Total)
	case 4:
		return fmt.Sprintf("%d ms", e.ElapsedMS)
	}
	return ""
}

// countOpen 数出开放端口。
func countOpen(rows []portProbeResult) int {
	n := 0
	for _, row := range rows {
		if row.Status == portStatusOpen {
			n++
		}
	}
	return n
}

// portCheckSource 是端口表的 ui.Table 数据源。
type portCheckSource struct {
	rows    []portProbeResult
	statusf func(string) string
}

// Len 返回行数。
func (s *portCheckSource) Len() int { return len(s.rows) }

// Cell 返回单元格文本。
func (s *portCheckSource) Cell(row, col int) string {
	if row < 0 || row >= len(s.rows) {
		return ""
	}
	r := s.rows[row]
	switch col {
	case 0:
		return strconv.Itoa(r.Port)
	case 1:
		return s.statusText(r.Status)
	case 2:
		if r.Status == portStatusPending {
			return "—"
		}
		return fmt.Sprintf("%d ms", r.LatencyMS)
	case 3:
		if name := portService(r.Port); name != "" {
			return name
		}
		return "—"
	case 4:
		if r.Banner != "" {
			return r.Banner
		}
		if r.Detail != "" && r.Status == portStatusError {
			return r.Detail
		}
		return "—"
	}
	return ""
}

// statusText 把状态码换成当前语言的文本，前面带一个一眼可辨的符号。
func (s *portCheckSource) statusText(status string) string {
	symbol := map[string]string{
		portStatusOpen:    "● ",
		portStatusClosed:  "○ ",
		portStatusTimeout: "… ",
		portStatusError:   "! ",
		portStatusPending: "· ",
	}[status]
	key := map[string]string{
		portStatusOpen:    "tools.port.status.open",
		portStatusClosed:  "tools.port.status.closed",
		portStatusTimeout: "tools.port.status.timeout",
		portStatusError:   "tools.port.status.error",
		portStatusPending: "tools.port.status.pending",
	}[status]
	text := key
	if s.statusf != nil {
		text = s.statusf(key)
	}
	return symbol + text
}
