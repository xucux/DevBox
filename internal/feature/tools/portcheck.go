package tools

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vivaui/viva/ui"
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
	table    ui.TableState
}

// portProbeResult 是一个端口的探测结果。
type portProbeResult struct {
	Port      int
	Status    string
	LatencyMS int64
	Banner    string
	Detail    string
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
	2375:  "Docker",
	2376:  "Docker TLS",
	3000:  "Dev server",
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
	8443:  "HTTPS alt",
	8888:  "HTTP alt",
	9000:  "HTTP alt",
	9090:  "HTTP alt",
	9200:  "Elasticsearch",
	9300:  "Elasticsearch",
	11211: "Memcached",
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
		f.post(func() {
			if gen != f.pc.gen {
				return
			}
			f.pc.checking = false
			f.pc.elapsed = elapsed
			f.invalidate()
		})
	}()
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
