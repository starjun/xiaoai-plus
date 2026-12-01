// Package admin: web 管理后台 (M7)
// State: 运行时热状态容器 —— config 快照/引擎/provider/统计 全部原子热换;
// handle 闭包每次从 State 读 → 管理页改配置即时生效 (无需重启进程)。
package admin

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/mac/xiaoai-plus/internal/config"
	"github.com/mac/xiaoai-plus/internal/provider"
	"github.com/mac/xiaoai-plus/internal/router/command"
)

// Stats: 来电统计 (进程内易失, 重启清零 —— 家用规模可接受)
type Stats struct {
	MusicHits int64 `json:"music_hits"` // 音乐口令命中
	AIHits    int64 `json:"ai_hits"`    // AI 触发
	Misses    int64 `json:"misses"`     // 未匹配
	Rejected  int64 `json:"rejected"`   // 被开关拦截
}

// State: 热配置容器
type State struct {
	mu      sync.RWMutex
	cfg     config.Config
	eng     *command.Engine
	ai      *provider.Client
	started time.Time

	musicHits int64
	aiHits    int64
	misses    int64
	rejected  int64

	// M14.3: 最近一轮 AI 对话实际链路 (qwenpaw|direct), 供面板「对话状态」展示
	lastRoute    string    // "qwenpaw"|"direct"|""(尚未跑过)
	lastRouteAt  time.Time // 那一轮的开始时间
	lastRouteLet string    // direct 附注: "降级: brainlink失败" (qwenpaw 空串)
}

// NewState: 初始装配 (engine 构建逻辑与 main 原路径一致)
func NewState(cfg config.Config) *State {
	eng := command.NewEngineFromConfig(cfg.Music.WordDict, cfg.Music.MatchOrder)
	// v2: 有场景时以激活场景的词表构建引擎
	if len(cfg.Scenarios) > 0 {
		scn := cfg.ActiveScenario()
		eng = command.NewEngineFromConfig(scn.WordDict, scn.MatchOrder)
	}
	return &State{
		cfg:     cfg,
		eng:     eng,
		ai:      provider.NewClient(cfg.AI),
		started: time.Now(),
	}
}

// Cfg: 配置快照 (handle 闭包/管理 API 共用)
func (s *State) Cfg() config.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// Engine: 当前口令引擎 (热替换后新查询即刻走新词表)
func (s *State) Engine() *command.Engine {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.eng
}

// AIClient: 当前 AI provider (改 model/prompt 后热换)
func (s *State) AIClient() *provider.Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ai
}

// EnabledMusic: 音乐服务开关 (关=所有音乐口令静默)
func (s *State) EnabledMusic() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Services.Music
}

// EnabledAI: AI 对话开关 (关=触发词前缀不再进入 LLM)
func (s *State) EnabledAI() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Services.AI
}

// ActiveKeywords: 激活场景的 AI 触发词族
func (s *State) ActiveKeywords() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.ActiveScenario().AIKeywords
}

// Swap: 配置热换 (引擎/provider 同步重建; 由 admin API 持锁调用, 保证 cfg 与引擎一致)
func (s *State) Swap(cfg config.Config) {
	scn := cfg.ActiveScenario()
	eng := command.NewEngineFromConfig(scn.WordDict, scn.MatchOrder)
	thisAI := provider.NewClient(cfg.AI)
	s.mu.Lock()
	defer s.mu.Unlock()
	// api_key 未变时复用旧 client (避免编辑表单时的空 key 覆盖真 key)
	if cfg.AI.APIKey == "" && s.cfg.AI.APIKey != "" {
		cfg.AI.APIKey = s.cfg.AI.APIKey
		thisAI = provider.NewClient(cfg.AI)
	}
	s.cfg = cfg
	s.eng = eng
	s.ai = thisAI
}

// ---- 统计埋点 ----

func (s *State) HitMusic()  { atomic.AddInt64(&s.musicHits, 1) }
func (s *State) HitAI()     { atomic.AddInt64(&s.aiHits, 1) }
func (s *State) HitMiss()   { atomic.AddInt64(&s.misses, 1) }
func (s *State) HitReject() { atomic.AddInt64(&s.rejected, 1) }

func (s *State) Stats() Stats {
	return Stats{
		MusicHits: atomic.LoadInt64(&s.musicHits),
		AIHits:    atomic.LoadInt64(&s.aiHits),
		Misses:    atomic.LoadInt64(&s.misses),
		Rejected:  atomic.LoadInt64(&s.rejected),
	}
}

// ---- M14.3: AI 对话链路运行态 (配置走哪个模式 ≠ 实际走哪条道: qwenpaw 失败会降级 direct) ----

// SetAIRoute: aiChat 每轮结算时打点; let 参数=direct 时附注 ("降级: brainlink失败" 或空=模式直配)
func (s *State) SetAIRoute(route, note string) {
	s.mu.Lock()
	s.lastRoute, s.lastRouteLet = route, note
	s.lastRouteAt = time.Now()
	s.mu.Unlock()
}

// AIRoute: (链路, 时刻, 附注); route 空 = 服务启动后尚未对话过
func (s *State) AIRoute() (string, time.Time, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lastRoute == "" {
		return "", time.Time{}, ""
	}
	return s.lastRoute, s.lastRouteAt, s.lastRouteLet
}

func (s *State) StartedAt() time.Time { return s.started }
