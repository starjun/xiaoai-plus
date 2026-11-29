// Package admin: M12 后台改版 — 音乐面数据 API
// /api/player/now    播放器实时快照 (队列/当前曲/循环模式; main 注 pl.Snapshot)
// /api/music/history 播放史时间线 (解析 launchd 日志 "开播:" 行, 倒序)
// /api/music/history/clear 清空最近播放 (落 state/history.json 时间戳, 日志本体不动)
package admin

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mac/xiaoai-plus/internal/config"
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
