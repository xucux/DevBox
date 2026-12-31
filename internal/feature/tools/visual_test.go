//go:build visual

package tools

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"

	"github.com/xucux/devbox/internal/kit"
)

// TestRenderToolsHome 截卡片首页：确认分组、卡片文字与图标都画出来了。
func TestRenderToolsHome(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	// 首页要高一点才能把「网络工具」分组也拍进文档截图。
	renderToolsSize(t, feature, "tools-home.png", 828, "编码工具箱", "计算器", "网络工具", "颜色工具")
}

// TestRenderEncodingBase64 截编码工具箱的 Base64 标签：输入与结果都在。
func TestRenderEncodingBase64(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolEncoding
	feature.enc.tab = encTabBase64
	feature.enc.input = "hello"
	feature.runBase64(false)
	renderTools(t, feature, "tools-encoding.png", "编码工具箱", "aGVsbG8=")
}

// TestRenderCalculator 截计算器页：确认表达式与结果排版。
func TestRenderCalculator(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolCalc
	feature.calc.input = "(0x10 + 2) * 3 ^ 2"
	feature.runCalc()
	renderTools(t, feature, "tools-calc.png", "计算器", "(0x10 + 2) * 3 ^ 2", "162")
}

// TestRenderBaseConvert 截进制转换页：输入 48879 的五行结果卡、分组数值与小字位权公式。
func TestRenderBaseConvert(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolBase
	feature.base.input = "48879"
	feature.syncBase()
	renderToolsSize(t, feature, "tools-baseconv-filled.png", 920,
		"转换结果", "1011 1110 1110 1111", "= 4×10⁴ + 8×10³ + 8×10² + 7×10¹ + 9×10⁰", "设为源")
}

// TestRenderBaseConvertError 截输入有误时保留上次有效结果（半透明）的状态。
func TestRenderBaseConvertError(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolBase
	feature.base.input = "48879"
	feature.syncBase()
	feature.base.input = "48879G"
	feature.syncBase()
	renderToolsSize(t, feature, "tools-baseconv-error.png", 920,
		"保留上次有效结果", "「G」不是合法的 10 进制数字")
}

// TestRenderBaseConvertLight 用设计稿同款薄荷浅色主题截一张，核对令牌与对比度。
func TestRenderBaseConvertLight(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolBase
	feature.base.input = "48879"
	feature.syncBase()
	session := openToolPage(t, feature, kit.ThemeMint, false, 1040, 920)
	if err := session.Wait(350 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"转换结果", "1011 1110 1110 1111", "设为源"} {
		if !session.HasText(want) {
			t.Errorf("浅色截图里缺少 %q", want)
		}
	}
	writeToolsShot(t, session, "tools-baseconv-light.png")
}

// TestRenderQR 截二维码页：确认位图能画出来。
func TestRenderQR(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolQR
	feature.qr.text = "https://vivaui.dev"
	feature.runQR()
	if feature.qr.bitmap == nil {
		t.Fatal("二维码位图未生成")
	}
	renderTools(t, feature, "tools-qr.png", "二维码", "生成二维码")
}

// TestRenderADBTool 截 ADB 的常用命令页与上报组件体检页。
func TestRenderADBTool(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolADB
	feature.adb.loaded = true
	feature.adb.adbPath = `C:\Android\platform-tools\adb.exe`
	feature.adb.devices = []adbDevice{{Serial: "R58M123ABC", State: "device", Model: "Redmi 13C"}}
	feature.adb.device = "R58M123ABC"
	feature.adb.outputCmd = "设备信息"
	feature.adb.output = "Xiaomi\nRedmi 13C\n14\n34\narm64-v8a"

	renderTools(t, feature, "tools-adb.png", "设备与命令", "设备信息", "Redmi 13C")

	feature.adb.tab = adbTabCheckup
	feature.adb.brand = "Xiaomi"
	feature.adb.checkDevice = feature.adb.device
	feature.adb.checkScanned = true
	feature.adb.checkRows = buildCheckRows("Xiaomi",
		map[string]bool{
			"com.mobiletools.systemhelper": true,
			"com.miui.dmregservice":        true,
		},
		map[string]bool{"com.miui.dmregservice": true},
		map[string]bool{
			"com.mobiletools.systemhelper": true,
			"com.miui.dmregservice":        true,
			"com.xiaomi.registration":      true,
		},
	)
	renderTools(t, feature, "tools-adb-checkup.png", "上报组件体检", "联通 SystemHelper", "卸载")

	feature.adb.helpOpen = true
	renderTools(t, feature, "tools-adb-help.png", "上报组件体检说明", "开启 USB 调试", "安全边界")
}

// TestRenderSnowflake 截雪花 ID 工具：参数行、生成列表与反解结果。
func TestRenderSnowflake(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolSnow
	feature.snow.dc = 2
	feature.snow.worker = 5
	feature.snow.count = 5
	feature.runSnowflake()
	if len(feature.snow.items) != 5 {
		t.Fatalf("生成了 %d 条，想要 5 条", len(feature.snow.items))
	}
	feature.snow.decodeInput = feature.snow.items[len(feature.snow.items)-1]
	feature.decodeInputSnowflake()
	// 文件名与 TestRenderEveryTool 的空白页区分开，否则会被后跑的用例覆盖。
	renderTools(t, feature, "tools-snowflake-filled.png", "雪花 ID", "数据中心", "机器号 5")
}

// TestRenderUUIDNoHyphens 截 UUID 页的「不带横线」形式。
func TestRenderUUIDNoHyphens(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolUUID
	feature.uuid.noHyphens = true
	feature.generateUUIDs(5)
	renderTools(t, feature, "tools-uuid-no-hyphens.png", "UUID 生成", "不带横线")
}

// TestRenderCurlResponse 截 cURL 工具的结果页：状态行、响应头与美化后的 JSON。
func TestRenderCurlResponse(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolCurl
	feature.curl.urlText = "https://api.example.com/users"
	feature.curl.method = "POST"
	feature.curl.headersText = "Content-Type: application/json"
	feature.curl.bodyText = `{"name":"张三"}`
	feature.curl.resp = &curlResult{
		Status:     200,
		StatusText: "OK",
		Headers: []curlHeader{
			{"Content-Type", "application/json"},
			{"Server", "nginx"},
		},
		RawBody:   `{"ok":true,"items":[1,2,3],"name":"张三"}`,
		ElapsedMS: 128,
		Size:      4096,
	}
	feature.curl.pretty = true
	feature.syncCurlResponseText()
	// 文件名与 TestRenderEveryTool 的空白页区分开。
	renderTools(t, feature, "tools-curl-response.png", "200 OK", "128 ms", "美化 JSON")
}

// TestRenderCurlHistory 截历史 tab。
func TestRenderCurlHistory(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolCurl
	feature.curl.loaded = true
	feature.curl.tab = curlTabHistory
	now := time.Now()
	feature.curl.history = []curlHistoryEntry{
		{AtUnixMS: now.UnixMilli(), Method: "POST", URL: "https://api.example.com/users", Status: 200, ElapsedMS: 128, Command: "curl -X POST https://api.example.com/users"},
		{AtUnixMS: now.Add(-time.Minute).UnixMilli(), Method: "GET", URL: "https://api.example.com/health", Status: 204, ElapsedMS: 12, Command: "curl https://api.example.com/health"},
		{AtUnixMS: now.Add(-2 * time.Minute).UnixMilli(), Method: "GET", URL: "http://127.0.0.1:9/", Err: "connection refused", Command: "curl http://127.0.0.1:9/"},
	}
	renderTools(t, feature, "tools-curl-history.png", "历史", "清空历史", "api.example.com")
}

// TestRenderPortCheck 截端口检测的结果表。
func TestRenderPortCheck(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolPort
	feature.pc.loaded = true
	feature.pc.total = 6
	feature.pc.done = 6
	feature.pc.elapsed = 421
	feature.pc.rows = []portProbeResult{
		{Port: 22, Status: portStatusOpen, LatencyMS: 18, Banner: "SSH-2.0-OpenSSH_9.6"},
		{Port: 80, Status: portStatusOpen, LatencyMS: 4, Banner: "HTTP/1.1 301 Moved"},
		{Port: 443, Status: portStatusOpen, LatencyMS: 12},
		{Port: 3306, Status: portStatusClosed, LatencyMS: 2},
		{Port: 6379, Status: portStatusTimeout, LatencyMS: 3000},
		{Port: 8080, Status: portStatusError, LatencyMS: 9, Detail: "no route to host"},
	}
	feature.pc.open = countOpen(feature.pc.rows)
	renderTools(t, feature, "tools-portcheck-result.png", "开放", "6379", "SSH")
}

// TestRenderJSONTree 截 JSON 的左右分栏：左边输入、右边对象树 + 分析统计。
func TestRenderJSONTree(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolJSON
	feature.json.input = `{
  "name": "DevBox",
  "version": "0.1.4",
  "tags": ["go", "viva", "native"],
  "build": {
    "target": "windows",
    "debug": false,
    "ratio": 1.0,
    "count": 12
  },
  "extra": null
}`
	renderTools(t, feature, "tools-json-tree.png", "根", "节点", "字符串", "对象")
}

// TestRenderJSONSearch 截 JSON 树搜索态：只剩命中分支，匹配条数在搜索框右侧。
func TestRenderJSONSearch(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolJSON
	feature.json.input = `{
  "name": "DevBox",
  "build": {
    "target": "windows",
    "debug": false
  },
  "targets": ["windows", "linux"],
  "extra": null
}`
	feature.json.query = "target"
	renderTools(t, feature, "tools-json-search.png", "匹配", "target", "windows")
}

// TestJSONMenuItemsAct 右键树行 → 菜单里有复制三项与增删，且「新增键」真的改到左侧。
func TestJSONMenuItemsAct(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolJSON
	feature.json.input = `{
  "name": "DevBox",
  "build": {
    "target": "windows",
    "debug": false
  }
}`
	session := openToolsSessionHeight(t, feature, 660)

	// 键名输入框按深度优先排：name、build、target…；第 2 个是 build（对象）。
	var target gfx.Rect
	found := 0
	for _, node := range session.Access() {
		if node.Label == i18n.T("tools.json.keyName") {
			found++
			if found == 2 {
				target = node.Bounds
				break
			}
		}
	}
	if found < 2 {
		t.Fatalf("没找到 build 的键名输入框（找到 %d 个）", found)
	}
	if err := session.RightClick(target.X+target.Width/2, target.Y+target.Height/2); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"复制键", "复制值", "复制路径", "新增键", "删除"} {
		if !session.HasText(want) {
			t.Errorf("菜单里缺少 %q", want)
		}
	}
	// 截图留给人看菜单的样子（图标、分隔线、危险色）。
	writeToolsShot(t, session, "tools-json-menu.png")

	if err := session.ClickLabel("新增键"); err != nil {
		t.Fatalf("点不到「新增键」: %v", err)
	}
	if err := session.Wait(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(feature.json.input, `"newKey": null`) {
		t.Errorf("点「新增键」没有插入成员，左侧现在是:\n%s", feature.json.input)
	}
	if !strings.Contains(feature.json.input, `"debug": false`) {
		t.Errorf("新增不该动别的成员:\n%s", feature.json.input)
	}
}

// TestRenderHex 截 Hex 查看页：文件信息条、三栏转储与字节详情。
func TestRenderHex(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolHex
	feature.hex.mode = hexModeFile
	feature.hex.path = `C:\Users\xuux\Pictures\tZJQpuzPgNQebb25d898736cb6dafcd944c6eefce190.jpg`
	feature.hex.fileData = hexSampleJPEG()
	feature.hex.fileSize = 1245632
	feature.hex.truncated = true
	feature.hex.modTime = time.Date(2026, 12, 15, 10, 24, 0, 0, time.Local)
	feature.hex.selectedByte = 0x33
	feature.hex.query = "Ducky"
	feature.hex.searchDirty = true
	renderToolsSize(t, feature, "tools-hex.png", 900,
		"Hex 查看", "JPG", "偏移", "十六进制", "ASCII", "字节详情", "0x68", "十进制 104", "读取全部")
}

// TestRenderHexLight 用设计稿同款薄荷浅色主题截一张，核对令牌与对比度。
func TestRenderHexLight(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolHex
	feature.hex.mode = hexModeFile
	feature.hex.path = `C:\Users\xuux\Pictures\tZJQpuzPgNQebb25d898736cb6dafcd944c6eefce190.jpg`
	feature.hex.fileData = hexSampleJPEG()
	feature.hex.fileSize = 1245632
	feature.hex.truncated = true
	feature.hex.modTime = time.Date(2026, 12, 15, 10, 24, 0, 0, time.Local)
	feature.hex.selectedByte = 0x33
	feature.hex.query = "Ducky"
	feature.hex.searchDirty = true
	session := openToolPage(t, feature, kit.ThemeMint, false, 1040, 900)
	if err := session.Wait(350 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Hex 查看", "字节详情", "0x68"} {
		if !session.HasText(want) {
			t.Errorf("浅色截图里缺少 %q", want)
		}
	}
	writeToolsShot(t, session, "tools-hex-light.png")
}

// TestRenderHexEmpty 截空态：选择文件/拖拽引导。
func TestRenderHexEmpty(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolHex
	renderToolsSize(t, feature, "tools-hex-empty.png", 760,
		"选择文件开始查看", "支持任意文件，读取前 64 KB")
}

// hexSampleJPEG 是一段带 JPEG 头与 XMP 片段的样本，用于截图与详情演示。
func hexSampleJPEG() []byte {
	var out []byte
	for i := 0; i < 12; i++ {
		out = append(out, hexSampleRows[i%len(hexSampleRows)]...)
	}
	return out
}

var hexSampleRows = [][]byte{
	{0xff, 0xd8, 0xff, 0xe1, 0x00, 0x18, 0x45, 0x78, 0x69, 0x66, 0x00, 0x00, 0x49, 0x49, 0x2a, 0x00},
	{0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0xec, 0x00, 0x11},
	{0x44, 0x75, 0x63, 0x6b, 0x79, 0x00, 0x01, 0x00, 0x04, 0x00, 0x00, 0x00, 0x32, 0x00, 0x00, 0xff},
	{0xe1, 0x03, 0x1a, 0x68, 0x74, 0x74, 0x70, 0x3a, 0x2f, 0x2f, 0x6e, 0x73, 0x2e, 0x61, 0x64, 0x6f},
	{0x62, 0x65, 0x2e, 0x63, 0x6f, 0x6d, 0x2f, 0x78, 0x61, 0x70, 0x2f, 0x31, 0x2e, 0x30, 0x2f, 0x00},
}

// TestRenderHexGen 截 Hex 生成页：位数输入、快捷位数、生成结果。
func TestRenderHexGen(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolHexGen
	feature.generateHex(16, nil, 2)
	feature.hexgen.convInput = "3735928559"
	feature.hexgen.prefix = true
	// 位数 16 + 0x：转换结果会补零成 0x0000deadbeef，正好演示「指定位数」。
	renderTools(t, feature, "tools-hexgen.png", "位数", "快捷", "8 字节", "数值转换", "0x00000000deadbeef")
}

// TestRenderEveryTool 逐页渲染一遍：任何一页的声明错误都会在这里 panic。
func TestRenderEveryTool(t *testing.T) {
	for _, tool := range toolCatalog {
		t.Run(string(tool.id), func(t *testing.T) {
			i18n, err := kit.NewI18n(kit.LangZH)
			if err != nil {
				t.Fatal(err)
			}
			feature := New(Deps{I18n: i18n})
			feature.active = tool.id
			if tool.id == toolADB {
				// 截图不触发真实的 adb 调用，固定成一台已连接设备。
				feature.adb.loaded = true
				feature.adb.adbPath = "adb"
				feature.adb.devices = []adbDevice{{Serial: "emulator-5554", State: "device", Model: "Pixel 7"}}
				feature.adb.device = "emulator-5554"
				feature.adb.checkScanned = true
				feature.adb.checkDevice = "emulator-5554"
			}
			renderTools(t, feature, "tools-"+string(tool.id)+".png")
		})
	}
}

// writeToolsShot 把当前帧写到 build/ 下。
func writeToolsShot(t *testing.T, session *headless.Session, name string) {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := session.Image()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
}

// openToolsSessionHeight 打开一页工具箱的同款无头会话（1040 宽、指定高）。
func openToolsSessionHeight(t *testing.T, feature *Feature, height int) *headless.Session {
	t.Helper()
	session := openToolPage(t, feature, kit.ThemeDeepSeek, true, 1040, height)
	if err := session.Wait(350 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	return session
}

// renderTools 打开无头窗口、等待绘制、检查文案并写出截图。
func renderTools(t *testing.T, feature *Feature, name string, wants ...string) {
	t.Helper()
	renderToolsSize(t, feature, name, 660, wants...)
}

// renderToolsSize 与 renderTools 相同，只是窗口高度可调（首页要装下全部分组）。
func renderToolsSize(t *testing.T, feature *Feature, name string, height int, wants ...string) {
	t.Helper()

	session := openToolsSessionHeight(t, feature, height)
	for _, want := range wants {
		if !session.HasText(want) {
			t.Errorf("截图里缺少文案 %q", want)
		}
	}
	writeToolsShot(t, session, name)
}

// TestRenderToolSearch 检查最小宽度的英文文本、筛选与空结果页。
func TestRenderToolSearch(t *testing.T) {
	f := newTestFeature(t)
	f.deps.I18n.SetLang(kit.LangEN)
	session := openToolPage(t, f, kit.ThemeMint, false, 690, 520)
	writeToolsShot(t, session, "tools-compact.png")
	if err := session.ClickLabel("Search tools and descriptions"); err != nil {
		t.Fatal(err)
	}
	if err := session.Type("Base64"); err != nil {
		t.Fatal(err)
	}
	writeToolsShot(t, session, "tools-filter.png")
	if err := session.Type("-missing"); err != nil {
		t.Fatal(err)
	}
	writeToolsShot(t, session, "tools-missing.png")
}

// TestRenderSymCrypto 截对称加密/解密页：算法列表、参数区与加解密结果都在。
func TestRenderSymCrypto(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolSym
	feature.sym.algo = symAES
	feature.sym.key = "0123456789abcdef"
	feature.sym.iv = "0123456789abcdef"
	feature.sym.mode = symModeCBC
	feature.sym.input = "Hello, DevBox! 你好"
	feature.runSym(true)
	renderToolsSize(t, feature, "tools-sym.png", 760,
		"对称加密/解密", "AES", "Triple DES", "摩斯密码", "凯撒密码", "Hello, DevBox! 你好")
}

// TestRenderPQC 截 PQC 加密/解密页：算法列表、套件说明与生成出的公私钥都在。
func TestRenderPQC(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolPQC
	feature.runPQCKeygen()
	renderToolsSize(t, feature, "tools-pqc.png", 760,
		"PQC 加密/解密", "ML-KEM-768+X25519", "公钥（封装密钥）", "私钥（解封装密钥）", "HKDF-SHA256")

	// 加密标签：公钥带入、填明文并加密，结果区显示密文。
	feature.pqc.tab = 1
	feature.pqc.pubKey = feature.pqc.genPub
	feature.pqc.plain = "Hello, DevBox! 你好"
	feature.runPQCEncrypt()
	renderToolsSize(t, feature, "tools-pqc-encrypt.png", 760,
		"PQC 加密/解密", "上下文 info", "公钥", "明文", "密文")
}

// TestRenderAsymCrypto 截非对称加密/解密页（SM2 生成密钥）。
func TestRenderAsymCrypto(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolRSA
	feature.asym.algo = asymSM2
	feature.runSM2Keygen()
	renderToolsSize(t, feature, "tools-asym-sm2.png", 760,
		"非对称加密/解密", "RSA", "SM2", "私钥（PKCS#8）", "公钥（PKIX）")
}

// TestRenderAsymSM2Sign 截非对称页的 SM2 签名标签与验签结果。
func TestRenderAsymSM2Sign(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})
	feature.active = toolRSA
	feature.asym.algo = asymSM2
	feature.asym.tab = 3
	priv, pub, err := generateSM2Key()
	if err != nil {
		t.Fatal(err)
	}
	feature.asym.sm2.privPEM, feature.asym.sm2.pubPEM = priv, pub
	feature.asym.sm2.signPrivKey = priv
	feature.asym.sm2.signMsg = "Hello, DevBox!"
	feature.runSM2Sign()
	renderToolsSize(t, feature, "tools-asym-sm2-sign.png", 760,
		"非对称加密/解密", "SM2", "签名", "验签", "用户 ID", "消息")

	feature.asym.tab = 4
	feature.asym.sm2.verifyPubKey = pub
	feature.asym.sm2.verifyMsg = "Hello, DevBox!"
	feature.asym.sm2.verifySig = feature.asym.sm2.signature
	feature.runSM2Verify()
	renderToolsSize(t, feature, "tools-asym-sm2-verify.png", 760,
		"验签", "验签通过", "公钥 PEM", "消息", "签名")
}

// TestRenderSSL 截 SSL 证书四个工具页的结果态：解析示例、检测结果、生成结果、PFX 转换结果。
func TestRenderSSL(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}

	// 解析页：示例证书明细。
	extract := New(Deps{I18n: i18n})
	extract.active = toolSSLExtract
	extract.fillSSLExample()
	renderToolsSize(t, extract, "tools-sslextract-result.png", 900,
		"SSL 证书解析", "共解析到 1 张证书", "example.com", "DevBox Demo", "SHA-256 指纹")

	// 检测页：用示例证书构造一份「有效且受信任」的结果。
	check := New(Deps{I18n: i18n})
	check.active = toolSSLCheck
	check.sslcheck.host = "example.com"
	certs, _, _ := parseCertificatePEMs(sampleCertPEM, i18n)
	check.applySSLCheck(0, &sslCheckResult{
		Host: "example.com", Port: "443", RemoteAddr: "93.184.216.34:443",
		TLSVersion: "TLS 1.3", Cipher: "TLS_AES_256_GCM_SHA384",
		Chain: certs, Status: sslCertValid, Days: 1080,
		HostMatch: true, Verified: true, CheckedAt: time.Now(),
	}, nil)
	renderToolsSize(t, check, "tools-sslcheck-result.png", 900,
		"SSL 证书检测", "证书有效", "受系统信任", "证书链（1 张）", "证书 #1")

	// 生成页：生成一张 PKCS12 自签证书并展示结果。
	gen := New(Deps{I18n: i18n})
	gen.active = toolSSLGen
	gen.sslGenLoadDefaults()
	gen.sslgen.host = "localhost"
	in, err := gen.sslgen.input(i18n)
	if err != nil {
		t.Fatal(err)
	}
	out, err := generateSelfSigned(in)
	if err != nil {
		t.Fatal(err)
	}
	gen.applySSLGen(gen.sslgen.gen, out, nil)
	renderToolsSize(t, gen, "tools-sslgen-result.png", 900,
		"SSL 证书生成", "生成 SSL 证书", "已生成 PKCS12 容器", "保存 .pfx", "证书 (PEM)")

	// Pfx To PEM：用生成页同一份数据转出三段 PEM。
	pfx := New(Deps{I18n: i18n})
	pfx.active = toolPfxToPem
	pfx.pfx.path = "D://certs//ssl-demo.pfx"
	pfx.pfx.password = "12345678"
	res, err := convertPFX(out.PFX, pfx.pfx.password, i18n)
	if err != nil {
		t.Fatal(err)
	}
	pfx.pfx.certPEM, pfx.pfx.keyPEM, pfx.pfx.pubPEM = res.certPEM, res.keyPEM, res.pubPEM
	renderToolsSize(t, pfx, "tools-pfxtopem-result.png", 900,
		"Pfx To PEM", "证书 (PEM)", "私钥 (PEM)", "公钥 (PEM)")
}
