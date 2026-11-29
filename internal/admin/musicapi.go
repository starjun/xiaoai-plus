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

// ---- POST /api/musicapi/qr/start: 拉汽水登录二维码 (M13.1) ----
// 返回 {token, qrcode(图片URL), copywriting(官方"用抖音扫码"文案), expire_time}。
// 服务端暂存 QR 会话 cookie, 前端轮询只持 token —— cookie 不出服务端。
func apiMusicAPIQRStart() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", 405)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		res, err := music.QishuiQRStart(ctx)
		if err != nil {
			http.Error(w, "出码失败: "+err.Error(), 502)
			return
		}
		writeJSON(w, res)
	}
}

// ---- GET /api/musicapi/qr/poll?token=xxx: 扫码状态轮询 (M13.1) ----
// status: 1=已扫待手机确认 2=成功; 成功瞬间自动把 sessionid 写入 music_api 配置
// (回显真值, 与手填同制), 前端拿到 saved=true 后刷新表单即见。
func apiMusicAPIQRPoll(st *State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimSpace(r.URL.Query().Get("token"))
		if token == "" {
			http.Error(w, "token required", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		res, err := music.QishuiQRPoll(ctx, token)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		saved := false
		if res.SessionID != "" {
			c := st.Cfg()
			c.MusicAPI.SessionID = res.SessionID
			if err := saveAndSwap(st, c); err == nil {
				saved = true
			}
			res.SessionID = "" // 不回显 (表单刷新从 GET /api/musicapi 拿真值)
		}
		writeJSON(w, map[string]any{
			"status":      res.Status,
			"scan_app_id": res.ScanAppID,
			"saved":       saved,
		})
	}
}
