package tools

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFormatUUIDBothForms(t *testing.T) {
	const spaced = "3f2504e0-4f89-41d3-9a0c-0305e82c3301"
	const plain = "3f2504e04f8941d39a0c0305e82c3301"

	if got := formatUUID(spaced, false); got != plain {
		t.Fatalf("去横线 = %q，想要 %q", got, plain)
	}
	if got := formatUUID(plain, true); got != spaced {
		t.Fatalf("补横线 = %q，想要 %q", got, spaced)
	}
	// 长度不对的输入原样返回，不做猜测性截断。
	if got := formatUUID("not-a-uuid", false); got != "not-a-uuid" {
		t.Fatalf("非法输入被改写了: %q", got)
	}
}

// 生成器按「数据中心 + 机器号 + 序列」发号，反解必须能原样拆回来。
func TestSnowflakeRoundTrip(t *testing.T) {
	g := newSnowflakeGen(3, 7)
	now := time.Date(2026, 12, 10, 20, 18, 38, 0, time.UTC)
	id, err := g.Next(now)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := decodeSnowflake(id)
	if err != nil {
		t.Fatal(err)
	}
	if parts.at.UnixMilli() != now.UnixMilli() {
		t.Fatalf("时间反解 = %v，想要 %v", parts.at, now)
	}
	if parts.dc != 3 || parts.worker != 7 || parts.seq != 0 {
		t.Fatalf("分段反解 = dc %d worker %d seq %d", parts.dc, parts.worker, parts.seq)
	}
}

// 同一毫秒内连续发号靠序列区分；用满 4096 条后借下一毫秒，仍然严格递增。
func TestSnowflakeStrictlyIncreasing(t *testing.T) {
	g := newSnowflakeGen(0, 0)
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	const n = 5000
	var last int64
	for i := range n {
		id, err := g.Next(now)
		if err != nil {
			t.Fatalf("第 %d 条失败: %v", i, err)
		}
		if i > 0 && id <= last {
			t.Fatalf("第 %d 条没有递增: %d <= %d", i, id, last)
		}
		last = id
	}
	parts, err := decodeSnowflake(last)
	if err != nil {
		t.Fatal(err)
	}
	// 4096 条用满第一毫秒，余下 904 条落在下一毫秒。
	if want := now.Add(time.Millisecond).UnixMilli(); parts.at.UnixMilli() != want {
		t.Fatalf("借毫秒后的时间 = %v，想要 %v", parts.at.UnixMilli(), want)
	}
}

// 时钟回拨不能发重复号：停在上一毫秒继续用序列。
func TestSnowflakeClockRollback(t *testing.T) {
	g := newSnowflakeGen(0, 0)
	at := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	first, err := g.Next(at)
	if err != nil {
		t.Fatal(err)
	}
	second, err := g.Next(at.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("回拨后发出了重复 ID")
	}
	parts, err := decodeSnowflake(second)
	if err != nil {
		t.Fatal(err)
	}
	if parts.at.UnixMilli() != at.UnixMilli() || parts.seq != 1 {
		t.Fatalf("回拨后应停在上一毫秒续号，得到 %v seq=%d", parts.at, parts.seq)
	}
}

func TestDecodeSnowflakeRejectsBadInput(t *testing.T) {
	for _, raw := range []string{"0", "-1"} {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeSnowflake(id); err == nil {
			t.Fatalf("%s 应当被拒绝", raw)
		}
	}
}

// 页面上的「解析」把结果拼成人话：时间、数据中心、机器号、序列都要在。
func TestDecodeInputNote(t *testing.T) {
	f := mustFeature(t)
	g := newSnowflakeGen(2, 5)
	id, err := g.Next(time.Date(2026, 12, 10, 12, 34, 56, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	f.snow.decodeInput = strconv.FormatInt(id, 10)
	f.decodeInputSnowflake()
	if f.snow.decodeBad {
		t.Fatalf("合法 ID 被判失败: %s", f.snow.decodeNote)
	}
	for _, want := range []string{"2026-12-10 12:34:56", "数据中心 2", "机器号 5", "序列 0"} {
		if !strings.Contains(f.snow.decodeNote, want) {
			t.Fatalf("解析结果缺少 %q: %s", want, f.snow.decodeNote)
		}
	}

	f.snow.decodeInput = "abc"
	f.decodeInputSnowflake()
	if !f.snow.decodeBad || f.snow.decodeNote == "" {
		t.Fatal("非法输入没有给出错误提示")
	}
}
