// Package admin: web 管理后台 — REST API (M7)
// 路由全挂于 stream 同端口的 ServeMux: /admin(页面) /api/*(数据面)
package admin

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mac/xiaoai-plus/internal/config"
	"github.com/mac/xiaoai-plus/internal/mina"
	"github.com/mac/xiaoai-plus/internal/music"
)

// ErrReject: 请求语义错误 (4xx), 区别于内部错误 (5xx)
var ErrReject = errors.New("拒绝")

//go:embed web/admin.html
var webIndex []byte

// adminPage: A案(2026-11-28) 前端零重启 — 运行时读 web/admin.html (config.json 同 repo),
// 文件缺失/为空则回落 embed 版 (纯二进制部署仍有界面)。改前端从此不必重启进程。
func adminPage() []byte {
	p := filepath.Join(filepath.Dir(config.Path()), "internal", "admin", "web", "admin.html")
	if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
		return b
	}
	return webIndex
}

// pageHandler: /admin 嵌入式单页 (零前端依赖, 原型与成品一体)
func pageHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(adminPage())
}

// Deps: Mount 需要的周边 (由 main 传入; 后续可加停/启命令)
type Deps struct {
	LogFile string // launchd StandardOutPath, /api/logs 从此 tail
	// Online(): 设备在线探测 (传 nil 则状态页显示 unknown)
	Online func() bool
	// M10 (2026-11-28): 账号绑定 + 音箱探测
	Passport *mina.Passport // QR 扫码登录器 (auth.json 持有人)
	MinaCl   *mina.Client   // token 热换目标 + 云端设备列表
	// M11 (2026-11-29): watchdog L1 自愈钩子 (main authSelfHeal 双源续期)
	Heal func(ctx context.Context) error
	// M12 (2026-11-29): 后台改版 — 播放态只读导出 (main 注 pl.Snapshot 闭包; nil=播放器不可用)
	Now func() any
	// M12.2 (2026-11-29): 后台队列管理 (main 注 pl 绑定方法; nil=相关 API 关闭)
	QueueAppend func(ctx context.Context, songs []music.Song) error // 追加(空闲态自动起播)
	QueueClear  func(ctx context.Context) error                     // 清空(=Stop, B案语义不留恢复点)
	QueueLoop   func(mode string)                                   // 循环模式 (one/all/seq/sin/random)
}

// Mount: 把管理后台路由挂到既有 mux (单进程单端口)
func Mount(mux *http.ServeMux, st *State, deps Deps) {
	mux.HandleFunc("/admin", pageHandler)
	mux.HandleFunc("/admin/", pageHandler)
	mux.HandleFunc("/api/status", apiStatus(st, deps))
	mux.HandleFunc("/api/ai/models", apiAIModels(st))
	mux.HandleFunc("/api/config", apiConfig(st))
	mux.HandleFunc("/api/services", apiServices(st))
	mux.HandleFunc("/api/scenarios", apiScenarios(st))
	mux.HandleFunc("/api/logs", apiLogs(deps))
	mux.HandleFunc("/api/player/now", apiPlayerNow(deps))
	mux.HandleFunc("/api/music/history", apiMusicHistory(deps))
	mux.HandleFunc("/api/music/history/clear", apiMusicHistoryClear)
	mux.HandleFunc("/api/music/search", apiMusicSearch(st))
	mux.HandleFunc("/api/queue/add", apiQueueAdd(deps))
	mux.HandleFunc("/api/queue/clear", apiQueueClear(deps))
	mux.HandleFunc("/api/queue/loop", apiQueueLoop(deps))
	mux.HandleFunc("/api/aikey", apiAIKey(st)) // M14: AI key 明文回显 (用户拍板可明文; 小眼睛按需拉取)
	mountAuth(mux, authCtx{st: st, pp: deps.Passport, cl: deps.MinaCl, heal: deps.Heal})
	log.Printf("admin: /admin + /api/* 已挂载 (与流服务同端口)")
}

// ---- GET /api/aikey: AI 配置面板“小眼睛”按需拉取 ----
// M14 (2026-11-29) 用户拍板: ai key 可明文显示 — 不再全量拼进 /api/config (GET 仍脱敏),
// 由本端点点对点下发, 前端点击眼睛时才请求。
func apiAIKey(st *State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method", 405)
			return
		}
		writeJSON(w, map[string]string{"key": st.Cfg().AI.APIKey})
	}
}

// ---- GET /api/status ----
type statusResp struct {
	Online     bool            `json:"online"`
	StartedAt  time.Time       `json:"started_at"`
	UptimeSec  int64           `json:"uptime_sec"`
	Services   config.Services `json:"services"`
	ActiveScn  string          `json:"active_scenario"`
	Scenarios  []string        `json:"scenario_names"`
	Stats      Stats           `json:"stats"`
	AIKeyState string          `json:"ai_key_state"`
	AIModel    string          `json:"ai_model"`
	LogicalOK  bool            `json:"logical_ok"`
	AIRoute    string          `json:"ai_route"`     // M14.3: 最近一轮实际链路 qwenpaw|direct|""(未跑)
	AIRouteAgo int64           `json:"ai_route_ago"` // 那一轮距今秒数
	AIRouteLet string          `json:"ai_route_note"` // direct 时附注 (降级原因等)
}

func apiStatus(st *State, deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := st.Cfg()
		names := make([]string, 0, len(c.Scenarios))
		for _, s := range c.Scenarios {
			names = append(names, s.Name)
		}
		resp := statusResp{
			StartedAt:  st.StartedAt(),
			UptimeSec:  int64(time.Since(st.StartedAt()).Seconds()),
			Services:   c.Services,
			ActiveScn:  c.ActiveScenario().Name,
			Scenarios:  names,
			Stats:      st.Stats(),
			AIKeyState: keyState(c),
			AIModel:    c.AI.Model,
		}
		if deps.Online != nil {
			resp.Online = deps.Online()
			resp.LogicalOK = true
		}
		if route, at, note := st.AIRoute(); route != "" {
			resp.AIRoute = route
			resp.AIRouteAgo = int64(time.Since(at).Seconds())
			resp.AIRouteLet = note
		}
		writeJSON(w, resp)
	}
}

// apiAIModels: M14.3 — 用当前 ai 段配置代理 GET {base_url}/models (OpenAI 兼容),
// 供面板「对话模型/选歌模型」datalist 下拉。key 留在后端, 不下发。
func apiAIModels(st *State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := st.Cfg()
		base := strings.TrimRight(c.AI.BaseURL, "/")
		if base == "" || c.AI.APIKey == "" {
			writeJSON(w, map[string]any{"models": []string{}, "error": "base_url/ api key 未配置"})
			return
		}
		creq, err := http.NewRequestWithContext(r.Context(), "GET", base+"/models", nil)
		if err != nil {
			writeJSON(w, map[string]any{"models": []string{}, "error": err.Error()})
			return
		}
		creq.Header.Set("Authorization", "Bearer "+c.AI.APIKey)
		cresp, err := (&http.Client{Timeout: 6 * time.Second}).Do(creq)
		if err != nil {
			writeJSON(w, map[string]any{"models": []string{}, "error": "网关不可达: " + err.Error()})
			return
		}
		defer cresp.Body.Close()
		var payload struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.NewDecoder(cresp.Body).Decode(&payload); err != nil {
			writeJSON(w, map[string]any{"models": []string{}, "error": "网关响应非标准格式: " + err.Error()})
			return
		}
		ids := make([]string, 0, len(payload.Data))
		for _, m := range payload.Data {
			if m.ID != "" {
				ids = append(ids, m.ID)
			}
		}
		sort.Strings(ids)
		writeJSON(w, map[string]any{"models": ids, "error": ""})
	}
}

// ---- GET/PUT /api/config ----
// GET: 全量但脱敏 (api_key 只报状态); PUT: 接受 v2 全量, api_key 空则保留旧值
func apiConfig(st *State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			c := st.Cfg()
			c.AI.APIKey = "" // 绝不下发前端
			writeJSON(w, c)
		case http.MethodPut:
			var c config.Config
			if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
				http.Error(w, "bad json: "+err.Error(), 400)
				return
			}
			if err := saveAndSwap(st, c); err != nil {
				http.Error(w, err.Error(), errStatus(err))
				return
			}
			writeJSON(w, map[string]string{"ok": "saved"})
		default:
			http.Error(w, "method", 405)
		}
	}
}

// errStatus: 语义拒绝=400, 其他(写盘失败等)=500
func errStatus(err error) int {
	if errors.Is(err, ErrReject) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// ---- PUT /api/services: {music:bool, ai:bool} 仅改开关, 其余不动 ----
func apiServices(st *State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			http.Error(w, "method", 405)
			return
		}
		var sv config.Services
		if err := json.NewDecoder(r.Body).Decode(&sv); err != nil {
			http.Error(w, "bad json: "+err.Error(), 400)
			return
		}
		c := st.Cfg()
		c.Services = sv
		if err := saveAndSwap(st, c); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, map[string]any{"ok": true, "services": sv})
	}
}

// ---- GET/PUT /api/scenarios ----
// PUT body: {"active": "名称", "scenarios": [完整场景数组]}
// 场景对象增删改/切换均走此口 (前端整包提交, 后端消解重名+兜底)
func apiScenarios(st *State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			c := st.Cfg()
			writeJSON(w, map[string]any{
				"active":    c.ActiveScn,
				"scenarios": c.Scenarios,
			})
		case http.MethodPut:
			var body struct {
				Active    string            `json:"active"`
				Scenarios []config.Scenario `json:"scenarios"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json: "+err.Error(), 400)
				return
			}
			if len(body.Scenarios) == 0 {
				http.Error(w, "至少保留一个场景", 400)
				return
			}
			list, active := config.SanitizeScenarios(body.Scenarios, body.Active)
			c := st.Cfg()
			c.Scenarios = list
			c.ActiveScn = active
			if err := saveAndSwap(st, c); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			writeJSON(w, map[string]any{"ok": true, "active": active})
		default:
			http.Error(w, "method", 405)
		}
	}
}

// ---- GET /api/logs?n=200&tag=all|music|ai|sys: tail 日志 ----
// M12: tag 过滤 — music=播放链(/queue/开播/拉流/口令), ai=[AI] 触发链, sys=其余系统行
func apiLogs(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.LogFile == "" {
			http.Error(w, "log file 未配置", 500)
			return
		}
		n := 200
		if _, err := fmt.Sscanf(r.URL.Query().Get("n"), "%d", &n); err != nil || n <= 0 || n > 2000 {
			n = 200
		}
		b, err := os.ReadFile(deps.LogFile)
		if err != nil {
			writeJSON(w, map[string]string{"lines": "(日志文件暂无: " + err.Error() + ")"})
			return
		}
		lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
		if tag := r.URL.Query().Get("tag"); tag != "" && tag != "all" {
			keep := make([]string, 0, n)
			for _, l := range lines {
				if matchLogTag(l, tag) {
					keep = append(keep, l)
				}
			}
			lines = keep
		}
		if len(lines) > n {
			lines = lines[len(lines)-n:]
		}
		writeJSON(w, map[string]any{"lines": lines})
	}
}

// matchLogTag: 一行日志与业务 tag 的判定 (子串宽松匹配, 日志措辞演进时好维护)
func matchLogTag(line, tag string) bool {
	switch tag {
	case "music":
		for _, kw := range []string{"开播", "»» stream", "队列", "口令命中", "口令未匹配", "B案 恢复", "[restore]", "[next]", "[prev]", "[选歌]", "叫停"} {
			if strings.Contains(line, kw) {
				return true
			}
		}
		return false
	case "ai":
		return strings.Contains(line, "[AI]")
	case "sys":
		return !matchLogTag(line, "music") && !matchLogTag(line, "ai")
	}
	return true
}

// saveAndSwap: 落盘(600) + 热换 State (引擎/provider 即刻按新配置重建)
// 2026-11-28 review 修复: PUT 是外部输入, 两个防线必须在此收口——
//  1. Normalize 兜底: 半截 body / 零值字段落盘=重启即瘸
//  2. api_key 保留: GET 永不回传 key → PUT 回来的恒空, 直接落盘=把 key 从盘上抹掉
//     (实测复现过: 原样 PUT 一遍, 盘上 key 直接消失, 只剩 State 内存补)
func saveAndSwap(st *State, c config.Config) error {
	// 防线 0 (数据保护): PUT 进来无场景=半截 body/误操作, 不得核平现有词表
	//   (实测教训: 半截 body 会把 2 场景 24 词冲成 1 个空默认; Normalize 只救结构不救数据)
	//   清空/编辑场景走 /api/scenarios (那里有"至少保留一个场景"的独立防线)
	if len(c.Scenarios) == 0 {
		return fmt.Errorf("%w: scenarios 为空 (改场景走 /api/scenarios)", ErrReject)
	}
	c = config.Normalize(c)
	if c.AI.APIKey == "" {
		if old := st.Cfg(); old.AI.APIKey != "" {
			c.AI.APIKey = old.AI.APIKey
		}
	}
	if err := config.Save(c); err != nil {
		return fmt.Errorf("写盘失败: %w", err)
	}
	st.Swap(c)
	log.Printf("admin: 配置热换生效 (active=%s music=%v ai=%v 场景数=%d key=%s)",
		c.ActiveScn, c.Services.Music, c.Services.AI, len(c.Scenarios), keyState(c))
	return nil
}

func keyState(c config.Config) string {
	if len(c.AI.APIKey) == 0 {
		return "未配置"
	}
	return fmt.Sprintf("已配置(len=%d)", len(c.AI.APIKey))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
