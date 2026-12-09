// Package handoff 是 feature 之间的唯一联动通道：单向投递，不互相 import。
//
// 约定：发送方只知道目标的 FeatureID 和一份 Payload；接收方实现 Receiver 并在
// 启动时注册。入口是否渲染由 Has 决定，禁止在发送方硬编码接收方列表。
package handoff

import (
	"fmt"
	"sync"
)

// Payload 是一次投递的内容。标题为空时由接收方自行决定。
type Payload struct {
	Kind  string // text | markdown | path
	Title string
	Text  string
}

// Receiver 接收一次投递。返回错误时由发送方展示。
type Receiver interface {
	Receive(p Payload) error
}

// Target 是一个已注册的接收方，供发送方生成「带入」菜单。
//
// TitleKey 是菜单上显示的名字（i18n 键）；为空时用 ID。发送方只认这份清单，
// 不得在代码里硬编码接收方列表（AGENTS §6）。
type Target struct {
	ID       string
	TitleKey string
}

var (
	mu        sync.RWMutex
	receivers = map[string]Receiver{}
	titles    = map[string]string{}
	order     []string
	navigate  func(featureID string)
)

// Register 注册接收方。启动期（窗口创建前）调用，重复注册以最后一次为准。
func Register(featureID string, r Receiver) { RegisterNamed(featureID, r, "") }

// RegisterNamed 注册接收方并给出菜单标题键（如 "tools.base64"）。
func RegisterNamed(featureID string, r Receiver, titleKey string) {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := receivers[featureID]; !ok {
		order = append(order, featureID)
	}
	receivers[featureID] = r
	titles[featureID] = titleKey
}

// Targets 按注册顺序返回全部接收方，用于渲染「带入到…」菜单。
func Targets() []Target {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Target, 0, len(order))
	for _, id := range order {
		if _, ok := receivers[id]; !ok {
			continue
		}
		out = append(out, Target{ID: id, TitleKey: titles[id]})
	}
	return out
}

// HasTargets 报告是否有任何接收方；没有就不渲染「带入」入口。
func HasTargets() bool {
	mu.RLock()
	defer mu.RUnlock()
	return len(order) > 0
}

// SetNavigate 设置「切到某个功能页」的回调，由 app.Boot 注入外壳的 Activate。
func SetNavigate(fn func(featureID string)) {
	mu.Lock()
	defer mu.Unlock()
	navigate = fn
}

// Navigate 请求切到目标页；未注入时是空操作。
func Navigate(featureID string) {
	mu.RLock()
	fn := navigate
	mu.RUnlock()
	if fn != nil {
		fn(featureID)
	}
}

// Has 报告是否有接收方；用于决定是否渲染「发送到」入口。
func Has(featureID string) bool {
	mu.RLock()
	defer mu.RUnlock()
	_, ok := receivers[featureID]
	return ok
}

// Send 投递给目标；目标未注册时返回错误而不是静默丢弃。
func Send(featureID string, p Payload) error {
	mu.RLock()
	r, ok := receivers[featureID]
	mu.RUnlock()
	if !ok {
		return fmt.Errorf("目标 %s 未注册", featureID)
	}
	return r.Receive(p)
}
