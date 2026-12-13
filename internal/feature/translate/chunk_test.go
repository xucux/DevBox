package translate

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// stubEngine 记录每次请求，并按 fn 返回结果。
type stubEngine struct {
	id    EngineID
	mu    sync.Mutex
	calls []string
	fn    func(Request) (Result, error)
}

func (s *stubEngine) ID() EngineID { return s.id }
func (s *stubEngine) Label() string {
	if s.id == "" {
		return "stub"
	}
	return string(s.id)
}
func (s *stubEngine) Translate(_ context.Context, req Request) (Result, error) {
	s.mu.Lock()
	s.calls = append(s.calls, req.Text)
	s.mu.Unlock()
	if s.fn != nil {
		return s.fn(req)
	}
	return Result{Text: req.Text, Detected: LangAuto}, nil
}
func (s *stubEngine) Probe(context.Context) (Probe, error) { return Probe{}, nil }

// 分片的第一条铁律：拼回去必须与原文逐字符相同（不丢字、不重复、不补分隔符）。
func TestSplitPreservesText(t *testing.T) {
	inputs := []string{
		"",
		"短文本",
		strings.Repeat("这是一句中文。", 800),                       // 7200 字，中文标点
		strings.Repeat("The proxy bypasses the call. ", 400), // 英文句子
		strings.Repeat("x", 9000),                            // 没有任何切点的长串
		strings.Repeat("段落一的内容\n\n段落二的内容\n\n", 300),          // 大量空行
		"3.14 是圆周率。e.g. 这个写法不该在 e. 处切开。" + strings.Repeat("尾巴。", 2000),
	}
	for _, in := range inputs {
		chunks := splitForEngine(in, 1000)
		if got := strings.Join(chunks, ""); got != in {
			t.Fatalf("拼接后与原文不一致（原文 %d 字，拼回 %d 字）", utf8.RuneCountInString(in), utf8.RuneCountInString(got))
		}
		for i, c := range chunks {
			if n := utf8.RuneCountInString(c); n > 1000 {
				t.Fatalf("第 %d 片有 %d 字，超过上限 1000", i+1, n)
			}
			if n := utf8.RuneCountInString(c); n == 0 && len(chunks) > 1 {
				t.Fatalf("第 %d 片是空的", i+1)
			}
		}
	}
}

// 有空行时优先切在段落之间，别把句子拦腰截断。
func TestSplitPrefersParagraph(t *testing.T) {
	text := strings.Repeat("甲", 1500) + "\n\n" + strings.Repeat("乙", 1500)
	chunks := splitForEngine(text, 2000)
	if len(chunks) != 2 {
		t.Fatalf("应切成 2 片，实际 %d", len(chunks))
	}
	if !strings.HasSuffix(chunks[0], "\n\n") {
		t.Fatalf("第一片应以空行结尾: %q", tail(chunks[0], 6))
	}
	if !strings.HasPrefix(chunks[1], "乙") {
		t.Fatalf("第二片应从段落开头: %q", head(chunks[1], 6))
	}
}

// 没有标点也没有空格（长串代码）时硬切，但不能切坏 UTF-8。
func TestSplitHardCutKeepsUTF8(t *testing.T) {
	text := strings.Repeat("囧", 900)
	chunks := splitForEngine(text, 400)
	if len(chunks) != 3 {
		t.Fatalf("900/400 应切成 3 片，实际 %d", len(chunks))
	}
	for _, c := range chunks {
		if !utf8.ValidString(c) {
			t.Fatal("切出了非法 UTF-8")
		}
	}
}

// 英文句点后没有空格时（3.14、e.g.）不当作句末。
func TestSplitDoesNotCutDecimal(t *testing.T) {
	text := strings.Repeat("3.14", 400) // 1600 字符，无空格无中文标点
	chunks := splitForEngine(text, 1000)
	if len(chunks) < 2 {
		t.Fatalf("应至少切一刀: %d", len(chunks))
	}
	for _, c := range chunks {
		if strings.HasPrefix(c, "14") {
			t.Fatalf("在数字中间切开了: %q", head(c, 8))
		}
	}
}

// 分片请求：顺序、进度、合并源语种、字符数按原文计。
func TestTranslateInChunks(t *testing.T) {
	old := chunkPause
	chunkPause = 0
	defer func() { chunkPause = old }()

	eng := &stubEngine{id: EngineAliyun, fn: func(req Request) (Result, error) {
		return Result{Text: "译文(" + string(rune('0'+len(req.Text)%10)) + ")", Detected: LangEN}, nil
	}}
	text := strings.Repeat("这是测试文本。", 400) // 2800 字 → 1 片
	if n := len(splitForEngine(text, engineChunkRunes)); n != 1 {
		t.Fatalf("2800 字应 1 片，实际 %d", n)
	}

	var progress []Progress
	res, err := translateInChunks(context.Background(), eng, Request{Text: text, Source: LangZH, Target: LangEN}, func(p Progress) {
		progress = append(progress, p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(eng.calls) != 1 || len(progress) != 1 || progress[0] != (Progress{Index: 1, Total: 1}) {
		t.Fatalf("单片的请求/进度不对: calls=%d progress=%v", len(eng.calls), progress)
	}
	if res.Chars != 2800 || res.Chunks != 1 || res.Detected != LangEN {
		t.Fatalf("结果元信息不对: %+v", res)
	}

	// 长文本：两片，进度 1/2、2/2，第二次请求拿到的是第二段。
	long := strings.Repeat("甲", 5000)
	eng2 := &stubEngine{id: EngineTencent}
	progress = nil
	res2, err := translateInChunks(context.Background(), eng2, Request{Text: long, Source: LangAuto, Target: LangEN}, func(p Progress) {
		progress = append(progress, p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(eng2.calls) != 2 || res2.Chunks != 2 {
		t.Fatalf("5000 字应分 2 次请求: calls=%d chunks=%d", len(eng2.calls), res2.Chunks)
	}
	if progress[0] != (Progress{Index: 1, Total: 2}) || progress[1] != (Progress{Index: 2, Total: 2}) {
		t.Fatalf("进度序列不对: %v", progress)
	}
	if strings.Join(eng2.calls, "") != long {
		t.Fatal("两次请求的文本拼起来应等于原文")
	}
}

// 超过 8 片直接拒绝，不要打十几个计费请求。
func TestTranslateTooLongRejected(t *testing.T) {
	old := chunkPause
	chunkPause = 0
	defer func() { chunkPause = old }()

	eng := &stubEngine{id: EngineDeepL}
	_, err := translateInChunks(context.Background(), eng, Request{Text: strings.Repeat("x", engineChunkRunes*engineMaxChunks+1)}, nil)
	var ee *EngineError
	if !errors.As(err, &ee) || ee.Key != "translate.err.tooLong" {
		t.Fatalf("应拒绝并给出「太长」: %v", err)
	}
	if len(eng.calls) != 0 {
		t.Fatalf("拒绝时不该发请求，实际 %d 次", len(eng.calls))
	}
}

// 中间某片失败要原样上报，不能把缺一段的译文当成功返回。
func TestTranslateChunkErrorAborts(t *testing.T) {
	old := chunkPause
	chunkPause = 0
	defer func() { chunkPause = old }()

	n := 0
	eng := &stubEngine{id: EngineAliyun, fn: func(req Request) (Result, error) {
		n++
		if n == 2 {
			return Result{}, deeplError(403, []byte(`{"message":"nope"}`))
		}
		return Result{Text: "ok"}, nil
	}}
	_, err := translateInChunks(context.Background(), eng, Request{Text: strings.Repeat("a", 5000)}, nil)
	if err == nil {
		t.Fatal("第二片失败应中止")
	}
	if len(eng.calls) != 2 {
		t.Fatalf("失败后不该继续请求: %d 次", len(eng.calls))
	}
}

// 取消要能在分片之间生效（不用等整篇翻完）。
func TestTranslateChunkCancel(t *testing.T) {
	old := chunkPause
	chunkPause = 20 * time.Millisecond
	defer func() { chunkPause = old }()

	ctx, cancel := context.WithCancel(context.Background())
	eng := &stubEngine{id: EngineAliyun, fn: func(req Request) (Result, error) {
		cancel() // 第一片成功后就取消
		return Result{Text: "ok"}, nil
	}}
	_, err := translateInChunks(ctx, eng, Request{Text: strings.Repeat("a", 5000)}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("应返回取消: %v", err)
	}
	if len(eng.calls) != 1 {
		t.Fatalf("取消后不该继续请求: %d 次", len(eng.calls))
	}
}

// 拼接规则：英文之间补空格，中文之间不补。
func TestJoinTranslatedSpacing(t *testing.T) {
	cases := []struct {
		parts []string
		want  string
	}{
		{[]string{"The proxy ignores it.", "Next sentence."}, "The proxy ignores it. Next sentence."},
		{[]string{"代理会忽略它。", "下一句。"}, "代理会忽略它。下一句。"},
		{[]string{"中文。", "English"}, "中文。English"},
		{[]string{"English", "中文。"}, "English中文。"}, // 译文同语种，混排只是兜底
		{[]string{"a ", "b"}, "a b"},
	}
	for _, tc := range cases {
		if got := joinTranslated(tc.parts); got != tc.want {
			t.Fatalf("joinTranslated(%q) = %q，期望 %q", tc.parts, got, tc.want)
		}
	}
}

// head/tail 是断言失败时打印的片段（按 rune 取，别切坏中文）。
func head(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func tail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}
