package lanchat

import (
	"math"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 三维骰子：把一枚六面体在三维空间里旋转、透视投影后画到气泡里。
//
// 坐标系：x 向右、y 向上、z 朝向观察者（屏幕 y 轴向下，投影时取负）。
// 立方体半边长归一化为 1，六个面按「对面点数和为 7」固定分配；
// 每个面自带 (u, v) 面内基，保证该面正对观察者时点数朝上。
// 颜色仍只从主题派生（见 dicePalette / diceMix），不写死色值。

type vec3 struct {
	x, y, z float32
}

func (v vec3) add(o vec3) vec3      { return vec3{v.x + o.x, v.y + o.y, v.z + o.z} }
func (v vec3) scale(s float32) vec3 { return vec3{v.x * s, v.y * s, v.z * s} }

func vec3Dot(a, b vec3) float32 { return a.x*b.x + a.y*b.y + a.z*b.z }

func vec3Normalize(v vec3) vec3 {
	length := float32(math.Sqrt(float64(v.x*v.x + v.y*v.y + v.z*v.z)))
	if length < 1e-6 {
		return vec3{z: 1}
	}
	return v.scale(1 / length)
}

// mat3 是行主序 3×3 矩阵，只做旋转与坐标变换。
type mat3 [3][3]float32

func (m mat3) apply(v vec3) vec3 {
	return vec3{
		x: m[0][0]*v.x + m[0][1]*v.y + m[0][2]*v.z,
		y: m[1][0]*v.x + m[1][1]*v.y + m[1][2]*v.z,
		z: m[2][0]*v.x + m[2][1]*v.y + m[2][2]*v.z,
	}
}

func (m mat3) mul(o mat3) mat3 {
	var out mat3
	for row := 0; row < 3; row++ {
		for col := 0; col < 3; col++ {
			out[row][col] = m[row][0]*o[0][col] + m[row][1]*o[1][col] + m[row][2]*o[2][col]
		}
	}
	return out
}

func diceSin(a float32) float32 { return float32(math.Sin(float64(a))) }
func diceCos(a float32) float32 { return float32(math.Cos(float64(a))) }

// diceRotX / diceRotY 分别绕水平轴与竖直轴旋转（弧度）。
func diceRotX(angle float32) mat3 {
	c, s := diceCos(angle), diceSin(angle)
	return mat3{
		{1, 0, 0},
		{0, c, -s},
		{0, s, c},
	}
}

func diceRotY(angle float32) mat3 {
	c, s := diceCos(angle), diceSin(angle)
	return mat3{
		{c, 0, s},
		{0, 1, 0},
		{-s, 0, c},
	}
}

// diceRotAxis 是绕任意单位轴的罗德里格斯旋转。
func diceRotAxis(axis vec3, angle float32) mat3 {
	axis = vec3Normalize(axis)
	c, s := diceCos(angle), diceSin(angle)
	t := 1 - c
	x, y, z := axis.x, axis.y, axis.z
	return mat3{
		{t*x*x + c, t*x*y - s*z, t*x*z + s*y},
		{t*x*y + s*z, t*y*y + c, t*y*z - s*x},
		{t*x*z - s*y, t*y*z + s*x, t*z*z + c},
	}
}

// diceFaceDef 是一个面的固定信息：点数、外法线与面内基 (u 向右、v 向上)。
// u × v = normal，因此该面正对观察者时点数方向与普通平面骰子一致。
type diceFaceDef struct {
	value  int
	normal vec3
	u      vec3
	v      vec3
}

var diceFaces = [6]diceFaceDef{
	{1, vec3{0, 0, 1}, vec3{1, 0, 0}, vec3{0, 1, 0}},
	{6, vec3{0, 0, -1}, vec3{-1, 0, 0}, vec3{0, 1, 0}},
	{2, vec3{1, 0, 0}, vec3{0, 0, -1}, vec3{0, 1, 0}},
	{5, vec3{-1, 0, 0}, vec3{0, 0, 1}, vec3{0, 1, 0}},
	{3, vec3{0, 1, 0}, vec3{1, 0, 0}, vec3{0, 0, -1}},
	{4, vec3{0, -1, 0}, vec3{1, 0, 0}, vec3{0, 0, 1}},
}

// dicePoint2 是面内平面点（归一化坐标，面范围约 [-1, 1]）。
type dicePoint2 struct{ x, y float32 }

const (
	// diceCameraDist 是相机到骰子中心的距离（世界单位）：越小透视越夸张。
	diceCameraDist = 7.5
	// diceRadiusRatio 是「世界单位 → 像素」的基准比例（相对元素短边）。
	// 取值按滚动全程（含最坏朝向与跳起高度）都不越出元素矩形来定，见单测。
	diceRadiusRatio = 0.192
	// diceHopHeight 是滚动中跳起的最大高度（世界单位）。
	diceHopHeight = 0.16
	// 静止时保留轻微俯仰与偏航，让点数面仍可读又能看出立方体。
	diceTiltPitch = 17 * math.Pi / 180
	diceTiltYaw   = -19 * math.Pi / 180
	// 骰面圆角与点数排布（面内归一化坐标）。
	diceFaceCorner = 0.10
	dicePipSpread  = 0.56
	dicePipRadius  = 0.15
	dicePipPit     = 0.185
)

// diceFaceOutline 是单个骰面的圆角方形轮廓（顶点绕一圈）。
var diceFaceOutline = diceRoundRectOutline(1, diceFaceCorner, 4)

// diceCircle 是点数圆片的单位圆轮廓。
var diceCircle = func() [14]dicePoint2 {
	var pts [14]dicePoint2
	for i := range pts {
		angle := float64(i) / float64(len(pts)) * 2 * math.Pi
		pts[i] = dicePoint2{float32(math.Cos(angle)), float32(math.Sin(angle))}
	}
	return pts
}()

// dicePipsByFace 把九宫格点位换算到面内坐标（中心为原点、y 向上）。
var dicePipsByFace = func() [7][]dicePoint2 {
	var table [7][]dicePoint2
	for value := diceMin; value <= diceMax; value++ {
		grid := dicePips(value)
		pts := make([]dicePoint2, 0, len(grid))
		for _, point := range grid {
			pts = append(pts, dicePoint2{
				x: (point[0] - 0.5) * 2 * dicePipSpread,
				y: (0.5 - point[1]) * 2 * dicePipSpread,
			})
		}
		table[value] = pts
	}
	return table
}()

// diceRoundRectOutline 生成以原点为中心、半边长 half、圆角 radius 的方形轮廓。
func diceRoundRectOutline(half, radius float32, segments int) []dicePoint2 {
	inner := half - radius
	corners := [4]dicePoint2{
		{inner, inner}, {-inner, inner}, {-inner, -inner}, {inner, -inner},
	}
	starts := [4]float64{0, math.Pi / 2, math.Pi, 3 * math.Pi / 2}
	points := make([]dicePoint2, 0, 4*(segments+1))
	for index, corner := range corners {
		for step := 0; step <= segments; step++ {
			angle := starts[index] + (math.Pi/2)*float64(step)/float64(segments)
			points = append(points, dicePoint2{
				x: corner.x + radius*float32(math.Cos(angle)),
				y: corner.y + radius*float32(math.Sin(angle)),
			})
		}
	}
	return points
}

// diceSettledRotation 预计算每个点数定格时的朝向：该面正对观察者后整体加一点侧倾。
var diceSettledRotation = func() [7]mat3 {
	var table [7]mat3
	tilt := diceRotX(diceTiltPitch).mul(diceRotY(diceTiltYaw))
	for _, face := range diceFaces {
		// R·p = (u·p, v·p, n·p)：把该面的 (u, v, n) 基搬到视图空间。
		faceRotation := mat3{
			{face.u.x, face.u.y, face.u.z},
			{face.v.x, face.v.y, face.v.z},
			{face.normal.x, face.normal.y, face.normal.z},
		}
		table[face.value] = tilt.mul(faceRotation)
	}
	return table
}()

// diceFixedRotation 返回某个点数定格时的朝向（含设计好的轻微侧倾）。
func diceFixedRotation(value int) mat3 {
	if value < diceMin || value > diceMax {
		value = diceMin
	}
	return diceSettledRotation[value]
}

// dicePose 是骰子某一帧的姿态：朝向 + 跳起高度（世界单位，0 为落地）。
type dicePose struct {
	rot  mat3
	lift float32
}

// 翻滚的两根视空间转轴：一根偏水平（前翻）、一根偏竖直（侧翻），叠加后看起来是乱滚。
var (
	diceAxisA = vec3Normalize(vec3{1, 0.35, 0.2})
	diceAxisB = vec3Normalize(vec3{0.25, 1, 0.15})
)

// diceRollSpin 由消息 ID 散列出两条轴的起始圈数：每条消息的翻滚轨迹不同，
// 但同一时刻多次绘制同一条消息时结果稳定。
func diceRollSpin(id string) (turnsA, turnsB float32) {
	var hash uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		hash ^= uint32(id[i])
		hash *= 16777619
	}
	a := float32((hash>>9)&0x7fff) / 32768
	b := float32(hash&0x7fff) / 32768
	direction := float32(1)
	if hash&1 == 1 {
		direction = -1
	}
	return direction * (2.1 + a*0.9), direction * (1.2 + b*0.8)
}

// diceRollHop 是跳起高度：两段抛物线（前高后低），起落都在地面。
func diceRollHop(progress float32) float32 {
	if progress <= 0 || progress >= 1 {
		return 0
	}
	arc := float32(math.Abs(math.Sin(math.Pi * 2 * float64(progress))))
	return diceHopHeight * arc * (1 - 0.45*progress)
}

// diceRollPose 由「已滚了多久」推出当前姿态与是否已经定格。
//
// 纯函数：不碰画布也不读时钟，单测可以直接喂时间点。两条轴的角速度用
// (1-p)² 衰减（ease-out），到点精确收敛到静止朝向；最后一段与定格姿态连续。
func diceRollPose(id string, elapsed time.Duration, final int) (dicePose, bool) {
	if final < diceMin || final > diceMax {
		final = diceMin
	}
	base := diceFixedRotation(final)
	if elapsed >= diceRollDuration {
		return dicePose{rot: base}, true
	}
	if elapsed < 0 {
		elapsed = 0
	}
	progress := float32(elapsed) / float32(diceRollDuration)
	decay := (1 - progress) * (1 - progress)
	turnsA, turnsB := diceRollSpin(id)
	angleA := turnsA * 2 * float32(math.Pi) * decay
	angleB := turnsB * 2 * float32(math.Pi) * decay
	rot := diceRotAxis(diceAxisA, angleA).mul(diceRotAxis(diceAxisB, angleB)).mul(base)
	return dicePose{rot: rot, lift: diceRollHop(progress)}, false
}

// diceCamera 是透视投影参数：投影结果以元素矩形左上角为原点。
type diceCamera struct {
	cx, cy, scale, dist float32
}

func diceCameraFor(rect gfx.Rect) diceCamera {
	size := min(rect.Width, rect.Height)
	return diceCamera{
		cx:    rect.Width / 2,
		cy:    rect.Height * 0.5,
		scale: size * diceRadiusRatio,
		dist:  diceCameraDist,
	}
}

// project 把视图空间点透视投影到元素内坐标；z 越大（越靠近观察者）投影越大。
func (cam diceCamera) project(p vec3) gfx.Point {
	depth := cam.dist - p.z
	if depth < 0.2 {
		depth = 0.2
	}
	scale := cam.scale * cam.dist / depth
	return gfx.Point{
		X: cam.cx + p.x*scale,
		Y: cam.cy - p.y*scale,
	}
}

// diceView 在当前位置声明一枚三维骰子；pose 决定朝向与跳起高度。
func diceView(c ui.C, size float32, pose dicePose) {
	ui.Column(c).Size(size, size).Shrink(0).Draw(func(d *ui.DrawContext) {
		drawDice(d, pose)
	})
}

type diceVisibleFace struct {
	face  diceFaceDef
	world vec3 // 视图空间下的法线（面中心 = 法线，半边长归一化为 1）
	depth float32
}

// drawDice 画一枚三维骰子：投影阴影 → 面向观察者的面按远近排序 → 面填充/描边 → 点数。
func drawDice(d *ui.DrawContext, pose dicePose) {
	rect := d.Rect
	size := min(rect.Width, rect.Height)
	if size <= 8 || d.Canvas == nil {
		return
	}
	theme := *d.Theme
	canvas := d.Canvas
	cam := diceCameraFor(rect)
	hi, lo, edge, pip, _ := dicePalette(theme)

	drawDiceShadow(canvas, rect, cam, theme, pose.lift)

	// 背向观察者的面直接剔除：按透视相机位置判断 dot(normal, camera - center) > 0。
	cameraPos := vec3{0, 0, cam.dist}
	var visible [len(diceFaces)]diceVisibleFace
	count := 0
	for _, face := range diceFaces {
		normal := pose.rot.apply(face.normal)
		// 面中心位于 normal（half = 1），挂上跳起高度。
		center := normal.add(vec3{0, pose.lift, 0})
		toCamera := cameraPos.add(center.scale(-1))
		if vec3Dot(normal, toCamera) <= 0 {
			continue
		}
		visible[count] = diceVisibleFace{face: face, world: normal, depth: normal.z}
		count++
	}
	// 远的先画（画家算法）；最多三个面，插入排序即可。
	for i := 1; i < count; i++ {
		for j := i; j > 0 && visible[j].depth < visible[j-1].depth; j-- {
			visible[j], visible[j-1] = visible[j-1], visible[j]
		}
	}
	light := vec3Normalize(vec3{-0.42, 0.80, 0.55})
	for i := 0; i < count; i++ {
		item := visible[i]
		drawDiceFace(canvas, rect, cam, pose, item.face, item.world, light, hi, lo, edge, pip)
	}
}

// drawDiceFace 画一个可见骰面：圆角轮廓路径填充（面光照着色 + 轻微渐变）、描边与点数层。
func drawDiceFace(canvas *gfx.Canvas, rect gfx.Rect, cam diceCamera, pose dicePose,
	face diceFaceDef, normal vec3, light vec3, hi, lo, edge, pip gfx.Color) {

	view := func(pu, pv float32) vec3 {
		point := pose.rot.apply(face.normal.add(face.u.scale(pu)).add(face.v.scale(pv)))
		point.y += pose.lift
		return point
	}
	poly := make([]gfx.Point, len(diceFaceOutline))
	for i, pt := range diceFaceOutline {
		poly[i] = cam.project(view(pt.x, pt.y))
	}
	minX, maxX, minY, maxY := poly[0].X, poly[0].X, poly[0].Y, poly[0].Y
	for _, pt := range poly[1:] {
		minX, maxX = min(minX, pt.X), max(maxX, pt.X)
		minY, maxY = min(minY, pt.Y), max(maxY, pt.Y)
	}

	lit := vec3Dot(normal, light)
	if lit < 0 {
		lit = 0
	} else if lit > 1 {
		lit = 1
	}
	base := diceMix(lo, hi, 0.24+0.76*lit)
	from := diceMix(base, hi, 0.20)
	to := diceMix(base, lo, 0.18)
	border := diceMix(edge, gfx.Color{}, 0.15)
	border.Alpha = 0.60

	builder := canvas.PathBuilder()
	builder.MoveTo(poly[0].X, poly[0].Y)
	for _, pt := range poly[1:] {
		builder.LineTo(pt.X, pt.Y)
	}
	builder.Close()
	gradient := gfx.LinearGradient{
		Start: gfx.Point{X: minX, Y: minY},
		End:   gfx.Point{X: maxX, Y: maxY},
		From:  from,
		To:    to,
	}
	canvas.DrawPath(builder.Path(rect.Width, rect.Height), rect, gfx.PathStyle{
		Fill:         base,
		FillGradient: &gradient,
		Stroke:       border,
		StrokeWidth:  max(rect.Width*0.012, 1),
		Join:         gfx.JoinRound,
	})

	// 点数：沿面内基生成圆片再透视投影，先画稍大的凹坑底再画点数色。
	if pips := dicePipsByFace[face.value]; len(pips) > 0 {
		pitColor := diceMix(base, gfx.Color{}, 0.30)
		drawDicePips(canvas, rect, cam, pose, face, pips, dicePipPit, pitColor)
		drawDicePips(canvas, rect, cam, pose, face, pips, dicePipRadius, pip)
	}
}

// drawDicePips 把同一骰面上的所有圆点（某一半径层）合成一个路径一次填充。
func drawDicePips(canvas *gfx.Canvas, rect gfx.Rect, cam diceCamera, pose dicePose,
	face diceFaceDef, pips []dicePoint2, radius float32, color gfx.Color) {

	builder := canvas.PathBuilder()
	for _, center := range pips {
		for i, unit := range diceCircle {
			pu := center.x + unit.x*radius
			pv := center.y + unit.y*radius
			point := pose.rot.apply(face.normal.add(face.u.scale(pu)).add(face.v.scale(pv)))
			point.y += pose.lift
			screen := cam.project(point)
			if i == 0 {
				builder.MoveTo(screen.X, screen.Y)
			} else {
				builder.LineTo(screen.X, screen.Y)
			}
		}
		builder.Close()
	}
	canvas.DrawPath(builder.Path(rect.Width, rect.Height), rect, gfx.PathStyle{Fill: color})
}

// drawDiceShadow 在骰子下方画随跳起高度缩小变淡的分层椭圆投影。
func drawDiceShadow(canvas *gfx.Canvas, rect gfx.Rect, cam diceCamera, theme gfx.Theme, lift float32) {
	ground := cam.project(vec3{0, -1.12, 0})
	shrink := 1 - lift*1.6
	if shrink < 0.62 {
		shrink = 0.62
	}
	fade := 1 - lift*2.2
	if fade < 0.35 {
		fade = 0.35
	}
	strength := float32(1)
	if kit.IsDark(theme) {
		strength = 1.6
	}
	layers := []struct {
		scale float32
		alpha float32
	}{
		{1.25, 0.08},
		{0.96, 0.10},
		{0.64, 0.14},
	}
	for _, layer := range layers {
		rx := cam.scale * 0.92 * shrink * layer.scale
		ry := cam.scale * 0.30 * shrink * layer.scale
		builder := canvas.PathBuilder()
		for i, unit := range diceCircle {
			x := ground.X + unit.x*rx
			y := ground.Y + unit.y*ry
			if i == 0 {
				builder.MoveTo(x, y)
			} else {
				builder.LineTo(x, y)
			}
		}
		builder.Close()
		canvas.DrawPath(builder.Path(rect.Width, rect.Height), rect, gfx.PathStyle{
			Fill: gfx.Color{Alpha: min(layer.alpha*fade*strength, 1)},
		})
	}
}
