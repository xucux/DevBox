package translate

import (
	"context"
	"sync"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

// Service 是翻译页与（后续的）迷你面板共用的服务：
// 配置、密钥、引擎缓存与历史都只有一份，两个窗口各画自己的界面。
//
// 写操作都在窗口线程：后台 goroutine 只拿「已经建好的引擎 + 不可变请求」，
// 结果通过 Post 回投后再写状态（AGENTS 铁律 1）。
type Service struct {
	cfg     *core.Config
	save    func() error
	i18n    *kit.I18n
	secrets SecretStore
	hist    *History

	mu      sync.Mutex
	engines map[EngineID]Engine
}

// NewService 装配服务；secrets 为 nil 时用系统密钥链。
func NewService(cfg *core.Config, save func() error, i18n *kit.I18n, secrets SecretStore, hist *History) *Service {
	if secrets == nil {
		secrets = Keychain{}
	}
	return &Service{
		cfg:     cfg,
		save:    save,
		i18n:    i18n,
		secrets: secrets,
		hist:    hist,
		engines: make(map[EngineID]Engine),
	}
}

// Config 返回配置指针；为 nil 表示没有配置（测试或降级）。
func (s *Service) Config() *core.Config { return s.cfg }

// History 返回历史。可能为 nil（没给数据目录时）。
func (s *Service) History() *History { return s.hist }

// Secrets 返回密钥存储（凭证弹窗直接读写）。
func (s *Service) Secrets() SecretStore { return s.secrets }

// Save 落盘配置。
func (s *Service) Save() error {
	if s.save == nil {
		return nil
	}
	return s.save()
}

// Engine 返回（并缓存）指定引擎。
//
// 未启用或没配凭证时返回「未配置」错误——界面据此显示「去配置」，
// 而不是发一个注定 401 的请求。
func (s *Service) Engine(id string) (Engine, error) {
	if s.cfg == nil {
		return nil, ErrNotConfigured
	}
	engineID := NormalizeEngineID(id)

	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.engines[engineID]; ok {
		return e, nil
	}
	entry, ok := s.cfg.Translate.TranslateEngineByID(string(engineID))
	if !ok || !entry.Enabled {
		return nil, notConfiguredError(engineID)
	}
	e, err := BuildEngine(entry, s.secrets, s.i18n)
	if err != nil {
		return nil, err
	}
	s.engines[engineID] = e
	return e, nil
}

// Translate 是一次同步翻译：调用方自己起 goroutine，别在窗口线程上等网络。
//
// 超长文本自动分片（splitForEngine），onProgress 每片回调一次（可能为 nil）。
func (s *Service) Translate(ctx context.Context, id string, req Request, onProgress func(Progress)) (Result, error) {
	e, err := s.Engine(id)
	if err != nil {
		return Result{}, err
	}
	return translateInChunks(ctx, e, req, onProgress)
}

// Probe 永远新建引擎：刚保存的凭证必须绕过缓存才验得出真假。
func (s *Service) Probe(ctx context.Context, id string) (Probe, error) {
	if s.cfg == nil {
		return Probe{}, ErrNotConfigured
	}
	engineID := NormalizeEngineID(id)
	entry, ok := s.cfg.Translate.TranslateEngineByID(string(engineID))
	if !ok {
		return Probe{}, notConfiguredError(engineID)
	}
	e, err := BuildEngine(entry, s.secrets, s.i18n)
	if err != nil {
		return Probe{}, err
	}
	return e.Probe(ctx)
}

// InvalidateEngines 丢掉引擎缓存；凭证或地域变化后必须调用。
func (s *Service) InvalidateEngines() {
	s.mu.Lock()
	s.engines = make(map[EngineID]Engine)
	s.mu.Unlock()
}
