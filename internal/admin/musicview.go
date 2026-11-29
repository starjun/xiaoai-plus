// Package admin: M12 后台改版 — 音乐面数据 API
// /api/player/now    播放器实时快照 (队列/当前曲/循环模式; main 注 pl.Snapshot)
// /api/music/history 播放史时间线 (解析 launchd 日志 "开播:" 行, 倒序)
package admin

import (
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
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

// ---- GET /api/music/history?n=20 ----
// 日志行样例: `2026/11/29 20:25:48 player.go:156: [restore] 开播: 晴天 - 周杰伦 (dur=269s, kuwo)`
// 2026-11-29 皮实性: [tag] 前缀属可变项 (restore/next/...), 正则锚 "开播:" 与尾部 (dur/src)。
var historyRe = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}).*开播: (.+) \(dur=(\d+)s, ?(\w+)\)`)

func apiMusicHistory(deps Deps) http.HandlerFunc {
	type entry struct {
		At     string `json:"at"`     // 2026/11/29 20:25:48
		Song   string `json:"song"`   // 晴天 - 周杰伦
		Sec    int    `json:"sec"`    // 269
		Source string `json:"source"` // kuwo
	}
	return func(w http.ResponseWriter, r *http.Request) {
		n := 20
		if _, err := strconv.Atoi(r.URL.Query().Get("n")); err == nil {
			if v, _ := strconv.Atoi(r.URL.Query().Get("n")); v > 0 && v <= 200 {
				n = v
			}
		}
		out := []entry{}
		if deps.LogFile != "" {
			if b, err := os.ReadFile(deps.LogFile); err == nil {
				lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
				for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
					m := historyRe.FindStringSubmatch(lines[i])
					if m == nil {
						continue
					}
					sec, _ := strconv.Atoi(m[3])
					out = append(out, entry{At: m[1], Song: m[2], Sec: sec, Source: m[4]})
				}
			}
		}
		if out == nil {
			out = []entry{}
		}
		writeJSON(w, map[string]any{"history": out})
	}
}
