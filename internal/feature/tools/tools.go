package tools

import (
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"

	"github.com/xucux/devbox/internal/kit"
)

// intLabel 是 []int 选项的标签：Select 只对字符串能省略标签函数。
func intLabel(v int) string { return strconv.Itoa(v) }

// toolID 是工具的稳定标识；空串表示卡片首页。
type toolID string

const (
	toolHome     toolID = ""
	toolEncoding toolID = "encoding"
	toolHex      toolID = "hex"
	toolHexGen   toolID = "hexgen"
	toolCalc     toolID = "calc"
	toolJSON     toolID = "json"
	toolYAML     toolID = "yaml"
	toolBase     toolID = "baseconv"
	toolUUID     toolID = "uuid"
	toolSnow     toolID = "snowflake"
	toolJWT      toolID = "jwt"
	toolSym      toolID = "sym"
	toolRSA      toolID = "rsa"
	toolPQC      toolID = "pqc"
	toolImage    toolID = "image"
	toolQR       toolID = "qr"
	toolCron     toolID = "cron"
	toolPassword toolID = "password"
	toolImgEdit  toolID = "imgedit"
	toolColor    toolID = "color"
	toolRegex    toolID = "regex"
	toolADB      toolID = "adb"
	toolCurl     toolID = "curl"
	toolPort     toolID = "portcheck"
	toolSubnet   toolID = "subnet"
	// SSL 证书分组：检测、解析、PFX 转 PEM、自签证书生成。
	toolSSLCheck   toolID = "sslcheck"
	toolSSLExtract toolID = "sslextract"
	toolPfxToPem   toolID = "pfxtopem"
	toolSSLGen     toolID = "sslgen"
	// toolManual 是跳转入口：点击进入独立的速查手册页（feature/manual），不在工具箱内部渲染。
	toolManual toolID = "manual"
)

// toolRoutes 把「入口型工具」映射到它要跳转的页面 ID（由装配层注入 shell.Navigate）。
// 手册仍是独立 feature（收藏、数据目录覆盖、备份清单都不变），工具箱只给一张卡片。
var toolRoutes = map[toolID]string{
	toolManual: "manual",
}

// 卡片分组，顺序即展示顺序。
const (
	groupEncode = iota
	groupSecurity
	groupSSL
	groupDevice
	groupNet
	groupOther
	groupCount
)

// toolInfo 是注册表里的一项：卡片和详情页标题都由它生成。
type toolInfo struct {
	id       toolID
	titleKey string
	descKey  string
	icon     gfx.Icon
	group    int
}

// toolCatalog 是全部工具。新增工具只改这张表 + 对应的视图函数。
var toolCatalog = []toolInfo{
	{toolEncoding, "tools.tool.encoding", "tools.tool.encoding.desc", kit.IconToolEncode, groupEncode},
	{toolHex, "tools.tool.hex", "tools.tool.hex.desc", kit.IconToolHex, groupEncode},
	{toolJSON, "tools.tool.json", "tools.tool.json.desc", kit.IconToolJSON, groupEncode},
	{toolYAML, "tools.tool.yaml", "tools.tool.yaml.desc", kit.IconToolYAML, groupEncode},
	{toolRegex, "tools.tool.regex", "tools.tool.regex.desc", kit.IconToolRegex, groupEncode},

	{toolUUID, "tools.tool.uuid", "tools.tool.uuid.desc", kit.IconToolUUID, groupSecurity},
	{toolHexGen, "tools.tool.hexgen", "tools.tool.hexgen.desc", kit.IconToolHexGen, groupSecurity},
	{toolSnow, "tools.tool.snowflake", "tools.tool.snowflake.desc", kit.IconToolSnowflake, groupSecurity},
	{toolJWT, "tools.tool.jwt", "tools.tool.jwt.desc", kit.IconToolKey, groupSecurity},
	{toolSym, "tools.tool.sym", "tools.tool.sym.desc", kit.IconToolLock, groupSecurity},
	{toolRSA, "tools.tool.rsa", "tools.tool.rsa.desc", kit.IconToolShield, groupSecurity},
	{toolPQC, "tools.tool.pqc", "tools.tool.pqc.desc", kit.IconToolQuantum, groupSecurity},
	{toolQR, "tools.tool.qr", "tools.tool.qr.desc", kit.IconToolQR, groupSecurity},
	{toolPassword, "tools.tool.password", "tools.tool.password.desc", kit.IconToolPassword, groupSecurity},

	{toolSSLCheck, "tools.tool.sslcheck", "tools.tool.sslcheck.desc", kit.IconToolSSLCheck, groupSSL},
	{toolSSLExtract, "tools.tool.sslextract", "tools.tool.sslextract.desc", kit.IconToolSSLExtract, groupSSL},
	{toolPfxToPem, "tools.tool.pfxtopem", "tools.tool.pfxtopem.desc", kit.IconToolPfxToPem, groupSSL},
	{toolSSLGen, "tools.tool.sslgen", "tools.tool.sslgen.desc", kit.IconToolSSLGen, groupSSL},

	{toolADB, "tools.tool.adb", "tools.tool.adb.desc", kit.IconToolADB, groupDevice},

	{toolCurl, "tools.tool.curl", "tools.tool.curl.desc", kit.IconToolCurl, groupNet},
	{toolPort, "tools.tool.portcheck", "tools.tool.portcheck.desc", kit.IconToolPort, groupNet},
	{toolSubnet, "tools.tool.subnet", "tools.tool.subnet.desc", kit.IconToolSubnet, groupNet},

	{toolManual, "nav.manual", "tools.tool.manual.desc", kit.IconNavManual, groupOther},
	{toolCalc, "tools.tool.calc", "tools.tool.calc.desc", kit.IconToolCalc, groupOther},
	{toolBase, "tools.tool.baseconv", "tools.tool.baseconv.desc", kit.IconNavNet, groupOther},
	{toolImage, "tools.tool.image", "tools.tool.image.desc", kit.IconToolImage, groupOther},
	{toolImgEdit, "tools.tool.imgedit", "tools.tool.imgedit.desc", kit.IconToolImageEdit, groupOther},
	{toolCron, "tools.tool.cron", "tools.tool.cron.desc", kit.IconToolCron, groupOther},
	{toolColor, "tools.tool.color", "tools.tool.color.desc", kit.IconToolPalette, groupOther},
}

// groupTitleKey 返回分组的标题 i18n 键。
func groupTitleKey(group int) string {
	switch group {
	case groupEncode:
		return "tools.group.encode"
	case groupSecurity:
		return "tools.group.security"
	case groupSSL:
		return "tools.group.ssl"
	case groupDevice:
		return "tools.group.device"
	case groupNet:
		return "tools.group.network"
	default:
		return "tools.group.other"
	}
}

// toolByID 查找工具；未知标识回落到首页。
func toolByID(id toolID) toolInfo {
	for _, t := range toolCatalog {
		if t.id == id {
			return t
		}
	}
	return toolInfo{id: toolHome}
}

// matchingTools 按原分组返回目录索引。搜索范围只含界面上的工具信息与稳定 ID，
// 例如中文环境也可以搜 regex；不会读取工具中的输入、历史或联网查询。
func (f *Feature) matchingTools() (groups [groupCount][]int, count int) {
	query := strings.ToLower(strings.TrimSpace(f.query))
	i18n := f.deps.I18n
	for idx, tool := range toolCatalog {
		if query != "" && !strings.Contains(string(tool.id), query) &&
			!strings.Contains(strings.ToLower(i18n.T(tool.titleKey)), query) &&
			!strings.Contains(strings.ToLower(i18n.T(tool.descKey)), query) &&
			!strings.Contains(strings.ToLower(i18n.T(groupTitleKey(tool.group))), query) {
			continue
		}
		groups[tool.group] = append(groups[tool.group], idx)
		count++
	}
	return groups, count
}
