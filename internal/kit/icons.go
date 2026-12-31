package kit

import "github.com/vivaui/viva/gfx"

// 图标集：24 视框、2 线宽、圆头圆角，风格对齐 Lucide。
//
// 全部是手写的 gfx.Icon 值（不引依赖、不需要 SVG 编译器）：坐标直接写在代码里，
// 改一个图标就是改几行数字。新增图标先照着已有的写，线段端点落在 3~21 之间。
//
// 约定：导出的变量以 Icon 开头，按用途命名（IconNavNotes、IconActionCopy）。

// icon 把一组路径指令包成图标。
func icon(commands ...gfx.PathCommand) gfx.Icon {
	return gfx.Icon{
		ViewBox:  24,
		Stroke:   2,
		Cap:      gfx.CapRound,
		Join:     gfx.JoinRound,
		Commands: commands,
	}
}

// line 是一条直线段。
func line(x1, y1, x2, y2 float32) []gfx.PathCommand {
	return []gfx.PathCommand{gfx.MoveTo(x1, y1), gfx.LineTo(x2, y2)}
}

// poly 是折线；closed 为真时首尾闭合。
func poly(closed bool, points ...float32) []gfx.PathCommand {
	out := make([]gfx.PathCommand, 0, len(points)/2+1)
	for i := 0; i+1 < len(points); i += 2 {
		if i == 0 {
			out = append(out, gfx.MoveTo(points[i], points[i+1]))
			continue
		}
		out = append(out, gfx.LineTo(points[i], points[i+1]))
	}
	if closed {
		out = append(out, gfx.ClosePath())
	}
	return out
}

// circle 用四段三次曲线逼近圆（k = 0.5523）。
func circle(cx, cy, r float32) []gfx.PathCommand {
	k := r * 0.5523
	return []gfx.PathCommand{
		gfx.MoveTo(cx, cy-r),
		gfx.CubicTo(cx+k, cy-r, cx+r, cy-k, cx+r, cy),
		gfx.CubicTo(cx+r, cy+k, cx+k, cy+r, cx, cy+r),
		gfx.CubicTo(cx-k, cy+r, cx-r, cy+k, cx-r, cy),
		gfx.CubicTo(cx-r, cy-k, cx-k, cy-r, cx, cy-r),
	}
}

// ellipse 用四段三次曲线逼近轴对齐椭圆（k = 0.5523）。
func ellipse(cx, cy, rx, ry float32) []gfx.PathCommand {
	kx, ky := rx*0.5523, ry*0.5523
	return []gfx.PathCommand{
		gfx.MoveTo(cx, cy-ry),
		gfx.CubicTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy),
		gfx.CubicTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry),
		gfx.CubicTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy),
		gfx.CubicTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry),
	}
}

// join 把多段路径拼成一条指令序列。
func join(parts ...[]gfx.PathCommand) []gfx.PathCommand {
	var out []gfx.PathCommand
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

// 侧栏导航。
var (
	// IconNavNotes 笔记：一张带三行字的纸。
	IconNavNotes = icon(join(
		poly(true, 6, 3, 18, 3, 18, 21, 6, 21),
		line(9, 8, 15, 8), line(9, 12, 15, 12), line(9, 16, 13, 16),
	)...)
	// IconNavSticky 便签：右下角折起的方纸。
	IconNavSticky = icon(join(
		poly(true, 4, 4, 20, 4, 20, 14, 14, 20, 4, 20),
		poly(false, 14, 20, 14, 14, 20, 14),
	)...)
	// IconNavClipboard 剪贴板：板子 + 顶部夹子。
	IconNavClipboard = icon(join(
		poly(false, 6, 5, 6, 21, 18, 21, 18, 5),
		poly(true, 9, 3, 15, 3, 15, 7, 9, 7),
	)...)
	// IconNavProcess 进程：一条起伏的负载曲线。
	IconNavProcess = icon(poly(false, 3, 12, 7, 12, 10, 5, 14, 19, 17, 12, 21, 12)...)
	// IconNavNet 端口与路由：地球。
	IconNavNet = icon(join(
		circle(12, 12, 9),
		line(3, 12, 21, 12),
		[]gfx.PathCommand{gfx.MoveTo(12, 3), gfx.QuadTo(16.5, 12, 12, 21)},
		[]gfx.PathCommand{gfx.MoveTo(12, 3), gfx.QuadTo(7.5, 12, 12, 21)},
	)...)
	// IconNavMCP MCP 测试台：两脚插头（引脚 + 插头体 + 线）。
	IconNavMCP = icon(join(
		line(9, 3, 9, 7), line(15, 3, 15, 7),
		poly(true, 5, 7, 19, 7, 19, 13, 16, 16, 8, 16, 5, 13),
		line(12, 16, 12, 21),
	)...)

	// IconNavLanChat 局域网聊天：中心节点 + 两层广播波。
	IconNavLanChat = icon(join(
		circle(12, 12, 2),
		[]gfx.PathCommand{gfx.MoveTo(8.5, 8.5), gfx.QuadTo(5.5, 12, 8.5, 15.5)},
		[]gfx.PathCommand{gfx.MoveTo(15.5, 8.5), gfx.QuadTo(18.5, 12, 15.5, 15.5)},
		[]gfx.PathCommand{gfx.MoveTo(6, 6), gfx.QuadTo(2.5, 12, 6, 18)},
		[]gfx.PathCommand{gfx.MoveTo(18, 6), gfx.QuadTo(21.5, 12, 18, 18)},
	)...)
	// IconToolADB 安卓设备：手机外框 + 底部导航键。
	IconToolADB = icon(join(
		poly(false, 7, 3, 17, 3, 17, 21, 7, 21, 7, 3),
		line(10, 18, 14, 18),
		line(11, 6, 13, 6),
	)...)
	// IconNavEnv 环境变量：终端窗口。
	IconNavEnv = icon(join(
		poly(true, 4, 5, 20, 5, 20, 19, 4, 19),
		poly(false, 7, 9, 10, 12, 7, 15),
		line(12, 16, 17, 16),
	)...)
	// IconNavPower 定时关机：时钟。
	IconNavPower = icon(join(
		circle(12, 12, 9),
		poly(false, 12, 7, 12, 12, 15.5, 14),
	)...)
	// IconNavGit Git 与 SSH：分支。
	IconNavGit = icon(join(
		circle(6, 6, 2.5), circle(6, 18, 2.5), circle(18, 8, 2.5),
		line(6, 8.5, 6, 15.5),
		[]gfx.PathCommand{gfx.MoveTo(18, 10.5), gfx.CubicTo(18, 14, 6, 12, 6, 15.5)},
	)...)
	// IconNavManual 速查手册：摊开的书。
	IconNavManual = icon(join(
		[]gfx.PathCommand{
			gfx.MoveTo(12, 6),
			gfx.CubicTo(10, 4.5, 7, 4.5, 4, 5), gfx.LineTo(4, 19),
			gfx.CubicTo(7, 18.5, 10, 18.5, 12, 20),
			gfx.CubicTo(14, 18.5, 17, 18.5, 20, 19), gfx.LineTo(20, 5),
			gfx.CubicTo(17, 4.5, 14, 4.5, 12, 6),
			gfx.ClosePath(),
		},
		line(12, 6, 12, 20),
	)...)
	// IconNavProxy 抓包代理：上下两条反向箭头（请求出去、响应回来）。
	IconNavProxy = icon(join(
		line(4, 8, 20, 8), poly(false, 16, 4, 20, 8, 16, 12),
		line(20, 16, 4, 16), poly(false, 8, 12, 4, 16, 8, 20),
	)...)
	// IconNavAIChat AI 助手：对话气泡。
	IconNavAIChat = icon(poly(true, 4, 5, 20, 5, 20, 16, 9, 16, 5, 20, 5, 16, 4, 16)...)
	// IconNavTranslate 翻译：左上一条横线 + A 形，右下一个小 A（Lucide languages 的手写版）。
	// 两段形状都比「一个字母」更能在 14px 下读出「两种语言互换」。
	IconNavTranslate = icon(join(
		line(3, 5, 14, 5),
		line(7, 3, 8, 3),
		poly(false, 5, 8, 11, 14),
		poly(false, 4, 14, 10, 8, 12, 5),
		line(14, 18, 20, 18),
		poly(false, 21, 21, 17, 12, 13, 21),
	)...)
	// IconNavTools 工具箱：四宫格。
	IconNavTools = icon(join(
		poly(true, 4, 4, 11, 4, 11, 11, 4, 11),
		poly(true, 13, 4, 20, 4, 20, 11, 13, 11),
		poly(true, 4, 13, 11, 13, 11, 20, 4, 20),
		poly(true, 13, 13, 20, 13, 20, 20, 13, 20),
	)...)
	// IconNavRecommend 推荐软件：五角星。
	IconNavRecommend = icon(poly(true,
		12, 3, 14.9, 9.3, 21.5, 10, 16.5, 14.4, 17.9, 21,
		12, 17.6, 6.1, 21, 7.5, 14.4, 2.5, 10, 9.1, 9.3,
	)...)
	// IconNavBackup 备份：归档箱。
	IconNavBackup = icon(join(
		poly(true, 3, 5, 21, 5, 21, 9, 3, 9),
		poly(false, 5, 9, 5, 20, 19, 20, 19, 9),
		line(10, 13, 14, 13),
	)...)
	// IconNavSettings 设置：三条带滑块的横线。
	IconNavSettings = icon(join(
		line(4, 7, 20, 7), line(4, 12, 20, 12), line(4, 17, 20, 17),
		line(9, 4.5, 9, 9.5), line(15, 9.5, 15, 14.5), line(10, 14.5, 10, 19.5),
	)...)
)

// 行内动作。
var (
	// IconActionPreview 预览：眼睛。
	IconActionPreview = icon(join(
		[]gfx.PathCommand{
			gfx.MoveTo(2.5, 12),
			gfx.CubicTo(5, 7.5, 9, 6, 12, 6),
			gfx.CubicTo(15, 6, 19, 7.5, 21.5, 12),
			gfx.CubicTo(19, 16.5, 15, 18, 12, 18),
			gfx.CubicTo(9, 18, 5, 16.5, 2.5, 12),
			gfx.ClosePath(),
		},
		circle(12, 12, 2.5),
	)...)
	// IconActionCopy 复制：两张叠着的纸。
	IconActionCopy = icon(join(
		poly(true, 9, 9, 20, 9, 20, 20, 9, 20),
		poly(false, 5, 15, 4, 15, 4, 4, 15, 4, 15, 5),
	)...)
	// IconActionInsert 带入：向右的箭头。
	IconActionInsert = icon(join(
		line(4, 12, 20, 12),
		poly(false, 14, 6, 20, 12, 14, 18),
	)...)
	// IconActionSwap 设为源：上下两条反向箭头（交换）。
	IconActionSwap = icon(join(
		line(4, 8, 20, 8),
		poly(false, 16, 4, 20, 8, 16, 12),
		line(20, 16, 4, 16),
		poly(false, 8, 12, 4, 16, 8, 20),
	)...)
	// IconActionPin 置顶：图钉。
	IconActionPin = icon(join(
		line(12, 14, 12, 21),
		poly(true, 8, 3, 16, 3, 16, 7, 19, 11, 5, 11, 8, 7),
	)...)
	// IconActionDelete 删除：垃圾桶。
	IconActionDelete = icon(join(
		line(4, 7, 20, 7),
		poly(false, 6, 7, 6, 20, 18, 20, 18, 7),
		poly(false, 9, 7, 9, 4, 15, 4, 15, 7),
	)...)
	// IconActionUp 上移：向上的折角。
	IconActionUp = icon(poly(false, 5, 15, 12, 8, 19, 15)...)
	// IconActionDown 下移：向下的折角。
	IconActionDown = icon(poly(false, 5, 9, 12, 16, 19, 9)...)
	// IconActionSmile 表情：笑脸。
	IconActionSmile = icon(join(
		circle(12, 12, 9),
		[]gfx.PathCommand{gfx.MoveTo(8.5, 10), gfx.QuadTo(9.5, 9, 10.5, 10)},
		[]gfx.PathCommand{gfx.MoveTo(13.5, 10), gfx.QuadTo(14.5, 9, 15.5, 10)},
		[]gfx.PathCommand{gfx.MoveTo(8, 14), gfx.QuadTo(12, 17.5, 16, 14)},
	)...)
	// IconActionFile 文件：带折角的纸。
	IconActionFile = icon(join(
		poly(true, 6, 3, 14, 3, 18, 7, 18, 21, 6, 21),
		poly(false, 14, 3, 14, 7, 18, 7),
	)...)
	// IconActionDice 骰子：圆角方框 + 四个点（点的线段极短，靠圆头线帽成圆）。
	IconActionDice = icon(join(
		[]gfx.PathCommand{
			gfx.MoveTo(8, 4),
			gfx.LineTo(16, 4),
			gfx.CubicTo(18.2, 4, 20, 5.8, 20, 8),
			gfx.LineTo(20, 16),
			gfx.CubicTo(20, 18.2, 18.2, 20, 16, 20),
			gfx.LineTo(8, 20),
			gfx.CubicTo(5.8, 20, 4, 18.2, 4, 16),
			gfx.LineTo(4, 8),
			gfx.CubicTo(4, 5.8, 5.8, 4, 8, 4),
			gfx.ClosePath(),
		},
		line(8.6, 8.6, 8.7, 8.6),
		line(15.3, 8.6, 15.4, 8.6),
		line(8.6, 15.3, 8.7, 15.3),
		line(15.3, 15.3, 15.4, 15.3),
	)...)
	// IconActionImage 图片：画框 + 山与太阳。
	IconActionImage = icon(join(
		poly(true, 3, 5, 21, 5, 21, 19, 3, 19),
		circle(8, 9, 1.5),
		poly(false, 3, 16, 8, 11, 13, 16, 16, 13, 21, 18),
	)...)
	// IconActionPlay 播放：向右的三角。
	IconActionPlay = icon(poly(true, 8, 5, 19, 12, 8, 19)...)
	// IconActionPause 暂停：两根竖条。
	IconActionPause = icon(join(
		line(9, 5, 9, 19), line(15, 5, 15, 19),
	)...)
	// IconActionMusic 音乐：一个带符杠的音符（音频消息图标）。
	IconActionMusic = icon(join(
		poly(false, 9, 18, 9, 5, 21, 3, 21, 16),
		circle(6, 18, 3),
		circle(18, 16, 3),
	)...)
	// IconActionVolume 音量：喇叭 + 两道声波。
	IconActionVolume = icon(join(
		poly(true, 4, 9, 8, 9, 13, 5, 13, 19, 8, 15, 4, 15),
		[]gfx.PathCommand{gfx.MoveTo(16.5, 8.5), gfx.QuadTo(18.5, 12, 16.5, 15.5)},
		[]gfx.PathCommand{gfx.MoveTo(19, 6), gfx.QuadTo(22, 12, 19, 18)},
	)...)
	// IconActionMute 静音：喇叭 + 叉。
	IconActionMute = icon(join(
		poly(true, 4, 9, 8, 9, 13, 5, 13, 19, 8, 15, 4, 15),
		line(16.5, 9, 21.5, 15), line(21.5, 9, 16.5, 15),
	)...)
	// IconActionSend 发送：纸飞机。
	IconActionSend = icon(join(
		poly(false, 3, 11, 21, 3, 13, 21),
		poly(false, 3, 11, 13, 21, 11, 12),
	)...)
	// IconActionFolder 文件夹。
	IconActionFolder = icon(poly(false,
		3, 7, 10, 7, 12, 10, 21, 10, 21, 20, 3, 20, 3, 7)...)
	// IconActionFavorite 收藏：星星。
	IconActionFavorite = icon(poly(true,
		12, 3, 14.9, 9.3, 21.5, 10, 16.5, 14.4, 17.9, 21,
		12, 17.6, 6.1, 21, 7.5, 14.4, 2.5, 10, 9.1, 9.3,
	)...)
	// IconActionCheck 确认：对勾。
	IconActionCheck = icon(poly(false, 4, 12.5, 9.5, 18, 20, 6)...)
	// IconActionClose 关闭：叉。
	// IconActionMore 更多：三个点。
	IconActionMore = icon(join(
		circle(6, 12, 1.6),
		circle(12, 12, 1.6),
		circle(18, 12, 1.6),
	)...)
	IconActionClose = icon(join(
		line(6, 6, 18, 18), line(18, 6, 6, 18),
	)...)
	// IconActionExpand 展开：四角朝外的两个箭头（Lucide maximize-2 的手写版）。
	IconActionExpand = icon(join(
		poly(false, 15, 3, 21, 3, 21, 9),
		line(21, 3, 14, 10),
		poly(false, 9, 21, 3, 21, 3, 15),
		line(3, 21, 10, 14),
	)...)
	// IconActionUpdate 更新：圆圈 + 向下箭头。
	IconActionUpdate = icon(join(
		circle(12, 12, 9),
		line(12, 7, 12, 15),
		poly(false, 8, 11, 12, 15, 16, 11),
	)...)
	// IconActionRefresh 重试：带箭头的圆弧。
	IconActionRefresh = icon(join(
		[]gfx.PathCommand{
			gfx.MoveTo(20, 12),
			gfx.CubicTo(20, 7.6, 16.4, 4, 12, 4),
			gfx.CubicTo(7.6, 4, 4, 7.6, 4, 12),
			gfx.CubicTo(4, 16.4, 7.6, 20, 12, 20),
			gfx.CubicTo(15.1, 20, 17.8, 18.2, 19.1, 15.6),
		},
		poly(false, 16.2, 15.6, 19.1, 15.6, 19.1, 18.5),
	)...)
	// IconActionSearch 搜索：放大镜。
	IconActionSearch = icon(join(
		circle(10.5, 10.5, 6.5),
		line(15.3, 15.3, 20, 20),
	)...)
	// IconActionUserPlus 邀请：加一个人。
	IconActionUserPlus = icon(join(
		circle(9, 8, 3.5),
		[]gfx.PathCommand{gfx.MoveTo(3, 20), gfx.CubicTo(3, 15.6, 5.7, 13.5, 9, 13.5), gfx.CubicTo(12.3, 13.5, 15, 15.6, 15, 20)},
		line(19, 8, 19, 14), line(16, 11, 22, 11),
	)...)
	// IconActionLogout 退出：门 + 向外箭头。
	IconActionLogout = icon(join(
		poly(false, 4, 4, 4, 20, 13, 20, 13, 4, 4, 4),
		line(10, 12, 21, 12),
		poly(false, 17, 8, 21, 12, 17, 16),
	)...)
	// IconActionAnnouncement 群公告。
	IconActionAnnouncement = icon(join(
		poly(true, 3, 9, 8, 9, 19, 4, 19, 18, 8, 14, 3, 14),
		poly(false, 5, 14, 7, 20, 10, 20, 9, 15),
		line(8, 9, 8, 14),
	)...)

	// IconActionUsers 群成员：两个人。
	IconActionUsers = icon(join(
		circle(9, 8, 3),
		[]gfx.PathCommand{gfx.MoveTo(3, 20), gfx.CubicTo(3, 15.8, 5.7, 13.8, 9, 13.8), gfx.CubicTo(12.3, 13.8, 15, 15.8, 15, 20)},
		circle(17, 9, 2.4),
		[]gfx.PathCommand{gfx.MoveTo(15.6, 13.8), gfx.CubicTo(19.3, 13.8, 21.5, 15.8, 21.5, 19.4)},
	)...)
)

// 工具箱卡片。
var (
	// IconToolEncode 编码：一对尖括号。
	IconToolEncode = icon(join(
		poly(false, 9, 6, 4, 12, 9, 18),
		poly(false, 15, 6, 20, 12, 15, 18),
	)...)
	// IconToolHex Hex 查看：一排字节格。
	IconToolHex = icon(join(
		poly(true, 3, 8, 8, 8, 8, 13, 3, 13),
		poly(true, 9.5, 8, 14.5, 8, 14.5, 13, 9.5, 13),
		poly(true, 16, 8, 21, 8, 21, 13, 16, 13),
		poly(true, 3, 15, 8, 15, 8, 20, 3, 20),
		poly(true, 9.5, 15, 14.5, 15, 14.5, 20, 9.5, 20),
		poly(true, 16, 15, 21, 15, 21, 20, 16, 20),
	)...)
	// IconToolHexGen Hex 生成：六边形轮廓 + 右下角一个加号（「造一串新的」）。
	// 与 IconToolHex 的字节格区分开：那是「看字节」，这是「出字节」。
	IconToolHexGen = icon(join(
		poly(false, 12, 3, 18, 6.5, 18, 13.5, 12, 17, 6, 13.5, 6, 6.5),
		line(17.5, 16.5, 17.5, 21.5),
		line(15, 19, 20, 19),
	)...)
	// IconToolCalc 计算器：机身 + 一屏 + 四个按键。
	IconToolCalc = icon(join(
		poly(true, 5, 3, 19, 3, 19, 21, 5, 21),
		poly(true, 8, 6, 16, 6, 16, 10, 8, 10),
		line(8, 14, 10, 14), line(13, 14, 15, 14),
		line(8, 18, 10, 18), line(13, 18, 15, 18),
	)...)
	// IconToolJSON JSON：一对花括号。
	IconToolJSON = icon(join(
		[]gfx.PathCommand{
			gfx.MoveTo(9, 3), gfx.LineTo(6, 3), gfx.LineTo(6, 9),
			gfx.LineTo(3, 12), gfx.LineTo(6, 15), gfx.LineTo(6, 21), gfx.LineTo(9, 21),
		},
		[]gfx.PathCommand{
			gfx.MoveTo(15, 3), gfx.LineTo(18, 3), gfx.LineTo(18, 9),
			gfx.LineTo(21, 12), gfx.LineTo(18, 15), gfx.LineTo(18, 21), gfx.LineTo(15, 21),
		},
	)...)
	// IconToolYAML 互转：上下两条带箭头的横线。
	IconToolYAML = icon(join(
		line(3, 8, 21, 8), poly(false, 17, 4, 21, 8, 17, 12),
		line(21, 16, 3, 16), poly(false, 7, 12, 3, 16, 7, 20),
	)...)
	// IconToolUUID UUID：指纹（两段同心弧 + 尾线）。
	IconToolUUID = icon(join(
		[]gfx.PathCommand{gfx.MoveTo(5, 12), gfx.CubicTo(5, 5, 19, 5, 19, 12)},
		[]gfx.PathCommand{gfx.MoveTo(8, 12), gfx.CubicTo(8, 8, 16, 8, 16, 12)},
		line(12, 12, 12, 20),
		line(9, 16, 12, 20), line(15, 16, 12, 20),
	)...)
	// IconToolSnowflake 雪花 ID：六角雪花（三条交叉主轴 + 四个端枝）。
	IconToolSnowflake = icon(join(
		line(12, 2.5, 12, 21.5),
		line(3.8, 7.25, 20.2, 16.75),
		line(20.2, 7.25, 3.8, 16.75),
		line(9.6, 5.2, 12, 7.6), line(12, 7.6, 14.4, 5.2),
		line(9.6, 18.8, 12, 16.4), line(12, 16.4, 14.4, 18.8),
	)...)
	// IconToolKey JWT：钥匙。
	IconToolKey = icon(join(
		circle(8, 8, 3),
		line(10.1, 10.1, 20, 20),
		line(16, 16, 18, 14),
		line(18.5, 18.5, 20.5, 16.5),
	)...)
	// IconToolLock 对称加密/解密：挂锁。
	IconToolLock = icon(join(
		poly(true, 5, 11, 19, 11, 19, 21, 5, 21),
		poly(false, 8, 11, 8, 7, 16, 7, 16, 11),
		line(12, 15, 12, 18),
	)...)
	// IconToolShield 非对称加密/解密：盾牌 + 加号（密钥对与加密）。
	IconToolShield = icon(join(
		poly(true, 12, 3, 19, 6, 19, 12, 17, 17, 12, 21, 7, 17, 5, 12, 5, 6),
		line(12, 8, 12, 14),
		line(9, 11, 15, 11),
	)...)
	// IconToolQuantum PQC 加密/解密：原子轨道 + 原子核（后量子）。
	IconToolQuantum = icon(join(
		ellipse(12, 12, 9, 3.6),
		ellipse(12, 12, 3.6, 9),
		circle(12, 12, 1.4),
	)...)
	// IconToolImage 图片：相框 + 山与太阳。
	IconToolImage = icon(join(
		poly(true, 3, 5, 21, 5, 21, 19, 3, 19),
		circle(8, 9, 1.5),
		poly(false, 3, 17, 9, 11, 13, 15, 17, 12, 21, 16),
	)...)
	// IconToolQR 二维码：三个定位块 + 两个数据点。
	IconToolQR = icon(join(
		poly(true, 3, 3, 10, 3, 10, 10, 3, 10),
		poly(true, 5, 5, 8, 5, 8, 8, 5, 8),
		poly(true, 14, 3, 21, 3, 21, 10, 14, 10),
		poly(true, 16, 5, 19, 5, 19, 8, 16, 8),
		poly(true, 3, 14, 10, 14, 10, 21, 3, 21),
		poly(true, 5, 16, 8, 16, 8, 19, 5, 19),
		poly(true, 14, 14, 16, 14, 16, 16, 14, 16),
		poly(true, 18, 18, 21, 18, 21, 21, 18, 21),
	)...)
	// IconToolCron 定时表达式：时钟。
	IconToolCron = icon(join(
		circle(12, 12, 9),
		poly(false, 12, 7, 12, 12, 15.5, 14),
	)...)
	// IconToolPassword 密码生成：骰子。
	IconToolPassword = icon(join(
		poly(true, 4, 4, 20, 4, 20, 20, 4, 20),
		circle(8, 8, 1.2), circle(16, 8, 1.2),
		circle(12, 12, 1.2),
		circle(8, 16, 1.2), circle(16, 16, 1.2),
	)...)
	// IconToolImageEdit 压缩/改尺寸：相框 + 缩放箭头。
	IconToolImageEdit = icon(join(
		poly(true, 3, 5, 21, 5, 21, 19, 3, 19),
		circle(8, 9, 1.5),
		poly(false, 3, 17, 9, 11, 13, 15, 17, 12, 21, 16),
		poly(false, 13, 9, 17, 9, 17, 13),
	)...)
	// IconToolPalette 颜色：调色板。
	IconToolPalette = icon(join(
		[]gfx.PathCommand{
			gfx.MoveTo(12, 3),
			gfx.CubicTo(6, 3, 3, 7, 3, 12),
			gfx.CubicTo(3, 17, 6, 21, 12, 21),
			gfx.LineTo(15, 21),
			gfx.CubicTo(15, 19, 14, 18, 14, 16.5),
			gfx.CubicTo(14, 15, 15.5, 14, 17, 14),
			gfx.LineTo(20, 14),
			gfx.CubicTo(21, 14, 21, 13, 21, 12),
			gfx.CubicTo(21, 7, 17, 3, 12, 3),
			gfx.ClosePath(),
		},
		circle(8, 10, 1.2), circle(11, 7, 1.2), circle(15, 8.5, 1.2),
	)...)
	// IconToolRegex 正则：放大镜 + 星号。
	IconToolRegex = icon(join(
		circle(10, 10, 6),
		line(14.5, 14.5, 20, 20),
		line(10, 6.5, 10, 13.5),
		line(7, 8.2, 13, 11.8),
		line(13, 8.2, 7, 11.8),
	)...)
	// IconToolCurl cURL 请求：终端窗口 + 提示符。
	IconToolCurl = icon(join(
		poly(true, 3, 4, 21, 4, 21, 20, 3, 20),
		line(3, 8.5, 21, 8.5),
		poly(false, 7, 12, 10, 14, 7, 16),
		line(12, 16, 17, 16),
	)...)
	// IconToolPort 端口检测：插座面板 + 两个插孔。
	IconToolPort = icon(join(
		poly(true, 4, 5, 20, 5, 20, 17, 4, 17),
		poly(false, 7, 9, 10, 9, 10, 13, 7, 13),
		poly(false, 14, 9, 17, 9, 17, 13, 14, 13),
		line(8, 17, 8, 21),
		line(16, 17, 16, 21),
	)...)
	// IconToolSubnet 子网划分：四格网段。
	IconToolSubnet = icon(join(
		poly(true, 3, 3, 11, 3, 11, 11, 3, 11),
		poly(true, 13, 3, 21, 3, 21, 11, 13, 11),
		poly(true, 3, 13, 11, 13, 11, 21, 3, 21),
		poly(false, 13, 13, 21, 13, 21, 21, 13, 21),
	)...)
	// IconToolSSLCheck SSL 证书检测：盾牌 + 对勾。
	IconToolSSLCheck = icon(join(
		poly(true, 12, 3, 19, 6, 19, 12, 17, 17, 12, 21, 7, 17, 5, 12, 5, 6),
		poly(false, 8.5, 12, 11, 14.5, 15.5, 9.5),
	)...)
	// IconToolSSLExtract SSL 证书解析：证书奖章（圆章 + 内圈 + 绶带）。
	IconToolSSLExtract = icon(join(
		circle(12, 9, 5.5),
		circle(12, 9, 2),
		poly(false, 8.5, 13.5, 7, 21, 12, 18.5, 17, 21, 15.5, 13.5),
	)...)
	// IconToolPfxToPem Pfx 转 PEM：密钥容器 + 导出箭头。
	IconToolPfxToPem = icon(join(
		poly(true, 3, 5, 11, 5, 11, 19, 3, 19),
		circle(7, 9.5, 1.2),
		line(7, 10.7, 7, 14),
		line(13, 12, 21, 12),
		poly(false, 17.5, 8.5, 21, 12, 17.5, 15.5),
	)...)
	// IconToolSSLGen SSL 证书生成：折角证书文件 + 加号。
	IconToolSSLGen = icon(join(
		poly(true, 6, 3, 14, 3, 19, 8, 19, 21, 6, 21),
		poly(false, 14, 3, 14, 8, 19, 8),
		line(10, 13.5, 15, 13.5),
		line(12.5, 11, 12.5, 16),
	)...)
)

// 操作（第二批）：笔记页导入/导出/目录栏。
var (
	// IconActionImport 导入：托盘 + 落入的箭头。
	IconActionImport = icon(join(
		poly(false, 3, 17, 3, 21, 21, 21, 21, 17),
		line(12, 3, 12, 15),
		poly(false, 7, 10, 12, 15, 17, 10),
	)...)
	// IconActionExport 导出：托盘 + 升起的箭头。
	IconActionExport = icon(join(
		poly(false, 3, 17, 3, 21, 21, 21, 21, 17),
		line(12, 15, 12, 3),
		poly(false, 7, 8, 12, 3, 17, 8),
	)...)
	// IconActionArchive 导出全部：archive 盒（顶盖 + 盒身）。
	IconActionArchive = icon(join(
		poly(true, 3, 4, 21, 4, 21, 8, 3, 8),
		poly(false, 5, 8, 5, 20, 19, 20, 19, 8),
		line(10, 12, 14, 12),
	)...)
	// IconActionRename 重命名：文件名输入框与插入光标。
	IconActionRename = icon(join(
		poly(false, 8, 6, 3, 6, 3, 18, 8, 18),
		poly(false, 16, 6, 21, 6, 21, 18, 16, 18),
		line(12, 3, 12, 21), line(9, 3, 15, 3), line(9, 21, 15, 21),
	)...)
	// IconActionSave 保存：软盘（外框 + 上标签 + 下纸面）。
	IconActionSave = icon(join(
		poly(true, 4, 4, 17, 4, 20, 7, 20, 20, 4, 20),
		poly(false, 8, 4, 8, 9, 16, 9, 16, 4),
		poly(false, 7, 20, 7, 13, 17, 13, 17, 20),
	)...)
	// IconActionUndo 撤销：向左回转的箭头。
	IconActionUndo = icon(join(
		poly(false, 9, 14, 4, 9, 9, 4),
		[]gfx.PathCommand{gfx.MoveTo(4, 9), gfx.LineTo(14, 9),
			gfx.CubicTo(18, 9, 20, 12, 20, 15), gfx.CubicTo(20, 18, 18, 20, 14, 20), gfx.LineTo(9, 20)},
	)...)
	// IconActionRedo 恢复：IconActionUndo 的左右镜像。
	IconActionRedo = icon(join(
		poly(false, 15, 14, 20, 9, 15, 4),
		[]gfx.PathCommand{gfx.MoveTo(20, 9), gfx.LineTo(10, 9),
			gfx.CubicTo(6, 9, 4, 12, 4, 15), gfx.CubicTo(4, 18, 6, 20, 10, 20), gfx.LineTo(15, 20)},
	)...)
	// IconActionHistory 历史快照：带指针的时钟。
	IconActionHistory = icon(join(
		circle(12, 12, 9),
		line(12, 7, 12, 12),
		line(12, 12, 16, 14),
	)...)
	// IconNavCollapse 与 IconNavExpand 的箭头指向下一步的移动方向。
	IconNavCollapse = icon(join(
		poly(true, 2, 4, 22, 4, 22, 20, 2, 20), line(8, 4, 8, 20), poly(false, 16, 9, 13, 12, 16, 15),
	)...)
	IconNavExpand = icon(join(
		poly(true, 2, 4, 22, 4, 22, 20, 2, 20), line(8, 4, 8, 20), poly(false, 13, 9, 16, 12, 13, 15),
	)...)
	IconInfo = icon(join(circle(12, 12, 9), line(12, 11, 12, 16), line(12, 7.5, 12, 7.8))...)
	// IconActionSidebar 目录栏：panel-left（外框 + 竖分栏）。
	IconActionSidebar = icon(join(
		poly(true, 3, 4, 21, 4, 21, 20, 3, 20),
		line(9, 4, 9, 20),
	)...)
	// IconChevronRight 展开/收起：右尖角。
	IconChevronRight = icon(poly(false, 9, 6, 15, 12, 9, 18)...)
	// IconChevronLeft 返回：左尖角。
	IconChevronLeft = icon(poly(false, 15, 6, 9, 12, 15, 18)...)
	// IconChevronDown 展开/收起：下尖角。
	IconChevronDown = icon(poly(false, 6, 9, 12, 15, 18, 9)...)
	// IconActionFolderOpen 打开的文件夹。
	IconActionFolderOpen = icon(join(
		poly(false, 3, 7, 10, 7, 12, 10, 21, 10),
		poly(false, 21, 10, 21, 20, 3, 20, 3, 7),
		poly(false, 5.5, 20, 8, 13, 22.5, 13, 20, 20),
	)...)
	// IconActionFolderPlus 新建目录：文件夹 + 加号。
	IconActionFolderPlus = icon(join(
		poly(false, 3, 7, 10, 7, 12, 10, 21, 10, 21, 20, 3, 20, 3, 7),
		line(12, 13.5, 12, 17.5),
		line(10, 15.5, 14, 15.5),
	)...)
	// IconActionTrash 删除：垃圾桶（trash-2）。
	IconActionTrash = icon(join(
		poly(false, 4, 7, 20, 7),
		line(9, 7, 9, 4.5),
		line(15, 7, 15, 4.5),
		poly(false, 6, 7, 7, 20.5, 17, 20.5, 18, 7),
		line(10, 11, 10, 16.5),
		line(14, 11, 14, 16.5),
	)...)
	// IconActionFolderUp 移动到：文件夹 + 向上箭头（folder-up）。
	IconActionFolderUp = icon(join(
		poly(false, 3, 7, 10, 7, 12, 10, 21, 10, 21, 20, 3, 20, 3, 7),
		line(12, 17, 12, 12.5),
		poly(false, 9.5, 14.5, 12, 12, 14.5, 14.5),
	)...)
	// IconActionPlus 新建：加号。
	IconActionPlus = icon(join(
		line(12, 5, 12, 19),
		line(5, 12, 19, 12),
	)...)
	// IconActionPencil 重命名：铅笔（pencil）。
	IconActionPencil = icon(join(
		poly(false, 4, 20, 4.5, 16.5, 16, 5, 19, 8, 7.5, 19.5, 4, 20),
		poly(false, 14.5, 6.5, 17.5, 9.5),
	)...)
	// IconActionSplit 分屏：columns-2（外框 + 居中竖分栏）。
	IconActionSplit = icon(join(
		poly(true, 3, 4, 21, 4, 21, 20, 3, 20),
		line(12, 4, 12, 20),
	)...)
	// IconActionToc 文章目录：三行「圆点 + 横线」的大纲列表。
	IconActionToc = icon(join(
		circle(5, 7, 1.3), line(10, 7, 20, 7),
		circle(5, 12, 1.3), line(10, 12, 20, 12),
		circle(5, 17, 1.3), line(10, 17, 20, 17),
	)...)
)

// 空态。
var (
	// IconEmptyInbox 空态通用：收件箱。
	IconEmptyInbox = icon(join(
		poly(true, 5, 5, 19, 5, 21, 13, 21, 19, 3, 19, 3, 13),
		poly(false, 3, 13, 8, 13, 10, 16, 14, 16, 16, 13, 21, 13),
	)...)
)
