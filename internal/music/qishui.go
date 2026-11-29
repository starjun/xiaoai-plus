// Package music: 汽水音乐上游连通性探测 (M13 music-api, 2026-11-29)
// 请求调型 1:1 平移自 qishui-api (github.com/guowenye/qishui-api, MIT) 的已验证实现:
//
//	Luna App 通道: POST https://beta-luna.douyin.com/luna/*   UA "Luna/19.1.0 Android"
//	Luna PC  通道: GET  https://api.qishui.com/luna/pc/*       UA "LunaPC/3.0.0(290101097)" + X-Helios/X-Medusa
//
// 三位探测 (逐项独立, 前项失败不阻断后项):
//
//	① discover   匿名发现页 —— 验证「不带任何凭证也能拿曲库结构」(电台/歌单兜底通路)
//	② pc search  PC 搜索 —— 验证签名头/设备参数注入后「具体歌名搜索」是否放行
//	③ media-player 播放信息 —— 从②命中曲目实测「加密直链 + spade_a + PlayAuth」字段存在性
//
// 定位: admin「音乐服务 · Music API」tab 的连通性实测按钮; 亦是 soda 源归队后的客户端雏形
// (归队后搜索/取链即这三步的常驻化, 解密复用既有 music-lib soda.DecryptAudio)。
package music

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mac/xiaoai-plus/internal/config"
)

const (
	qishuiLunaHost = "https://beta-luna.douyin.com"
	qishuiPCHost   = "https://api.qishui.com"
	qishuiUAApp    = "Luna/19.1.0 Android"
	qishuiUAPC     = "LunaPC/3.0.0(290101097)"
	qishuiPCAid    = "386088" // luna_pc 公开 aid (qishui-api pcSearchParams, 2026-07 版)
	qishuiProbeKW  = "周杰伦"
)

// ProbeItem: 单项探测结论 (OK=上游放行; Detail 只报结构/关键码, 不回显凭证或直链)
type ProbeItem struct {
	Name   string `json:"name"` // discover / pc_search / media_player
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	MS     int64  `json:"ms"`
}

// QishuiProbe: 用已保存的 music_api 凭证对汽水上游做三位实测。
// 耗时预算: 每项独立 8s 超时, 总 ≤24s; 由 admin API 层统管 context。
func QishuiProbe(ctx context.Context, c config.MusicAPI) []ProbeItem {
	items := []ProbeItem{}
	hc := &http.Client{Timeout: 8 * time.Second}

	// ① 匿名 Luna 发现页 (sessionid 配置了则顺带登录态旁证)
	{
		start := time.Now()
		body, status, err := postJSON(ctx, hc, qishuiLunaHost+"/luna/discover",
			map[string]any{"first_request": true}, qishuiUAApp, cookieOf(c.SessionID))
		it := ProbeItem{Name: "discover", MS: msSince(start)}
		switch {
		case err != nil:
			it.Detail = "网络不通: " + err.Error()
		case status != http.StatusOK:
			it.Detail = fmt.Sprintf("HTTP %d", status)
		default:
			if len(body) == 0 {
				// 2026-11-29 实测: 无签名头时这种行为为常态 (200+0字节) — 匿名搜索软风控
				it.Detail = "200 空 body — 匿名搜索风控 (配置 X-Helios/X-Medusa 或 sessionid 后复测)"
				items = append(items, it)
				break
			}
			var v map[string]any
			_ = json.Unmarshal(body, &v)
			switch {
			case upstreamErr(v) != "":
				it.Detail = "上游拒绝: " + upstreamErr(v)
			case len(v) == 0:
				it.Detail = "200 但空 body (匿名风控迹象)"
			default:
				it.OK = true
				it.Detail = anonOrSess(c) + "发现页结构正常, 电台/歌单兜底通路在"
			}
		}
		items = append(items, it)
	}

	// ② PC 搜索 (X-Helios/X-Medusa 注入 + luna_pc 公开参数表)
	trackID := ""
	{
		start := time.Now()
		body, status, err := getJSON(ctx, hc, pcSearchURL(c), qishuiUAPC, pcHeaders(c))
		it := ProbeItem{Name: "pc_search", MS: msSince(start)}
		switch {
		case err != nil:
			it.Detail = "网络不通: " + err.Error()
		case status != http.StatusOK:
			it.Detail = fmt.Sprintf("HTTP %d (无签名头常态 403, 需配置 X-Helios)", status)
		default:
			var v map[string]any
			_ = json.Unmarshal(body, &v)
			switch {
			case len(body) == 0:
				// 2026-11-29 实测: 无签名头时此行为常态 (200+0字节) — 匿名搜索软风控
				it.Detail = "200 空 body — 匿名搜索风控 (配置 X-Helios/X-Medusa 或 sessionid 后复测)"
			case upstreamErr(v) != "":
				it.Detail = "上游拒绝: " + upstreamErr(v)
			default:
				trackID, _ = findKey(v, "track_id").(string)
				hits, _ := countTracks(v)
				if trackID == "" {
					it.Detail = "放行但未取到 track_id (结构变化或 0 结果)"
				} else {
					it.OK = true
					it.Detail = fmt.Sprintf("命中曲库 (%d 首), 首曲 track_id=%s", hits, trackID)
				}
			}
		}
		items = append(items, it)
	}

	// ③ media-player: 播放信息 (加密直链/spade_a/PlayAuth 字段存在性)
	{
		start := time.Now()
		it := ProbeItem{Name: "media_player", MS: msSince(start)}
		if trackID == "" {
			it.Detail = "跳过 — 依赖 pc_search 命中 (qishui-api 实证: 该接口走曲目 id)"
		} else {
			body, status, err := postJSON(ctx, hc, qishuiLunaHost+"/luna/media-player",
				map[string]any{"media_id": trackID, "media_type": "track", "queue_type": "",
					"enable_refresh_api": false, "enable_dash": true},
				qishuiUAApp, cookieOf(c.SessionID))
			switch {
			case err != nil:
				it.Detail = "网络不通: " + err.Error()
			case status != http.StatusOK:
				it.Detail = fmt.Sprintf("HTTP %d", status)
			default:
				var v map[string]any
				_ = json.Unmarshal(body, &v)
				if msg := upstreamErr(v); msg != "" {
					it.Detail = "上游拒绝: " + msg
					break
				}
				found := []string{}
				for _, k := range []string{"url_player_info", "main_url", "spade_a", "play_auth"} {
					if findKey(v, k) != nil {
						found = append(found, k)
					}
				}
				if len(found) == 0 {
					it.Detail = "放行但缺播放字段 (匿名态常态: PlayAuth 绑账号)"
				} else {
					it.OK = true
					seg := "加密直链与密钥字段在: " + strings.Join(found, ", ")
					if c.SessionID == "" {
						seg += " (建议补 sessionid 走账号态)"
					}
					it.Detail = seg
				}
			}
		}
		items = append(items, it)
	}
	return items
}

// ---- 内部: 请求小件 ----

func cookieOf(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	return "sessionid=" + sessionID
}

func anonOrSess(c config.MusicAPI) string {
	if c.SessionID != "" {
		return "登录态(sessionid): "
	}
	return "匿名: "
}

func msSince(start time.Time) int64 { return time.Since(start).Milliseconds() }

// upstreamErr: 提取上游统一错误体 {"code":≠0,"message":...} 的可读码
func upstreamErr(v map[string]any) string {
	if v == nil {
		return ""
	}
	code, _ := v["code"].(string)
	if code == "" {
		if f, ok := v["code"].(float64); ok && f != 0 {
			code = fmt.Sprintf("%v", int64(f))
		}
	}
	if code == "" || code == "0" {
		return ""
	}
	msg, _ := v["message"].(string)
	return code + " " + msg
}

// findKey: 深度优先在任意 JSON 树里找第一个匹配 key 的值 (探通用结构, 不猜死路径)
func findKey(v any, key string) any {
	switch t := v.(type) {
	case map[string]any:
		if val, ok := t[key]; ok {
			return val
		}
		for _, val := range t {
			if r := findKey(val, key); r != nil {
				return r
			}
		}
	case []any:
		for _, val := range t {
			if r := findKey(val, key); r != nil {
				return r
			}
		}
	}
	return nil
}

// countTracks: 粗统计树里 track_id 出现次数 (表层热度)
func countTracks(v any) (int, bool) {
	return countKey(v, "track_id")
}

func countKey(v any, key string) (int, bool) {
	n := 0
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case map[string]any:
			for k, val := range t {
				if k == key {
					n++
				}
				walk(val)
			}
		case []any:
			for _, val := range t {
				walk(val)
			}
		}
	}
	walk(v)
	return n, n > 0
}

// pcSearchURL: 1:1 平移 qishui-api pcSearchParams 公开参数表
func pcSearchURL(c config.MusicAPI) string {
	randDev := func() string { // 19 位数字串, < MaxInt64 (qishui-api 同语义: 运行时随机)
		return fmt.Sprintf("%019d", rand.Int63n(9_000_000_000_000_000_000))
	}
	devID := c.DeviceID
	if devID == "" {
		devID = randDev()
	}
	iid := c.InstallID
	if iid == "" {
		iid = randDev()
	}
	q := url.Values{}
	for k, v := range map[string]string{
		"aid":             qishuiPCAid,
		"app_name":        "luna_pc",
		"region":          "cn",
		"geo_region":      "cn",
		"os_region":       "cn",
		"sim_region":      "",
		"device_id":       devID,
		"cdid":            "",
		"iid":             iid,
		"version_name":    "3.0.0",
		"version_code":    "30000000",
		"channel":         "official",
		"build_mode":      "master",
		"network_carrier": "",
		"ac":              "wifi",
		"tz_name":         "Asia/Shanghai",
		"resolution":      "",
		"device_platform": "windows",
		"device_type":     "Windows",
		"os_version":      "Windows 11",
		"fp":              firstNonEmpty(c.FP, devID),
		"q":               qishuiProbeKW,
		"cursor":          "0",
		"search_id":       "",
		"search_method":   "input",
		"debug_params":    "",
		"from_search_id":  "",
		"search_scene":    "",
	} {
		q.Set(k, v)
	}
	return qishuiPCHost + "/luna/pc/search/track?" + q.Encode()
}

func pcHeaders(c config.MusicAPI) map[string]string {
	h := map[string]string{}
	if c.XHelios != "" {
		h["X-Helios"] = c.XHelios
	}
	if c.XMedusa != "" {
		h["X-Medusa"] = c.XMedusa
	}
	return h
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// postJSON / getJSON: 极简 JSON 拉取 (返回 body/status, 上游错误不吞由调用方解读)
func postJSON(ctx context.Context, hc *http.Client, rawURL string, payload any,
	ua string, cookie string) ([]byte, int, error) {
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(b))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", ua)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return body, resp.StatusCode, err
}

func getJSON(ctx context.Context, hc *http.Client, rawURL string, ua string,
	headers map[string]string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", ua)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return body, resp.StatusCode, err
}
