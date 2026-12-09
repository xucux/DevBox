package kit

import (
	"testing"
	"unicode/utf8"

	"github.com/vivaui/viva/components"
)

// classes 把一行代码的着色结果整理成「区间文本 → 类别」便于断言。
func classes(line string, runs []components.MarkdownCodeRun) map[string]components.MarkdownCodeClass {
	out := make(map[string]components.MarkdownCodeClass, len(runs))
	for _, r := range runs {
		out[line[r.Start:r.End]] = r.Class
	}
	return out
}

// runsOf 跑一次高亮。
func runsOf(language, line string) []components.MarkdownCodeRun {
	return HighlightCode(language, line, nil)
}

func TestHighlightGoLine(t *testing.T) {
	line := `func main() { fmt.Println("hi", 42) } // 注释`
	got := classes(line, runsOf("go", line))

	want := map[string]components.MarkdownCodeClass{
		"func":    components.CodeKeyword,
		"main":    components.CodeFunction,
		"Println": components.CodeFunction,
		`"hi"`:    components.CodeString,
		"42":      components.CodeNumber,
		"// 注释":   components.CodeComment,
	}
	for text, class := range want {
		if got[text] != class {
			t.Errorf("%q 类别 = %v，期望 %v（全部区间：%v）", text, got[text], class, got)
		}
	}
	if _, ok := got["fmt"]; ok {
		t.Error("普通标识符不该着色")
	}
}

func TestHighlightStringNotScanned(t *testing.T) {
	// 字符串里的关键字、数字、引号都不能再被当成代码。
	line := `x := "if 123 \" for"`
	got := classes(line, runsOf("go", line))
	if got[`"if 123 \" for"`] != components.CodeString {
		t.Fatalf("整段字符串没被识别：%v", got)
	}
	for text := range got {
		if text != `x` && text != `:=` && text != `"if 123 \" for"` {
			t.Errorf("多余区间 %q", text)
		}
	}
}

func TestHighlightCommentWinsToLineEnd(t *testing.T) {
	line := `echo "a" # rm -rf /`
	got := classes(line, runsOf("bash", line))
	if got[`"a"`] != components.CodeString {
		t.Errorf("注释前的字符串没着色：%v", got)
	}
	if got[`# rm -rf /`] != components.CodeComment {
		t.Errorf("注释没吃到行尾：%v", got)
	}
}

func TestHighlightBashVarsAndFlags(t *testing.T) {
	line := `docker run --rm -it $HOME ${PWD}`
	got := classes(line, runsOf("sh", line))
	if got["--rm"] != components.CodeFlag || got["-it"] != components.CodeFlag {
		t.Errorf("开关没着色：%v", got)
	}
	if got["$HOME"] != components.CodeVariable || got["${PWD}"] != components.CodeVariable {
		t.Errorf("变量没着色：%v", got)
	}
	if got["run"] != 0 && got["run"] != components.CodeKeyword {
		t.Errorf("run 不该是开关：%v", got)
	}
}

func TestHighlightJSONKeys(t *testing.T) {
	line := `{"name": "devbox", "port": 8080}`
	got := classes(line, runsOf("json", line))
	if got[`"name"`] != components.CodeKey || got[`"port"`] != components.CodeKey {
		t.Errorf("JSON 键没按键着色：%v", got)
	}
	if got[`"devbox"`] != components.CodeString {
		t.Errorf("JSON 值没按字符串着色：%v", got)
	}
	if got["8080"] != components.CodeNumber {
		t.Errorf("JSON 数字没着色：%v", got)
	}
}

func TestHighlightDiff(t *testing.T) {
	if got := classes("+added", runsOf("diff", "+added")); got["+added"] != components.CodeAdded {
		t.Errorf("增行没着色：%v", got)
	}
	if got := classes("-gone", runsOf("patch", "-gone")); got["-gone"] != components.CodeRemoved {
		t.Errorf("删行没着色：%v", got)
	}
	if got := classes("@@ -1,2 +3,4 @@", runsOf("diff", "@@ -1,2 +3,4 @@")); got["@@ -1,2 +3,4 @@"] != components.CodeKeyword {
		t.Errorf("块头没着色：%v", got)
	}
}

// 区间必须有序、互不重叠、落在字符边界上——框架按这个约定绘制。
func TestHighlightRunsAreWellFormed(t *testing.T) {
	lines := []string{
		`func 计算(值 int) int { return 值 * 2 } // 中文注释`,
		`SELECT * FROM "表" WHERE id = 0x1F; -- 注释`,
		`<div class="a">文本</div><!-- 注释 -->`,
		`key = "未闭合`,
		`   `,
		``,
	}
	for _, lang := range []string{"go", "sql", "html", "ini", "yaml", "unknown", ""} {
		for _, line := range lines {
			runs := runsOf(lang, line)
			prev := 0
			for _, r := range runs {
				if r.Start < prev || r.End <= r.Start || r.End > len(line) {
					t.Fatalf("%s %q 区间越界或重叠: %+v", lang, line, runs)
				}
				if !utf8.RuneStart(line[r.Start]) || (r.End < len(line) && !utf8.RuneStart(line[r.End])) {
					t.Fatalf("%s %q 区间没落在字符边界: %+v", lang, line, runs)
				}
				prev = r.End
			}
		}
	}
}

// 不认识的语言整块按普通代码画，不猜。
func TestHighlightUnknownLanguage(t *testing.T) {
	if runs := runsOf("brainfuck", "+[->+<]"); len(runs) != 0 {
		t.Fatalf("未知语言不该产出区间: %+v", runs)
	}
	if runs := runsOf("", "func main() {}"); len(runs) != 0 {
		t.Fatalf("空语言不该产出区间: %+v", runs)
	}
}

// info string 只认第一段：```go title=x 仍按 go 处理。
func TestHighlightInfoString(t *testing.T) {
	if runs := runsOf("go title=main.go", "func main() {}"); len(runs) == 0 {
		t.Fatal("带参数的 info string 没识别出语言")
	}
	if runs := runsOf("  GO  ", "func main() {}"); len(runs) == 0 {
		t.Fatal("大小写与空白没归一")
	}
}
