package tools

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"net"
	"strconv"
	"strings"
	"unicode"
)

// subnetState 是 IPv4 子网计算器的状态。
type subnetState struct {
	ipText   string
	maskText string
	// srcIP / srcMask 是上一次计算用的输入：两者与当前输入不一致时重算。
	srcIP    string
	srcMask  string
	result   *subnetResult
	bitsText string
	err      string
	loaded   bool
}

// subnetResult 是计算结果的扁平快照：字段都是已经格式化好的文本，
// 视图层只负责排版，不再做位运算。
type subnetResult struct {
	IP        string
	Mask      string
	Wildcard  string
	Prefix    int
	Network   string
	Broadcast string
	FirstHost string
	LastHost  string
	Total     uint64
	Usable    uint64

	// class 是 A/B/C/D/E 的字母；classRange 是它对应的地址区间。
	Class      string
	ClassRange string
	// addrType 是地址类型的 i18n 键（私有/回环/…）。
	AddrType string

	// nonContig 为真表示掩码不是连续的 1（例如 255.0.255.0）：
	// 前缀长度按前导 1 的个数显示，界面要额外提示一句。
	nonContig bool

	// 二进制块用的原始值。
	ipBits, maskBits, networkBits uint32
}

// subnetDefaults 是首次进入页面时的演示输入。
const (
	subnetDefaultIP   = "192.168.1.1"
	subnetDefaultMask = "255.255.255.0"
)

// parseSubnet 解析 IP + 掩码（掩码可以是 255.255.255.0、/24、24）。
//
// IP 里带 "/前缀" 时以它为准（`192.168.1.1/24` 直接粘贴即可）。
func parseSubnet(ipText, maskText string) (*subnetResult, error) {
	ipText = strings.TrimSpace(ipText)
	maskText = strings.TrimSpace(maskText)
	if ipText == "" {
		return nil, errors.New("IP 地址不能为空")
	}
	if host, mask, ok := strings.Cut(ipText, "/"); ok {
		ipText, maskText = strings.TrimSpace(host), strings.TrimSpace(mask)
	}

	ip := net.ParseIP(ipText)
	if ip == nil {
		return nil, fmt.Errorf("无法解析 IP 地址 %q", ipText)
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return nil, errors.New("目前只支持 IPv4 地址")
	}

	mask, prefix, contig, err := parseMask(maskText)
	if err != nil {
		return nil, err
	}

	ipBits := binary.BigEndian.Uint32(ip4)
	maskBits := binary.BigEndian.Uint32(mask)
	networkBits := ipBits & maskBits
	broadcastBits := networkBits | ^maskBits

	// 主机位数按掩码里 0 的个数算：非连续掩码也能量出容量。
	hostBits := 32 - bits.OnesCount32(maskBits)
	total := uint64(1) << hostBits

	usable := total - 2
	firstHost, lastHost := networkBits+1, broadcastBits-1
	switch {
	case hostBits == 0: // /32：单个地址，本身就是可用主机
		usable = 1
		firstHost, lastHost = networkBits, networkBits
	case hostBits == 1: // /31：RFC 3021 点对点，两个地址都可用
		usable = 2
		firstHost, lastHost = networkBits, broadcastBits
	}

	r := &subnetResult{
		IP:          ip4.String(),
		Mask:        maskTextOf(maskBits),
		Wildcard:    uintToIPv4(^maskBits),
		Prefix:      prefix,
		Network:     uintToIPv4(networkBits),
		Broadcast:   uintToIPv4(broadcastBits),
		FirstHost:   uintToIPv4(firstHost),
		LastHost:    uintToIPv4(lastHost),
		Total:       total,
		Usable:      usable,
		nonContig:   !contig,
		ipBits:      ipBits,
		maskBits:    maskBits,
		networkBits: networkBits,
	}
	r.Class, r.ClassRange = ipClass(ipBits >> 24)
	r.AddrType = addrTypeKey(ipBits)
	return r, nil
}

// parseMask 把三种写法归一成 32 位掩码。
//
// 返回的 prefix 对非连续掩码是「前导 1 的个数」，仅用于显示 CIDR。
func parseMask(text string) (mask net.IPMask, prefix int, contiguous bool, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, 0, false, errors.New("子网掩码不能为空")
	}
	if strings.HasPrefix(text, "/") {
		text = strings.TrimSpace(text[1:])
	}

	if !strings.Contains(text, ".") {
		n, convErr := strconv.Atoi(text)
		if convErr != nil || n < 0 || n > 32 {
			return nil, 0, false, fmt.Errorf("前缀长度 %q 不合法（0-32）", text)
		}
		return net.CIDRMask(n, 32), n, true, nil
	}

	parsed := net.ParseIP(text)
	if parsed == nil {
		return nil, 0, false, fmt.Errorf("无法解析子网掩码 %q", text)
	}
	m4 := parsed.To4()
	if m4 == nil {
		return nil, 0, false, fmt.Errorf("子网掩码 %q 不是 IPv4 形式", text)
	}
	maskBits := binary.BigEndian.Uint32(m4)
	contiguous = isContiguousMask(maskBits)
	// 连续掩码的前缀长度就是 1 的个数；非连续掩码只数前导 1，用于显示 CIDR。
	if contiguous {
		prefix = bits.OnesCount32(maskBits)
	} else {
		prefix = leadingOnes(maskBits)
	}
	return net.IPMask(m4), prefix, contiguous, nil
}

// isContiguousMask 判断掩码是否形如 111…000…。
func isContiguousMask(m uint32) bool {
	inverted := ^m
	return inverted&(inverted+1) == 0
}

// leadingOnes 数出最高位起连续 1 的个数。
func leadingOnes(m uint32) int {
	n := 0
	for i := 31; i >= 0; i-- {
		if m&(1<<uint(i)) == 0 {
			break
		}
		n++
	}
	return n
}

// maskTextOf 把 32 位掩码还原成点分十进制。
func maskTextOf(m uint32) string {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], m)
	return net.IP(b[:]).String()
}

// uintToIPv4 把 32 位整数还原成点分十进制。
func uintToIPv4(v uint32) string {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return net.IP(b[:]).String()
}

// ipClass 返回首字节对应的 A/B/C/D/E 类与区间。
func ipClass(firstOctet uint32) (string, string) {
	switch {
	case firstOctet < 128:
		return "A", "0.0.0.0 - 127.255.255.255"
	case firstOctet < 192:
		return "B", "128.0.0.0 - 191.255.255.255"
	case firstOctet < 224:
		return "C", "192.0.0.0 - 223.255.255.255"
	case firstOctet < 240:
		return "D", "224.0.0.0 - 239.255.255.255"
	default:
		return "E", "240.0.0.0 - 255.255.255.255"
	}
}

// addrTypeKey 判断地址用途，返回 i18n 键。
func addrTypeKey(ip uint32) string {
	in := func(network string, prefix int) bool {
		mask := net.CIDRMask(prefix, 32)
		base := binary.BigEndian.Uint32(net.ParseIP(network).To4())
		return ip&binary.BigEndian.Uint32(mask) == base
	}
	switch {
	case ip == 0xFFFFFFFF:
		return "tools.subnet.type.limitedBroadcast"
	case in("0.0.0.0", 8):
		return "tools.subnet.type.thisNetwork"
	case in("10.0.0.0", 8), in("172.16.0.0", 12), in("192.168.0.0", 16):
		return "tools.subnet.type.private"
	case in("127.0.0.0", 8):
		return "tools.subnet.type.loopback"
	case in("169.254.0.0", 16):
		return "tools.subnet.type.linkLocal"
	case in("100.64.0.0", 10):
		return "tools.subnet.type.cgnat"
	case in("224.0.0.0", 4):
		return "tools.subnet.type.multicast"
	case in("240.0.0.0", 4):
		return "tools.subnet.type.reserved"
	}
	return "tools.subnet.type.public"
}

// addrTypeLabel 把地址类型的键翻成当前语言。
func (r *subnetResult) addrTypeLabel(t func(string) string) string {
	if r == nil {
		return ""
	}
	return t(r.AddrType)
}

// report 生成与需求样例同结构的整段报告，供「复制完整结果」使用。
func (r *subnetResult) report(t func(string) string) string {
	if r == nil {
		return ""
	}
	const rule = "============================================================"
	var b strings.Builder
	b.WriteString(rule + "\n")
	b.WriteString(rp(t("tools.subnet.reportTitle")) + "\n")
	b.WriteString(rule + "\n")

	kv := func(key, value string) {
		label := key + ":"
		b.WriteString(label + strings.Repeat(" ", max(1, reportLabelWidth-displayWidth(label))) + value + "\n")
	}
	kv(t("tools.subnet.ip"), r.IP)
	kv(t("tools.subnet.mask"), r.Mask)
	kv(t("tools.subnet.wildcard"), r.Wildcard)
	kv(t("tools.subnet.cidr"), fmt.Sprintf("/%d", r.Prefix))
	kv(t("tools.subnet.network"), r.Network)
	kv(t("tools.subnet.broadcast"), r.Broadcast)
	kv(t("tools.subnet.firstHost"), r.FirstHost)
	kv(t("tools.subnet.lastHost"), r.LastHost)
	kv(t("tools.subnet.total"), strconv.FormatUint(r.Total, 10))
	kv(t("tools.subnet.usable"), strconv.FormatUint(r.Usable, 10))

	b.WriteString("\n")
	b.WriteString(rp(t("tools.subnet.binary")) + "\n")
	b.WriteString(r.binaryBlock(t))
	b.WriteString("\n")
	kv(t("tools.subnet.class"), fmt.Sprintf("%s (%s)", r.Class, r.ClassRange))
	kv(t("tools.subnet.addrType"), r.addrTypeLabel(t))
	if r.nonContig {
		b.WriteString(t("tools.subnet.nonContigWarn") + "\n")
	}
	b.WriteString(rule + "\n")
	return b.String()
}

// reportLabelWidth 是报告里「标签 + 冒号」占的显示列宽（按需求样例的 18 列）。
const reportLabelWidth = 18

// binaryBlock 是二进制 / 位权 / 前缀三件套。
//
// 面板宽度有限（大约 80 列等宽），所以每个位只占 2 列：32 位 + 3 个组分隔符
// 加上 10 列标签正好 77 列，不会再被 TextArea 折行。
func (r *subnetResult) binaryBlock(t func(string) string) string {
	if r == nil {
		return ""
	}
	bitsOf := func(v uint32) string {
		var parts [4]string
		for i := 0; i < 4; i++ {
			parts[i] = fmt.Sprintf("%08b", byte(v>>uint(24-8*i)))
		}
		return strings.Join(parts[:], ".")
	}

	var b strings.Builder

	label := func(key, value string) {
		name := rp(t(key)) + ":"
		b.WriteString(name + strings.Repeat(" ", max(1, 10-displayWidth(name))) + value + "\n")
	}
	label("tools.subnet.ip", bitsOf(r.ipBits))
	label("tools.subnet.mask", bitsOf(r.maskBits))
	label("tools.subnet.network", bitsOf(r.networkBits))
	b.WriteString("\n")

	// 位权只列一组：四个字节的位权完全相同。
	b.WriteString(padDisplay(rp(t("tools.subnet.weights")), 10) + "128 64 32 16  8  4  2  1\n\n")

	const cell = 2
	bitRow := func(name string, v uint32) {
		b.WriteString(padDisplay(name, 10))
		for i := 0; i < 32; i++ {
			if i > 0 && i%8 == 0 {
				b.WriteString("│")
			}
			fmt.Fprintf(&b, "%*d", cell, (v>>uint(31-i))&1)
		}
		b.WriteString("\n")
	}
	bitRow(rp(t("tools.subnet.ip")), r.ipBits)
	bitRow(rp(t("tools.subnet.mask")), r.maskBits)
	bitRow(rp(t("tools.subnet.network")), r.networkBits)

	// 前缀条：网络位实心、主机位空心，末尾给出 /n。
	hostBits := 32 - bits.OnesCount32(r.maskBits)
	// 用 # / - 而不是方块字符：某些平台的等宽字体没有 █，会画成一个实心块。
	bar := strings.Repeat("#", 32-hostBits) + strings.Repeat("-", hostBits)
	b.WriteString(padDisplay(rp(t("tools.subnet.prefix")), 10) + bar + fmt.Sprintf("  /%d\n", r.Prefix))
	return b.String()
}

// rp 读取报告里的标签：i18n 查不到时返回原键，避免出现空行。
func rp(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// displayWidth 估算等宽字体下的显示列宽：CJK 与全角标点按 2 列算。
func displayWidth(s string) int {
	width := 0
	for _, r := range s {
		switch {
		case r == '\t':
			width += 4
		case r < 0x1100:
			width++
		case unicode.Is(unicode.Han, r), unicode.Is(unicode.Hangul, r),
			unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r),
			r >= 0x3000 && r <= 0x303F, r >= 0xFF00 && r <= 0xFF60,
			r >= 0x2E80 && r <= 0x2EFF:
			width += 2
		default:
			width++
		}
	}
	return width
}

// padDisplay 按显示列宽右侧补空格（等宽排版对 CJK 标签才对齐）。
func padDisplay(s string, width int) string {
	if n := width - displayWidth(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

// runSubnet 按当前输入重算；输入非法时保留上一次结果之外的错误提示。
func (f *Feature) runSubnet() {
	f.subnet.srcIP, f.subnet.srcMask = f.subnet.ipText, f.subnet.maskText
	r, err := parseSubnet(f.subnet.ipText, f.subnet.maskText)
	if err != nil {
		f.subnet.result = nil
		f.subnet.bitsText = ""
		f.subnet.err = err.Error()
		f.invalidate()
		return
	}
	f.subnet.result = r
	f.subnet.bitsText = r.binaryBlock(f.deps.I18n.T)
	f.subnet.err = ""
	f.invalidate()
}

// copySubnet 复制整段报告。
func (f *Feature) copySubnet() {
	if f.subnet.result == nil {
		return
	}
	f.copyText(f.subnet.result.report(f.deps.I18n.T), &f.subnet.err)
}
