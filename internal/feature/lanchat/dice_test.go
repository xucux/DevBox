package lanchat

import (
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"
)

// 每个点数定格后：该面朝向观察者且是最靠前的面，对面背向观察者。
func TestDiceRollPoseSettlesForEachValue(t *testing.T) {
	for value := diceMin; value <= diceMax; value++ {
		pose, settled := diceRollPose("m-settle", diceRollDuration, value)
		if !settled {
			t.Fatalf("%d 点：到点仍未定格", value)
		}
		if pose.lift != 0 {
			t.Fatalf("%d 点：定格时仍悬空 lift=%f", value, pose.lift)
		}
		if pose.rot != diceFixedRotation(value) {
			t.Fatalf("%d 点：到点朝向应精确等于静止朝向", value)
		}
		front, best := 0, float32(-2)
		for _, face := range diceFaces {
			z := pose.rot.apply(face.normal).z
			if z > best {
				best = z
				front = face.value
			}
		}
		if front != value {
			t.Fatalf("%d 点定格后最靠前的面是 %d", value, front)
		}
		if best < 0.85 {
			t.Fatalf("%d 点定格后面朝前不够明显 z=%f", value, best)
		}
		opposite := diceMax + diceMin - value
		for _, face := range diceFaces {
			if face.value == opposite {
				if z := pose.rot.apply(face.normal).z; z > -0.85 {
					t.Fatalf("%d 点定格后对面 %d 仍可见 z=%f", value, opposite, z)
				}
			}
		}
	}
}

// 翻滚中不提前定格、姿态有限、跳起高度在 0 与上限之间；起止都落地。
func TestDiceRollPoseProgress(t *testing.T) {
	for _, elapsed := range []time.Duration{
		0, 400 * time.Millisecond, 1200 * time.Millisecond, 2400 * time.Millisecond,
	} {
		pose, settled := diceRollPose("m-progress", elapsed, 5)
		if settled {
			t.Fatalf("%v 时就已定格", elapsed)
		}
		for row := range pose.rot {
			for col := range pose.rot[row] {
				if math.IsNaN(float64(pose.rot[row][col])) || math.IsInf(float64(pose.rot[row][col]), 0) {
					t.Fatalf("%v 时旋转矩阵含非法值", elapsed)
				}
			}
		}
		if pose.lift < 0 || pose.lift > diceHopHeight {
			t.Fatalf("%v 时跳起高度 %f 越界", elapsed, pose.lift)
		}
	}
	if pose, _ := diceRollPose("m-progress", 0, 5); pose.lift != 0 {
		t.Fatalf("起始应在地面，lift=%f", pose.lift)
	}
	// 负数时长按 0 处理，不该 panic 或被当成已定格。
	if _, settled := diceRollPose("m-progress", -time.Second, 5); settled {
		t.Fatal("负数时长不该被视为已定格")
	}
}

// 收束连续：揭晓前一瞬间的姿态与静止朝向几乎重合，不会「先定后跳」。
func TestDiceRollPoseConverges(t *testing.T) {
	const final = 3
	fixed := diceFixedRotation(final)
	for _, delta := range []time.Duration{time.Millisecond, 30 * time.Millisecond, 200 * time.Millisecond} {
		pose, settled := diceRollPose("m-converge", diceRollDuration-delta, final)
		if settled {
			t.Fatalf("提前 %v 就定格了", delta)
		}
		for row := 0; row < 3; row++ {
			for col := 0; col < 3; col++ {
				if diff := math.Abs(float64(pose.rot[row][col] - fixed[row][col])); diff > 0.08 {
					t.Fatalf("揭晓前 %v：矩阵[%d][%d] 偏差 %f，收束不连续", delta, row, col, diff)
				}
			}
		}
		if delta <= 30*time.Millisecond && pose.lift > 0.02 {
			t.Fatalf("揭晓前 %v 还悬空 lift=%f", delta, pose.lift)
		}
	}
}

// 投影之后整段动画（含最坏朝向与跳起最高点）都不能越出骰子元素矩形，
// 否则会被父容器裁掉或盖住旁边文字。
func TestDiceProjectionStaysInBounds(t *testing.T) {
	rect := gfx.Rect{Width: diceSize, Height: diceSize}
	cam := diceCameraFor(rect)
	corners := [8]vec3{}
	index := 0
	for _, x := range []float32{-1, 1} {
		for _, y := range []float32{-1, 1} {
			for _, z := range []float32{-1, 1} {
				corners[index] = vec3{x, y, z}
				index++
			}
		}
	}
	for id := 0; id < 6; id++ {
		msgID := "m-bounds-" + strconv.Itoa(id)
		for elapsed := time.Duration(0); elapsed <= diceRollDuration; elapsed += 20 * time.Millisecond {
			pose, _ := diceRollPose(msgID, elapsed, diceMin+id%diceMax)
			for _, corner := range corners {
				point := pose.rot.apply(corner)
				point.y += pose.lift
				screen := cam.project(point)
				if screen.X < 0 || screen.X > rect.Width || screen.Y < 0 || screen.Y > rect.Height {
					t.Fatalf("%s @ %v：角点投影 (%f,%f) 越出 %fx%f 元素",
						msgID, elapsed, screen.X, screen.Y, rect.Width, rect.Height)
				}
			}
		}
	}
	// 阴影椭圆在落地时也不越界。
	ground := cam.project(vec3{0, -1.12, 0})
	if bottom := ground.Y + cam.scale*0.30*0.92*1.25; bottom > rect.Height {
		t.Fatalf("阴影底边 %f 越出元素高度 %f", bottom, rect.Height)
	}
}

// 六个面两两正交、u×v=normal、点数 1–6 各一且对面点数和为 7。
func TestDiceFaceBasis(t *testing.T) {
	cross := func(a, b vec3) vec3 {
		return vec3{a.y*b.z - a.z*b.y, a.z*b.x - a.x*b.z, a.x*b.y - a.y*b.x}
	}
	seen := map[int]bool{}
	for _, face := range diceFaces {
		if seen[face.value] {
			t.Fatalf("点数 %d 重复", face.value)
		}
		seen[face.value] = true
		for _, v := range []vec3{face.normal, face.u, face.v} {
			if length := math.Sqrt(float64(v.x*v.x + v.y*v.y + v.z*v.z)); math.Abs(length-1) > 1e-5 {
				t.Fatalf("%d 点的基向量长度 %f", face.value, length)
			}
		}
		if dot := vec3Dot(face.normal, face.u); math.Abs(float64(dot)) > 1e-5 {
			t.Fatalf("%d 点 normal·u = %f", face.value, dot)
		}
		if dot := vec3Dot(face.normal, face.v); math.Abs(float64(dot)) > 1e-5 {
			t.Fatalf("%d 点 normal·v = %f", face.value, dot)
		}
		crossed := cross(face.u, face.v)
		if vec3Dot(crossed, face.normal) < 0.999 {
			t.Fatalf("%d 点 u×v 与 normal 不一致：%v vs %v", face.value, crossed, face.normal)
		}
	}
	if len(seen) != diceMax-diceMin+1 {
		t.Fatalf("点数面数量 = %d", len(seen))
	}
}

// 不同消息的起始圈数要分散，否则一屏里的骰子会滚得一模一样；同一消息必须稳定。
func TestDiceRollSpinSpread(t *testing.T) {
	seen := map[float32]bool{}
	for i := 0; i < 40; i++ {
		a, b := diceRollSpin("msg-" + strconv.Itoa(i))
		if a == 0 || b == 0 {
			t.Fatalf("msg-%d 起始圈数为 0", i)
		}
		if again, againB := diceRollSpin("msg-" + strconv.Itoa(i)); again != a || againB != b {
			t.Fatal("同一消息的起始圈数不稳定")
		}
		seen[float32(int(a*100))] = true
	}
	if len(seen) < 4 {
		t.Fatalf("40 条消息只有 %d 种翻滚轨迹", len(seen))
	}
}

func TestDicePipsLayout(t *testing.T) {
	wantCount := map[int]int{1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 6}
	for value, want := range wantCount {
		pips := dicePips(value)
		if len(pips) != want {
			t.Fatalf("%d 点应有 %d 个点，得到 %d", value, want, len(pips))
		}
		seen := map[[2]float32]bool{}
		for _, pip := range pips {
			if pip[0] < 0 || pip[0] > 1 || pip[1] < 0 || pip[1] > 1 {
				t.Fatalf("%d 点的点位 %v 越界", value, pip)
			}
			if seen[pip] {
				t.Fatalf("%d 点有重复点位 %v", value, pip)
			}
			seen[pip] = true
		}
		// 面内换算后的点位与圆点边缘都要落在骰面内。
		facePips := dicePipsByFace[value]
		if len(facePips) != want {
			t.Fatalf("%d 点面内点位数为 %d", value, len(facePips))
		}
		for _, pip := range facePips {
			if limit := 1 - diceFaceCorner - dicePipPit; math.Abs(float64(pip.x)) > float64(limit) || math.Abs(float64(pip.y)) > float64(limit) {
				t.Fatalf("%d 点的面内点位 %v 超出可绘制范围 %f", value, pip, limit)
			}
		}
	}
}

// 点数只有 1–6：抽查足够多次，既不能越界，也不能总是同一个数。
func TestRollDiceRange(t *testing.T) {
	seen := map[int]bool{}
	for i := 0; i < 600; i++ {
		value := rollDice()
		if value < diceMin || value > diceMax {
			t.Fatalf("掷出 %d，超出 %d–%d", value, diceMin, diceMax)
		}
		seen[value] = true
	}
	if len(seen) < diceMax-diceMin+1 {
		t.Fatalf("600 次只掷出 %d 种点数：%v", len(seen), seen)
	}
}

// 脏数据（空串、越界、非数字）一律回落到 1，界面不会画出空骰子。
func TestDiceValueFallback(t *testing.T) {
	cases := map[string]int{"3": 3, "6": 6, "": 1, "0": 1, "7": 1, "abc": 1, "-2": 1}
	for text, want := range cases {
		if got := diceValue(text); got != want {
			t.Fatalf("diceValue(%q) = %d, want %d", text, got, want)
		}
	}
}
