package kit

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vivaui/viva/components"
)

// HighlightCode 是 ui/markdown 的 Style.Highlight 回调：给围栏代码块的一行标出着色区间。
//
// 框架按行调用（language 是围栏的 info string，line 是其中一行），所以只做「一行之内
// 就能判断」的着色：跨行的字符串与注释只在起始行着色——这与框架对 Highlight 的约定一致
// （"only colored where the lexer can tell from the line itself"）。
//
// 返回的区间按字节给出、按出现顺序追加、互不重叠、落在字符边界上；没标到的部分按普通代码画。
// 不认识的语言返回 dst 原样（整块按普通代码画），不猜。
func HighlightCode(language, line string, dst []components.MarkdownCodeRun) []components.MarkdownCodeRun {
	if line == "" {
		return dst
	}
	spec := codeSpecFor(language)
	if spec == nil {
		return dst
	}
	return spec.scan(line, dst)
}

// codeSpec 是一类语言的行内词法规则。
type codeSpec struct {
	// lineComments 是行注释起始串，命中后一直到行尾都是注释。
	lineComments []string
	// blockComment 是单行内能配对的块注释起止串；跨行的不管（按行调用）。
	blockComment [2]string
	// quotes 是字符串引号集合；空表示不认字符串。
	quotes string
	// keywords 是关键字集合。
	keywords map[string]struct{}
	// foldCase 为真时关键字不分大小写（SQL、PowerShell、批处理）。
	foldCase bool
	// dollarVars 认 $name / ${name} 形式的变量。
	dollarVars bool
	// flags 认 -x / --xx 形式的命令行开关。
	flags bool
	// keys 把「后面紧跟 ':' 或 '=' 的标识符/字符串」当键。
	keys bool
	// diff 按补丁行着色（+ / - / @@）。
	diff bool
}

// run 造一个区间。
func run(start, end int, class components.MarkdownCodeClass) components.MarkdownCodeRun {
	return components.MarkdownCodeRun{Start: start, End: end, Class: class}
}

// scan 从左到右扫一行，边扫边追加区间：顺序与不重叠由「只向前推进」保证。
func (s *codeSpec) scan(line string, dst []components.MarkdownCodeRun) []components.MarkdownCodeRun {
	if s.diff {
		return scanDiff(line, dst)
	}
	i := 0
	for i < len(line) {
		if end, ok := s.commentAt(line, i); ok {
			return append(dst, run(i, end, components.CodeComment))
		}

		c := line[i]
		switch {
		case s.quotes != "" && strings.IndexByte(s.quotes, c) >= 0:
			end := scanString(line, i)
			class := components.CodeString
			// JSON/YAML/INI 的键是带引号的字符串：后面紧跟 ':' 就按「键」着色。
			if s.keys && nextNonSpace(line, end) == ':' {
				class = components.CodeKey
			}
			dst = append(dst, run(i, end, class))
			i = end
		case s.dollarVars && c == '$':
			end := scanVar(line, i)
			if end > i+1 {
				dst = append(dst, run(i, end, components.CodeVariable))
			}
			i = end
		case c >= '0' && c <= '9':
			end := scanNumber(line, i)
			dst = append(dst, run(i, end, components.CodeNumber))
			i = end
		case s.flags && c == '-' && isFlagStart(line, i):
			end := scanFlag(line, i)
			dst = append(dst, run(i, end, components.CodeFlag))
			i = end
		case c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			end := scanIdent(line, i)
			if class := s.classify(line[i:end], line, end); class != 0 {
				dst = append(dst, run(i, end, class))
			}
			i = end
		case c >= utf8.RuneSelf:
			r, size := utf8.DecodeRuneInString(line[i:])
			if unicode.IsLetter(r) {
				end := scanIdent(line, i)
				if class := s.classify(line[i:end], line, end); class != 0 {
					dst = append(dst, run(i, end, class))
				}
				i = end
				continue
			}
			i += size
		default:
			i++
		}
	}
	return dst
}

// commentAt 返回从 i 开始的注释区间；没有注释时 ok 为假。
func (s *codeSpec) commentAt(line string, i int) (int, bool) {
	for _, prefix := range s.lineComments {
		if strings.HasPrefix(line[i:], prefix) {
			return len(line), true
		}
	}
	if s.blockComment[0] != "" && strings.HasPrefix(line[i:], s.blockComment[0]) {
		if idx := strings.Index(line[i+len(s.blockComment[0]):], s.blockComment[1]); idx >= 0 {
			return i + len(s.blockComment[0]) + idx + len(s.blockComment[1]), true
		}
		return len(line), true
	}
	return 0, false
}

// classify 判断一个标识符是什么：关键字 > 函数（后面紧跟 '('）> 键（后面紧跟 ':' 或 '='）。
//
// 关键字默认区分大小写：`Println` 是方法名而不是内置 `println`；SQL 这类大小写不敏感的
// 语言在规则里开 foldCase。
func (s *codeSpec) classify(word, line string, end int) components.MarkdownCodeClass {
	key := word
	if s.foldCase {
		key = strings.ToLower(word)
	}
	if _, ok := s.keywords[key]; ok {
		return components.CodeKeyword
	}
	switch nextNonSpace(line, end) {
	case '(':
		return components.CodeFunction
	case ':', '=':
		if s.keys {
			return components.CodeKey
		}
	}
	return 0
}

// nextNonSpace 返回 end 之后第一个非空白字节；到行尾返回 0。
func nextNonSpace(line string, end int) byte {
	for i := end; i < len(line); i++ {
		switch line[i] {
		case ' ', '\t':
			continue
		default:
			return line[i]
		}
	}
	return 0
}

// scanString 返回从 i 开始的字符串结束位置（不含引号闭合时到行尾）。
func scanString(line string, i int) int {
	quote := line[i]
	for j := i + 1; j < len(line); j++ {
		switch line[j] {
		case '\\':
			j++
		case quote:
			return j + 1
		}
	}
	return len(line)
}

// scanVar 返回 $name / ${name} 的结束位置；只有 '$' 时返回 i+1。
func scanVar(line string, i int) int {
	j := i + 1
	if j < len(line) && line[j] == '{' {
		j++
		for j < len(line) && line[j] != '}' {
			j++
		}
		if j < len(line) {
			j++
		}
		return j
	}
	start := j
	for j < len(line) && isIdentByte(line[j]) {
		j++
	}
	if j == start {
		return i + 1
	}
	return j
}

// scanNumber 返回数字字面量的结束位置：十进制、十六进制（0x）、带下划线与小数点。
func scanNumber(line string, i int) int {
	j := i
	if line[j] == '0' && j+1 < len(line) && (line[j+1] == 'x' || line[j+1] == 'X') {
		j += 2
	}
	for j < len(line) {
		c := line[j]
		if (c >= '0' && c <= '9') || c == '.' || c == '_' ||
			(c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			j++
			continue
		}
		break
	}
	return j
}

// isFlagStart 判断 i 处的 '-' 是不是命令行开关的开头。
func isFlagStart(line string, i int) bool {
	if i+1 >= len(line) {
		return false
	}
	next := line[i+1]
	return next == '-' || (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z')
}

// scanFlag 返回 -x / --xx 的结束位置。
func scanFlag(line string, i int) int {
	j := i + 1
	if j < len(line) && line[j] == '-' {
		j++
	}
	for j < len(line) && (isIdentByte(line[j]) || line[j] == '-') {
		j++
	}
	return j
}

// scanIdent 返回标识符的结束位置（字母、数字、下划线，含非 ASCII 字母）。
func scanIdent(line string, i int) int {
	j := i
	for j < len(line) {
		if isIdentByte(line[j]) {
			j++
			continue
		}
		if line[j] >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(line[j:])
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				j += size
				continue
			}
		}
		break
	}
	return j
}

func isIdentByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// scanDiff 给补丁行着色：文件头是注释，+ / - 是增删，@@ 是块头。
func scanDiff(line string, dst []components.MarkdownCodeRun) []components.MarkdownCodeRun {
	switch {
	case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
		return append(dst, run(0, len(line), components.CodeComment))
	case strings.HasPrefix(line, "@@"):
		return append(dst, run(0, len(line), components.CodeKeyword))
	case strings.HasPrefix(line, "+"):
		return append(dst, run(0, len(line), components.CodeAdded))
	case strings.HasPrefix(line, "-"):
		return append(dst, run(0, len(line), components.CodeRemoved))
	}
	return dst
}

// codeSpecs 是语言规则表：键是规范化后的语言名。
var codeSpecs = map[string]*codeSpec{
	"go": {
		lineComments: []string{"//"},
		blockComment: [2]string{"/*", "*/"},
		quotes:       "\"`",
		keywords: keywordSet("break case chan const continue default defer else fallthrough for func go goto " +
			"if import interface map package range return select struct switch type var " +
			"bool byte complex64 complex128 error float32 float64 int int8 int16 int32 int64 rune string " +
			"uint uint8 uint16 uint32 uint64 uintptr any nil true false iota make new len cap append copy " +
			"delete panic recover print println"),
	},
	"javascript": {
		lineComments: []string{"//"},
		blockComment: [2]string{"/*", "*/"},
		quotes:       "\"'`",
		keywords: keywordSet("async await break case catch class const continue debugger default delete do " +
			"else export extends finally for from function get if import in instanceof let new of return " +
			"set static super switch this throw try typeof var void while with yield " +
			"null undefined true false NaN Infinity"),
	},
	"typescript": {
		lineComments: []string{"//"},
		blockComment: [2]string{"/*", "*/"},
		quotes:       "\"'`",
		keywords: keywordSet("abstract any as async await boolean break case catch class const continue " +
			"declare default delete do else enum export extends finally for from function get if implements " +
			"import in infer instanceof interface is keyof let namespace never new number of private " +
			"protected public readonly return set static string super switch symbol this throw try type " +
			"typeof undefined unknown var void while yield null true false"),
	},
	"python": {
		lineComments: []string{"#"},
		quotes:       "\"'",
		keywords: keywordSet("and as assert async await break class continue def del elif else except finally " +
			"for from global if import in is lambda nonlocal not or pass raise return try while with yield " +
			"None True False self cls match case"),
	},
	"bash": {
		lineComments: []string{"#"},
		quotes:       "\"'",
		dollarVars:   true,
		flags:        true,
		keywords: keywordSet("if then else elif fi for while until do done case esac function in select " +
			"time coproc return break continue local export readonly declare unset shift source alias " +
			"eval exec exit trap set true false"),
	},
	"json": {
		quotes:   "\"'",
		keys:     true,
		keywords: keywordSet("true false null"),
	},
	"yaml": {
		lineComments: []string{"#"},
		quotes:       "\"'",
		keys:         true,
		keywords:     keywordSet("true false null yes no on off"),
	},
	"sql": {
		lineComments: []string{"--"},
		blockComment: [2]string{"/*", "*/"},
		quotes:       "'\"",
		foldCase:     true,
		keywords: keywordSet("select from where insert into values update set delete create table drop alter " +
			"add index view join inner left right full outer on group by order having limit offset union all " +
			"distinct as and or not in exists between like is null primary key foreign references default " +
			"unique check constraint begin commit rollback transaction with case when then else end"),
	},
	"c": {
		lineComments: []string{"//"},
		blockComment: [2]string{"/*", "*/"},
		quotes:       "\"'",
		keywords: keywordSet("auto break case char const continue default do double else enum extern float " +
			"for goto if inline int long register restrict return short signed sizeof static struct switch " +
			"typedef union unsigned void volatile while NULL true false"),
	},
	"java": {
		lineComments: []string{"//"},
		blockComment: [2]string{"/*", "*/"},
		quotes:       "\"'",
		keywords: keywordSet("abstract assert boolean break byte case catch char class const continue default " +
			"do double else enum extends final finally float for if implements import instanceof int " +
			"interface long native new package private protected public return short static strictfp super " +
			"switch synchronized this throw throws transient try void volatile while " +
			"true false null var record sealed permits yield"),
	},
	"rust": {
		lineComments: []string{"//"},
		blockComment: [2]string{"/*", "*/"},
		quotes:       "\"'",
		keywords: keywordSet("as async await break const continue crate dyn else enum extern false fn for if " +
			"impl in let loop match mod move mut pub ref return self Self static struct super trait true " +
			"type unsafe use where while"),
	},
	"css": {
		blockComment: [2]string{"/*", "*/"},
		quotes:       "\"'",
		keys:         true,
	},
	"html": {
		blockComment: [2]string{"<!--", "-->"},
		quotes:       "\"'",
	},
	"ini": {
		lineComments: []string{"#", ";"},
		quotes:       "\"'",
		keys:         true,
	},
	"powershell": {
		lineComments: []string{"#"},
		quotes:       "\"'",
		dollarVars:   true,
		flags:        true,
		foldCase:     true,
		keywords: keywordSet("if else elseif switch foreach for while do until break continue function " +
			"return param begin process end try catch finally throw trap class enum using namespace " +
			"true false null"),
	},
	"bat": {
		lineComments: []string{"rem ", "REM ", "::"},
		quotes:       "\"",
		flags:        true,
		dollarVars:   true,
		foldCase:     true,
		keywords:     keywordSet("if else for in do goto call set echo exit not exist defined errorlevel"),
	},
	"dockerfile": {
		lineComments: []string{"#"},
		quotes:       "\"'",
		keywords: keywordSet("from as run cmd label maintainer expose env add copy entrypoint volume user " +
			"workdir arg onbuild stopsignal healthcheck shell"),
	},
	"diff": {diff: true},
}

// languageAliases 把常见的别名与带参数的 info string 归一到规则表的键。
var languageAliases = map[string]string{
	"golang": "go", "js": "javascript", "jsx": "javascript", "mjs": "javascript", "cjs": "javascript",
	"ts": "typescript", "tsx": "typescript", "py": "python", "py3": "python",
	"sh": "bash", "shell": "bash", "zsh": "bash", "console": "bash",
	"yml": "yaml", "c++": "c", "cpp": "c", "h": "c", "hpp": "c", "cc": "c", "objc": "c",
	"kotlin": "java", "kt": "java", "rs": "rust", "scss": "css", "less": "css",
	"xml": "html", "svg": "html", "toml": "ini", "conf": "ini", "cfg": "ini",
	"ps1": "powershell", "pwsh": "powershell", "cmd": "bat", "patch": "diff",
}

// codeSpecFor 取语言规则；info string 只认第一段（"go title=x" 取 "go"），不认识的返回 nil。
func codeSpecFor(language string) *codeSpec {
	name := strings.ToLower(strings.TrimSpace(language))
	if idx := strings.IndexAny(name, " \t"); idx > 0 {
		name = name[:idx]
	}
	if name == "" {
		return nil
	}
	if alias, ok := languageAliases[name]; ok {
		name = alias
	}
	return codeSpecs[name]
}

// keywordSet 把空格分隔的关键字串变成集合。
func keywordSet(words string) map[string]struct{} {
	set := make(map[string]struct{})
	for _, word := range strings.Fields(words) {
		set[word] = struct{}{}
	}
	return set
}
