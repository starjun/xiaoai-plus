// Package admin: M12 后台改版 — 音乐面数据 API
// /api/player/now    播放器实时快照 (队列/当前曲/循环模式; main 注 pl.Snapshot)
// /api/music/history 播放史时间线 (解析 launchd 日志 "开播:" 行, 倒序)
// /api/music/history/clear 清空最近播放 (落 state/history.json 时间戳, 日志本体不动)
package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mac/xiaoai-plus/internal/config"
	"github.com/mac/xiaoai-plus/internal/music"
)

// ---- GET /api/player/now ----
// deps.Now 为 nil (播放器未装配/待绑定模式) → 返回空壳, 前端按"空闲"渲染
func apiPlayerNow(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.Now == nil {
			writeJSON(w, map[string]any{"playing": false, "loop": "all", "index": 0, "queue": []any{}})
			return
		}
		writeJSON(w, deps.Now())
	}
}

// ---- 播放史: 日志解析 + 清空时间戳 ----
// 日志行样例: `2026/11/29 20:25:48 player.go:156: [restore] 开播: 晴天 - 周杰伦 (dur=269s, kuwo)`
// 2026-11-29 皮实性: [tag] 前缀属可变项 (restore/next/...), 正则锚 "开播:" 与尾部 (dur/src)。
var historyRe = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}).*开播: (.+) \(dur=(\d+)s, ?(\w+)\)`)

const logTimeLayout = "2006/01/02 15:04:05"

// histStatePath: 清空时间戳落盘位置 (state/ 与 player.json/auth.json 同级, 已 gitignore)
func histStatePath() string {
	return filepath.Join(filepath.Dir(config.Path()), "state", "history.json")
}

// clearedAt: 上次"清空最近播放"的时间点; 无记录返回零值 (=全量展示)
// 比较统一转 time.Time —— 跨年时字符串比较必错, 不走捷径。
func clearedAt() time.Time {
	b, err := os.ReadFile(histStatePath())
	if err != nil {
		return time.Time{}
	}
	var st struct {
		ClearedAt string `json:"cleared_at"`
	}
	if json.Unmarshal(b, &st) != nil {
		return time.Time{}
	}
	t, err := time.ParseInLocation(logTimeLayout, st.ClearedAt, time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

func apiMusicHistory(deps Deps) http.HandlerFunc {
	type entry struct {
		At     string `json:"at"`     // 2026/11/29 20:25:48
		Song   string `json:"song"`   // 晴天 - 周杰伦
		Sec    int    `json:"sec"`    // 269
		Source string `json:"source"` // kuwo
	}
	return func(w http.ResponseWriter, r *http.Request) {
		n := 20
		if v, err := strconv.Atoi(r.URL.Query().Get("n")); err == nil && v > 0 && v <= 200 {
			n = v
		}
		cut := clearedAt()
		out := []entry{}
		if deps.LogFile != "" {
			if b, err := os.ReadFile(deps.LogFile); err == nil {
				lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
				for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
					m := historyRe.FindStringSubmatch(lines[i])
					if m == nil {
						continue
					}
					if ts, err := time.ParseInLocation(logTimeLayout, m[1], time.Local); err == nil && ts.Before(cut) {
						continue // 清空点之前的开播, 不再出现在时间线
					}
					sec, _ := strconv.Atoi(m[3])
					out = append(out, entry{At: m[1], Song: m[2], Sec: sec, Source: m[4]})
				}
			}
		}
		writeJSON(w, map[string]any{"history": out})
	}
}

// ---- POST /api/music/history/clear ----
// 语义: 只置清空戳 (日志文件保留 — /api/logs 页照旧可查历史); 即时生效, 无需重启。
func apiMusicHistoryClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", 405)
		return
	}
	if err := os.MkdirAll(filepath.Dir(histStatePath()), 0o755); err != nil {
		http.Error(w, "state 目录创建失败: "+err.Error(), 500)
		return
	}
	b, _ := json.Marshal(map[string]string{"cleared_at": time.Now().Format(logTimeLayout)})
	if err := os.WriteFile(histStatePath(), b, 0o600); err != nil {
		http.Error(w, "写失败: "+err.Error(), 500)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ---- GET /api/music/search?q=关键词 ----
// 白名单源并行搜索, 返回瘦身候选 (URL/直链不下发前端 — 队列播放走 /stream 动态取链)。
// 前端选中后原样回传 POST /api/queue/add。
// M13: 源白名单热生效 (st 配置快照; 与语音主链同口径)。
func apiMusicSearch(st *State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" {
			http.Error(w, "q required", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		songs := music.Search(ctx, q, music.ActiveSources(st.Cfg().Music.Sources)...)
		// 2026-11-29 统一口径: 与语音主链共用 music.QualityGate 卫生清洗
		// (试听碎片/dur0 黑户/翻唱标签出候选), 后台所见 = 音箱所播。
		clean := music.QualityGate(songs)
		if len(clean) == 0 {
			clean = songs // 清洗全灭 → 退回原始列表, 搜索结果不为空
		}
		// 呈现排序: 歌名全等+歌手锚 > 歌名全等 > 含词 > 其余 (稳定序)。
		// 注意: 这是"人看屏幕挑歌"的展示序 — 语音链的 AI 选歌与此互补,
		// 场景不同故不调 AI Pick (后台本就是人脑在挑)。
		fields := strings.Fields(q)
		qName := fields[0]
		qArtist := strings.Join(fields[1:], "")
		seen := map[string]bool{}
		type cand struct {
			s music.Song
			k int
		}
		var all []cand
		for _, s := range clean {
			key := s.Name + "|" + s.Artist
			if seen[key] {
				continue // 跨源同名同曲去重
			}
			seen[key] = true
			score := 0
			switch {
			case s.Name == qName && (qArtist == "" || strings.Contains(s.Artist, qArtist)):
				score = 3
			case s.Name == qName:
				score = 2
			case strings.Contains(s.Name, qName) || strings.Contains(s.Artist, q):
				score = 1
			}
			all = append(all, cand{s, score})
		}
		// 稳定倒序: 按得分排序, 同分保持源返回次序 (sort.SliceStable)
		sort.SliceStable(all, func(i, j int) bool { return all[i].k > all[j].k })
		out := make([]music.Song, 0, len(all))
		for _, c := range all {
			out = append(out, c.s)
			if len(out) >= 16 {
				break
			}
		}
		writeJSON(w, map[string]any{"songs": out})
	}
}

// ---- POST /api/queue/add ----
// body: {"songs": [完整候选对象(瘦身字段), ...]} — 播放态追加队尾, 空闲态自动起播。
func apiQueueAdd(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.QueueAppend == nil {
			http.Error(w, "播放器不可用 (待绑定模式)", 503)
			return
		}
		var body struct {
			Songs []music.Song `json:"songs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad json: "+err.Error(), 400)
			return
		}
		for i, s := range body.Songs { // 常量护栏: 瘦身候选必带 4 要素
			if s.Name == "" || s.ID == "" || s.Source == "" {
				http.Error(w, fmt.Sprintf("第 %d 首缺 id/name/source — 请重新搜索后添加", i+1), 400)
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := deps.QueueAppend(ctx, body.Songs); err != nil {
			http.Error(w, "入队失败: "+err.Error(), 502)
			return
		}
		writeJSON(w, map[string]any{"ok": true, "added": len(body.Songs)})
	}
}

// ---- POST /api/queue/clear ----
// 清空播放列表 = Stop 语义: 掐播 + 清快照 (B案: 主动叫停不留恢复点)。
func apiQueueClear(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.QueueClear == nil {
			http.Error(w, "播放器不可用 (待绑定模式)", 503)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := deps.QueueClear(ctx); err != nil {
			http.Error(w, "清空失败(音箱侧): "+err.Error(), 502)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	}
}

// ---- POST /api/queue/loop ----
// body: {"mode": "one|all|seq|random"} — 循环模式热切 (SetLoop 内部落快照)。
func apiQueueLoop(deps Deps) http.HandlerFunc {
	var legal = map[string]bool{"one": true, "all": true, "seq": true, "sin": true, "random": true}
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.QueueLoop == nil {
			http.Error(w, "播放器不可用 (待绑定模式)", 503)
			return
		}
		var body struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !legal[body.Mode] {
			http.Error(w, "mode ∈ one/all/seq/sin/random", 400)
			return
		}
		deps.QueueLoop(body.Mode)
		writeJSON(w, map[string]any{"ok": true, "mode": body.Mode})
	}
}
