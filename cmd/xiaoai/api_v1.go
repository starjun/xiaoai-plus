// M9 BrainLink Phase B (2026-11-28): coco(QwenPaw agent)回调音乐控制 API
//
// 铁律 (防幻觉): 只收 keyword 语义字段, 不收 URL —— agent 编不出假音源,
// 全部播放都必须经 PlayOnlineKeyword 走 gomusic 三源真实搜索+P1 评分。
// 门禁: X-Api-Token == config.api_token (空 token = 一律 401, 宁可拒服务不开裸奔)
package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/mac/xiaoai-plus/internal/player"
)

const v1TimeoutSec = 20 // 搜索+推流预算 (实测搜索 0.34s + stream 首包, 20s 绰绰)

func mountV1(mux *http.ServeMux, pl *player.Player, token string) {
	if token == "" {
		log.Printf("[api/v1] api_token 未配置, /api/v1/* 全部拒绝 (config.json 加 api_token 启用)")
		return
	}
	mux.HandleFunc("/api/v1/play", gate(token, v1Play(pl)))
	mux.HandleFunc("/api/v1/stop", gate(token, v1Stop(pl)))
	mux.HandleFunc("/api/v1/status", gate(token, v1Status(pl)))
	log.Printf("admin: /api/v1/{play,stop,status} 已挂载 (X-Api-Token 门禁)")
}

// gate: token 门禁中间件
func gate(token string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Token") != token {
			http.Error(w, `{"error":"unauthorized"}`, 401)
			return
		}
		next(w, r)
	}
}

// POST /api/v1/play {"keyword": "晴天"}  (artist 可选拼进 keyword 搜索)
// 语义与音箱语音口令「在线播放X」完全一致(同一函数), 类目词("粤语歌")自动整单 top20
func v1Play(pl *player.Player) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"POST only"}`, 405)
			return
		}
		var req struct {
			Keyword string `json:"keyword"`
			Artist  string `json:"artist,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":"bad json: `+err.Error()+`"}`, 400)
			return
		}
		kw := strings.TrimSpace(req.Keyword)
		if kw == "" {
			http.Error(w, `{"error":"keyword required"}`, 400)
			return
		}
		if req.Artist != "" {
			kw = req.Artist + " " + kw
		}
		// 外层预算 ctx: 搜索平台偶发慢, 不让 agent 干等超长
		ctx, cancel := contextWithSec(r.Context(), v1TimeoutSec)
		defer cancel()
		if err := pl.PlayOnlineKeyword(ctx, kw); err != nil {
			log.Printf("[api/v1] play %q 失败: %v", kw, err)
			http.Error(w, `{"error":`+jsonString(err.Error())+"}", 500)
			return
		}
		log.Printf("[api/v1] play %q → 已推流 (调方=QwenPaw agent)", kw)
		writeJSON(w, map[string]any{"status": "playing", "keyword": kw})
	}
}

func v1Stop(pl *player.Player) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := contextWithSec(r.Context(), 10)
		defer cancel()
		if err := pl.Stop(ctx); err != nil {
			log.Printf("[api/v1] stop 失败: %v", err)
			http.Error(w, `{"error":`+jsonString(err.Error())+"}", 500)
			return
		}
		log.Printf("[api/v1] stop → 已停播 (调方=QwenPaw agent)")
		writeJSON(w, map[string]any{"status": "stopped"})
	}
}

func v1Status(pl *player.Player) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, pl.Snapshot())
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func contextWithSec(parent context.Context, sec int) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, time.Duration(sec)*time.Second)
}
