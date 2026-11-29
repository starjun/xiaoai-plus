// Package music: 汽水「抖音扫码登录」链路 (M13.1, 2026-11-29)
// 调型 1:1 平移 qishui-api (authQrcode/authQrcodeStatus, MIT) 的字节 passport 双步流程:
//
//	① GET  api.qishui.com/passport/web/get_qrcode/     → 二维码 URL + token (响应 Set-Cookie 记存会话)
//	② POST api.qishui.com/passport/web/check_qrconnect/ → 轮询扫码状态; 确认后 Set-Cookie 含 sessionid
//
// 用户操作: 手机汽水音乐 App「我的-登录」/扫码图标 → 扫码 → 确认 → sessionid 自动入库。
// QR 会话 cookie (get_qrcode 下发的 qishui-check 等) 需在 check 时回带 —— 服务端暂存 tocken→cookie,
// 条目 5 分钟自清 (二维码本体 ~100s 有效期, 留裕量)。
package music

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	qishuiPassportUA     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120 Safari/537.36"
	qishuiPassportAid    = "386088"
	qishuiPassportIID    = "27960026095955" // qishui-api PASSPORT_FIXED 公开 iid
	qishuiPassportJssdkV = "2.4.13"
	qishuiPassportNext   = "https://api.qishui.com"
	qrSessionTTL         = 5 * time.Minute
)

// QR 会话暂存 (token → get_qrcode 下发的 cookie 串; 家用单用户规模)
var (
	qrMu       sync.Mutex
	qrSessions = map[string]qrSession{}
)

type qrSession struct {
	cookie  string
	expires time.Time
}

func qrRemember(token, cookie string) {
	qrMu.Lock()
	defer qrMu.Unlock()
	for k, v := range qrSessions { // 顺手清理过期条目
		if time.Now().After(v.expires) {
			delete(qrSessions, k)
		}
	}
	qrSessions[token] = qrSession{cookie: cookie, expires: time.Now().Add(qrSessionTTL)}
}

func qrCookie(token string) string {
	qrMu.Lock()
	defer qrMu.Unlock()
	s, ok := qrSessions[token]
	if !ok || time.Now().After(s.expires) {
		return ""
	}
	return s.cookie
}

// cookieHeaderFromSetCookies: Set-Cookie 值列表 → "name=value; ..." 请求头串 (qishui-api 同名函数语义)
func cookieHeaderFromSetCookies(h http.Header) string {
	parts := []string{}
	for _, raw := range h.Values("Set-Cookie") {
		if kv := strings.SplitN(raw, ";", 2); len(kv) > 0 && strings.TrimSpace(kv[0]) != "" {
			parts = append(parts, strings.TrimSpace(kv[0]))
		}
	}
	return strings.Join(parts, "; ")
}

// sessionIDFromSetCookies: 从 Set-Cookie 里提 sessionid (成功确认的瞬间这里有货)
func sessionIDFromSetCookies(h http.Header) string {
	for _, raw := range h.Values("Set-Cookie") {
		low := strings.ToLower(raw)
		if i := strings.Index(low, "sessionid="); i >= 0 {
			rest := raw[i+len("sessionid="):]
			for j := 0; j < len(rest); j++ { // 截到分隔符
				if rest[j] == ';' || rest[j] == ',' || rest[j] == ' ' {
					return rest[:j]
				}
			}
			return rest
		}
	}
	return ""
}

// QRStartResult: 出码结果 (qrcode 为字节 CDN 图片 URL, 前端 <img> 直引)
type QRStartResult struct {
	Token       string `json:"token"`
	QRCode      string `json:"qrcode"`
	QRIndexURL  string `json:"qrcode_index_url,omitempty"`
	ExpireTime  int64  `json:"expire_time"`
	WebName     string `json:"web_name"`
	CopyWriting string `json:"copywriting"` // 官方引导文案 (含"抖音"字样)
	// 2026-11-29 实测: 字节扫码确认落地页 (bff-pc.qishui.com/ucenter_web/app/sdk-next)
	// 已 404, 手机扫码打不开 → 前端据此提示降级 (手动 sessionid)。
	LandingDown bool `json:"landing_down,omitempty"`
}

// QishuiQRStart: 调 get_qrcode 拉登录二维码。
func QishuiQRStart(ctx context.Context) (*QRStartResult, error) {
	q := url.Values{}
	for k, v := range map[string]string{
		"passport_jssdk_version": qishuiPassportJssdkV,
		"passport_jssdk_type":    "normal",
		"is_from_ttaccountsdk":   "1",
		"aid":                    qishuiPassportAid,
		"next":                   qishuiPassportNext,
		"need_logo":              "false",
		"need_short_url":         "false",
		"need_logo_":             "", // 占位无字段
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	q.Set("is_new_login", "1")
	hc := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		qishuiPCHost+"/passport/web/get_qrcode/?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", qishuiPassportUA)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get_qrcode HTTP %d", resp.StatusCode)
	}
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("get_qrcode body: %w", err)
	}
	data := raw
	if d, ok := raw["data"].(map[string]any); ok && d != nil { // authQrData: data 优先
		data = d
	}
	gs := func(k string) string { v, _ := data[k].(string); return v }
	gi := func(k string) int64 { v, _ := data[k].(float64); return int64(v) }
	// 2026-11-29 实测: copywriting 实际是「JSON 文本字符串」{desc,title,page_title},
	// 含 [color=red]…[/] BBCode —— 双形态解包后取 desc 并净化。
	cw := ""
	if cwObj, ok := data["copywriting"].(map[string]any); ok {
		cw, _ = cwObj["desc"].(string)
	} else if raw, ok := data["copywriting"].(string); ok {
		if strings.HasPrefix(strings.TrimSpace(raw), "{") {
			var m map[string]any
			if json.Unmarshal([]byte(raw), &m) == nil {
				cw, _ = m["desc"].(string)
			}
		}
		if cw == "" {
			cw = raw
		}
	}
	if cw != "" {
		for _, junk := range []string{"[color=red]", "[/]", "[red]", "[b]", "[/b]"} {
			cw = strings.ReplaceAll(cw, junk, "")
		}
	}
	out := &QRStartResult{
		Token:       gs("token"),
		QRCode:      gs("qrcode"),
		QRIndexURL:  gs("qrcode_index_url"),
		ExpireTime:  gi("expire_time"),
		WebName:     gs("web_name"),
		CopyWriting: cw,
	}
	if out.Token == "" || out.QRCode == "" {
		return nil, fmt.Errorf("get_qrcode 缺 token/qrcode (body 结构异常)")
	}
	// 2026-11-29 前置探测: 手机扫码打开的确认落地页若 404, 出码也没用 — 标记让前端降级提示。
	if out.QRIndexURL != "" {
		preq, perr := http.NewRequestWithContext(ctx, http.MethodGet, out.QRIndexURL, nil)
		if perr == nil {
			preq.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 13) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120 Mobile Safari/537.36")
			if pres, pderr := (&http.Client{Timeout: 4 * time.Second}).Do(preq); pderr == nil {
				_ = pres.Body.Close()
				if pres.StatusCode == http.StatusNotFound {
					out.LandingDown = true
				}
			}
		}
	}
	qrRemember(out.Token, cookieHeaderFromSetCookies(resp.Header))
	return out, nil
}

// QRPollResult: 扫码状态 (SessionID 仅确认成功瞬间非空 —— 是成功判据)
type QRPollResult struct {
	Status    string `json:"status"` // 字节语义: 1=已扫待确认 2=确认成功 其他=等待/过期
	ScanAppID int64  `json:"scan_app_id,omitempty"`
	SessionID string `json:"sessionid,omitempty"`
}

// QishuiQRPoll: 调 check_qrconnect 轮询; 确认成功时返回 sessionid。
// 判据用「sessionid 非空」而非 status 字面值 (最强信号, 与 qishui-api extractSessionIdFromSetCookie 同源)。
func QishuiQRPoll(ctx context.Context, token string) (*QRPollResult, error) {
	cookie := qrCookie(token)
	if cookie == "" {
		return nil, fmt.Errorf("二维码会话不存在或已过期 — 重新生成")
	}
	q := url.Values{}
	for k, v := range map[string]string{
		"passport_jssdk_version": qishuiPassportJssdkV,
		"passport_jssdk_type":    "normal",
		"is_from_ttaccountsdk":   "1",
		"aid":                    qishuiPassportAid,
		"iid":                    qishuiPassportIID,
	} {
		q.Set(k, v)
	}
	form := url.Values{}
	form.Set("need_logo", "false")
	form.Set("need_short_url", "false")
	form.Set("is_frontier", "true")
	form.Set("token", token)
	form.Set("is_new_login", "1")
	form.Set("next", qishuiPassportNext)

	hc := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		qishuiPCHost+"/passport/web/check_qrconnect/?"+q.Encode(),
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", qishuiPassportUA)
	req.Header.Set("Cookie", cookie)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("check_qrconnect HTTP %d", resp.StatusCode)
	}
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("check_qrconnect body: %w", err)
	}
	data := raw
	if d, ok := raw["data"].(map[string]any); ok && d != nil {
		data = d
	}
	gs := func(k string) string { v, _ := data[k].(string); return v }
	gi := func(k string) int64 { v, _ := data[k].(float64); return int64(v) }
	out := &QRPollResult{
		Status:    gs("status"),
		ScanAppID: gi("scan_app_id"),
	}
	if sid := sessionIDFromSetCookies(resp.Header); sid != "" {
		out.SessionID = sid
		out.Status = "2"
	}
	return out, nil
}
