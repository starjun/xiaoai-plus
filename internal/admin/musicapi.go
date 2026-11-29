// Package admin: M13 music-api 配置管理面 (2026-11-29)
// 音乐服务第三个 tab「Music API」的后端 — 汽水音乐上游凭证的配置/管理/实测。
//
//	GET  /api/musicapi       回显 music_api 全字段 (真值回填表单, 沿 M11.1 回显拍板)
//	POST /api/musicapi       全量替换 (空字段=清除); enabled 开关联动 music.sources 中的 soda
//	POST /api/musicapi/test  上游连通性三位实测 (discover / pc_search / media_player)
//
// soda 归队语义: enabled=true ⇒ music.sources 增补 "soda" (搜索白名单成员化,
// 流量真正走 music-lib soda 解密链须上游放行即 sessionid/签名头配上); false ⇒ 移除。
package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/mac/xiaoai-plus/internal/music"
)

func apiMusicAPI(st *State) http.HandlerFunc {
	type resp struct {
		Enabled   bool     `json:"enabled"`
		SessionID string   `json:"sessionid"`
		XHelios   string   `json:"x_helios"`
		XMedusa   string   `json:"x_medusa"`
		DeviceID  string   `json:"device_id"`
		InstallID string   `json:"install_id"`
		FP        string   `json:"fp"`
		Sources   []string `json:"sources_now"` // 当前搜索白名单 (enabled 联动的落点)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			c := st.Cfg()
			m := c.MusicAPI
			writeJSON(w, resp{
				Enabled:   m.Enabled,
				SessionID: m.SessionID,
				XHelios:   m.XHelios,
				XMedusa:   m.XMedusa,
				DeviceID:  m.DeviceID,
				InstallID: m.InstallID,
				FP:        m.FP,
				Sources:   c.Music.Sources,
			})
		case http.MethodPost:
			var req struct {
				Enabled   bool   `json:"enabled"`
				SessionID string `json:"sessionid"`
				XHelios   string `json:"x_helios"`
				XMedusa   string `json:"x_medusa"`
				DeviceID  string `json:"device_id"`
				InstallID string `json:"install_id"`
				FP        string `json:"fp"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad json: "+err.Error(), 400)
				return
			}
			c := st.Cfg()
			c.MusicAPI.Enabled = req.Enabled
			c.MusicAPI.SessionID = strings.TrimSpace(req.SessionID)
			c.MusicAPI.XHelios = strings.TrimSpace(req.XHelios)
			c.MusicAPI.XMedusa = strings.TrimSpace(req.XMedusa)
			c.MusicAPI.DeviceID = strings.TrimSpace(req.DeviceID)
			c.MusicAPI.InstallID = strings.TrimSpace(req.InstallID)
			c.MusicAPI.FP = strings.TrimSpace(req.FP)

			// enabled ⇒ soda 进白名单 / 关 ⇒ 出白名单 (保持其余源顺序不动)
			srcs := c.Music.Sources
			out := make([]string, 0, len(srcs)+1)
			for _, s := range srcs {
				if s != "soda" {
					out = append(out, s)
				}
			}
			if req.Enabled {
				// soda 追加在尾: kuwo/migu 有匿名保底, soda 出空结果不饿死播放
				out = append(out, "soda")
			}
			c.Music.Sources = out

			if err := saveAndSwap(st, c); err != nil {
				http.Error(w, err.Error(), errStatus(err))
				return
			}
			writeJSON(w, map[string]any{"ok": true, "sources_now": out})
		default:
			http.Error(w, "method", 405)
		}
	}
}

// apiMusicAPITest: 三位连通实测 — 真实打上游, 只报关键结论不回显凭证/直链。
func apiMusicAPITest(st *State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", 405)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		items := music.QishuiProbe(ctx, st.Cfg().MusicAPI)
		writeJSON(w, map[string]any{"items": items})
	}
}
