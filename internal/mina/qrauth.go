// Package mina: 小米通行证 QR 扫码登录 (M10, 2026-11-28)
//
// 协议移植自 hanxi/xiaomusic qrcode_login.py (MiJiaAPI): sid=mijia, 米家 App 扫码;
// 所得 serviceToken 直接作 mina cookie —— xiaoai-plus 现役 token 双格式之一即此
// (2026-03 扫码产物跑通至今实测)。登录产物写 state/auth.json, 字段与 xiaomusic
// auth.json 完全同构 (LoadToken 双格式兼容, 音箱 fork 生态可互认)。
//
// 流程: serviceLogin(mijia) → longPolling/loginUrl 得 {loginUrl, lp, qr} →
// 手机米家 App 扫 loginUrl → GET lp (阻塞长轮询) → 携 token 数据回调 →
// GET location 收 serviceToken cookie → 落盘 (600)。
package mina

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	passportBase    = "https://account.xiaomi.com"
	serviceLoginURL = passportBase + "/pass/serviceLogin?_json=true&sid=mijia&_locale=zh_CN"
	loginURLAPI     = passportBase + "/longPolling/loginUrl"
	startMark       = "&&&START&&&"
)

// AuthFile: on-disk auth.json (xiaomusic MiJiaAPI 同构; 多余字段忽略)
type AuthFile struct {
	DeviceID     string `json:"deviceId"`
	UserID       string `json:"userId"`
	PassToken    string `json:"passToken"`
	ServiceToken string `json:"serviceToken"`
	CUserID      string `json:"cUserId"`
	PSecurity    string `json:"psecurity"`
	Nonce        string `json:"nonce"`
	SSecurity    string `json:"ssecurity"`
	UA           string `json:"ua"`
	PassO        string `json:"pass_o"`
	PassInfo     string `json:"passInfo,omitempty"`
	ExpireTime   int64  `json:"expireTime"` // ms, 登录后 +30 天
	SaveTime     int64  `json:"saveTime"`
}

// ToToken: AuthFile → mina.Client 凭据
func (a AuthFile) ToToken() *Token {
	return &Token{
		DeviceID:     a.DeviceID,
		UserID:       a.UserID,
		ServiceToken: a.ServiceToken,
		PassToken:    a.PassToken,
		Source:       "qr-auth.json",
	}
}

// QRSession: 一次扫码会话 (StartQR 产物; WaitQR 消费)
type QRSession struct {
	LoginURL string    `json:"login_url"` // 二维码内容
	LP       string    `json:"-"`          // loginStatus 长轮询地址 (敏感: 只留服务端)
	QR       string    `json:"qr"`         // 小米官方二维码图 URL (base64 前端备胎用)
	StartAt  time.Time `json:"start_at"`
}

// Passport: 扫码登录器。path=auth.json 持久位。
type Passport struct {
	path string
	mu   sync.Mutex // StartQR/WaitQR/Refresh 串行化
	sess *QRSession
}

func NewPassport(authPath string) *Passport {
	return &Passport{path: authPath}
}

// ---- 磁盘态 ----

func (pp *Passport) LoadAuth() (AuthFile, error) {
	var af AuthFile
	raw, err := os.ReadFile(pp.path)
	if err != nil {
		return af, err
	}
	if err := json.Unmarshal(raw, &af); err != nil {
		return af, fmt.Errorf("auth.json 解析: %w", err)
	}
	return af, nil
}

func (pp *Passport) saveAuth(af AuthFile) error {
	af.SaveTime = time.Now().UnixMilli()
	if af.ExpireTime == 0 {
		af.ExpireTime = time.Now().Add(30 * 24 * time.Hour).UnixMilli()
	}
	b, err := json.MarshalIndent(af, "", "  ")
	if err != nil {
		return err
	}
	_ = os.MkdirAll(filepath.Dir(pp.path), 0700)
	if err := os.WriteFile(pp.path, b, 0600); err != nil {
		return err
	}
	return os.Chmod(pp.path, 0600)
}

// AuthStatus: 前端状态摘要 (值全脱敏/派生)
type AuthStatus struct {
	Bound        bool    `json:"bound"`         // auth.json 含 serviceToken
	Exists       bool    `json:"exists"`       // 文件存在
	UserID       string  `json:"user_id"`      // 掩码
	ExpireDays   float64 `json:"expire_days"`  // 剩余天数 (失焦未来=negative)
	HasPassToken bool    `json:"has_pass_token"` // 可静默续期
}

// Status: 读盘摘要
func (pp *Passport) Status() AuthStatus {
	st := AuthStatus{}
	af, err := pp.LoadAuth()
	if err != nil {
		return st
	}
	st.Exists = true
	st.Bound = af.ServiceToken != "" && af.UserID != ""
	st.HasPassToken = af.PassToken != ""
	st.UserID = maskID(af.UserID)
	if af.ExpireTime > 0 {
		st.ExpireDays = time.Until(time.UnixMilli(af.ExpireTime)).Hours() / 24
	}
	return st
}

func maskID(s string) string {
	if len(s) <= 4 {
		return "****"
	}
	return s[:2] + "****" + s[len(s)-2:]
}

// ---- 随机器 ----

func randChars(n int, cs string) string {
	b := make([]byte, n)
	max := big.NewInt(int64(len(cs)))
	for i := range b {
		v, _ := rand.Int(rand.Reader, max)
		b[i] = cs[v.Int64()]
	}
	return string(b)
}

// RandDeviceID16: 16 位随机 deviceId (待绑定模式下的 cookie 占位; 扫码后整体覆换)
func RandDeviceID16() string {
	return randChars(16, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_-")
}

// ensureDeviceIdentity: deviceId/ua/pass_o 三缺补全 (py 属性副作用语义, 就地补齐)
func ensureDeviceIdentity(af *AuthFile) {
	if af.DeviceID == "" {
		af.DeviceID = randChars(16, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_-")
	}
	if af.PassO == "" {
		af.PassO = randChars(16, "0123456789abcdef")
	}
	if af.UA == "" {
		id1 := randChars(40, "0123456789ABCDEF")
		id2 := randChars(32, "0123456789ABCDEF")
		id4 := randChars(40, "0123456789ABCDEF")
		af.UA = fmt.Sprintf("Android-15-11.0.701-Xiaomi-23046RP50C-OS2.0.212.0.VMYCNXM-%s-CN-%s-%s-SmartHome-MI_APP_STORE-%s|%s|%s-64",
			id1, id2, id2, id1, id4, af.PassO)
	}
}

// ---- HTTP 基元 ----

var ppHC = &http.Client{Timeout: 180 * time.Second} // lp 长轮询需大超时, 各阶段用 ctx 收口

// ppGet: 通行证 GET (定制 cookie 回调)
func ppGet(ctx context.Context, u string, ua string, cookies map[string]string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", ua)
	// 注: 不手动设 Accept-Encoding —— 设了会禁用 transport 自动 gzip 解压
	var sb strings.Builder
	for k, v := range cookies {
		if sb.Len() > 0 {
			sb.WriteString("; ")
		}
		sb.WriteString(k + "=" + v)
	}
	req.Header.Set("Cookie", sb.String())
	resp, err := ppHC.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp, nil, err
	}
	return resp, raw, nil
}

// ppJSON: 通行证响应 → &&&START&&& 剥头 → map (未贴 schema, 字段随阶段取)
func ppJSON(raw []byte) (map[string]any, error) {
	s := string(raw)
	s = strings.TrimPrefix(s, startMark)
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil, fmt.Errorf("passport 响应非 JSON: %.120s", s)
	}
	return m, nil
}

func mStr(m map[string]any, k string) string {
	if v, ok := m[k]; ok {
		switch t := v.(type) {
		case string:
			return t
		case float64:
			return fmt.Sprintf("%.0f", t)
		}
	}
	return ""
}

func mCode(m map[string]any) int {
	if v, ok := m["code"].(float64); ok {
		return int(v)
	}
	return -1
}

// cookieFor: serviceLogin 请求的 cookie 组 (有 passToken 带刷新键)
func cookieFor(af AuthFile) map[string]string {
	c := map[string]string{
		"deviceId": af.DeviceID,
		"pass_o":   af.PassO,
		"uLocale":  "zh_CN",
	}
	if af.PassToken != "" {
		c["userId"] = af.UserID
		c["passToken"] = af.PassToken
		c["cUserId"] = af.CUserID
	} else {
		c["passToken"] = "" // py 同款: 显式空值, 服务端按未登录态处理
	}
	return c
}

// ---- 登录三拍 ----

// StartQR: 生成扫码会话。
// passToken 仍有效时短路: 静默刷新并返回 ErrRefreshed。
// ppt deal sentinel var ErrRefreshed
type sentinelRefresh struct{ error }

func (e sentinelRefresh) Error() string { return "refreshed" }

// IsRefreshed: StartQR 短路判定 (passToken 刷新成功, 无需扫码)
func IsRefreshed(err error) bool {
	_, ok := err.(sentinelRefresh)
	return ok
}

var ErrRefreshed error = sentinelRefresh{fmt.Errorf("passToken 刷新成功, 无需扫码")}

func (pp *Passport) StartQR(ctx context.Context) (*QRSession, error) {
	pp.mu.Lock()
	defer pp.mu.Unlock()

	af, _ := pp.LoadAuth()
	ensureDeviceIdentity(&af)

	// serviceLogin: code==0 → passToken 活, 直接刷新流
	resp, raw, err := ppGet(ctx, serviceLoginURL, af.UA, cookieFor(af))
	if err != nil {
		return nil, fmt.Errorf("serviceLogin: %w", err)
	}
	m, err := ppJSON(raw)
	if err != nil {
		return nil, fmt.Errorf("%w (http=%d)", err, resp.StatusCode)
	}
	if c := mCode(m); c == 0 {
		loc := mStr(m, "location")
		if loc == "" {
			return nil, fmt.Errorf("serviceLogin code=0 但无 location")
		}
		if err := pp.consumeLocation(ctx, &af, loc); err != nil {
			return nil, err
		}
		af.SSecurity = mStr(m, "ssecurity")
		af.ExpireTime = time.Now().Add(30 * 24 * time.Hour).UnixMilli()
		if err := pp.saveAuth(af); err != nil {
			return nil, err
		}
		return nil, ErrRefreshed // 短路: 待 WaitQR 上层按此判成功
	}

	// code!=0 → location 参数 → longPolling/loginUrl
	loc := mStr(m, "location")
	if loc == "" {
		return nil, fmt.Errorf("serviceLogin 无 location (code=%d desc=%s)", mCode(m), mStr(m, "desc"))
	}
	q, err := url.ParseQuery(urlFragmentQuery(loc))
	if err != nil {
		return nil, fmt.Errorf("location 解析: %w", err)
	}
	q.Set("theme", "")
	q.Set("bizDeviceType", "")
	q.Set("_hasLogo", "false")
	q.Set("_qrsize", "240")
	q.Set("_dc", fmt.Sprint(time.Now().UnixMilli()))
	_, raw2, err := ppGet(ctx, loginURLAPI+"?"+q.Encode(), af.UA, nil)
	if err != nil {
		return nil, fmt.Errorf("loginUrl: %w", err)
	}
	m2, err := ppJSON(raw2)
	if err != nil {
		return nil, err
	}
	loginURL, lp, qr := mStr(m2, "loginUrl"), mStr(m2, "lp"), mStr(m2, "qr")
	if loginURL == "" || lp == "" {
		return nil, fmt.Errorf("loginUrl 响应缺字段: %s", truncate(raw2, 200))
	}
	// ua/deviceId/pass_o 已生成, 先持久 (扫完前进程意外退出也不丢身份)
	_ = pp.saveAuth(af)
	pp.sess = &QRSession{LoginURL: loginURL, LP: lp, QR: qr, StartAt: time.Now()}
	return pp.sess, nil
}

// urlFragmentQuery: location 形如 https://.../x?qs=...&_sign=...; 取 query 部
func urlFragmentQuery(loc string) string {
	if i := strings.Index(loc, "?"); i >= 0 {
		return loc[i+1:]
	}
	return loc
}

// WaitQR: 阻塞等扫码 (lp 长轮询; 挂 ctx 取消)。成功 → auth.json 落盘。
func (pp *Passport) WaitQR(ctx context.Context) (AuthFile, error) {
	pp.mu.Lock()
	defer pp.mu.Unlock()
	var zero AuthFile
	if pp.sess == nil {
		return zero, fmt.Errorf("无进行中的扫码会话, 先 POST /api/auth/qr/start")
	}
	af, _ := pp.LoadAuth()
	ensureDeviceIdentity(&af)

	_, raw, err := ppGet(ctx, pp.sess.LP, af.UA, nil)
	if err != nil {
		return zero, fmt.Errorf("等扫码: %w", err)
	}
	m, err := ppJSON(raw)
	if err != nil {
		return zero, err
	}
	if c := mCode(m); c != 0 {
		return zero, fmt.Errorf("扫码失败 code=%d desc=%s", c, mStr(m, "desc"))
	}
	loc := mStr(m, "location")
	if loc == "" {
		return zero, fmt.Errorf("loginStatus 无 location")
	}
	af.PSecurity = mStr(m, "psecurity")
	af.Nonce = mStr(m, "nonce")
	af.SSecurity = mStr(m, "ssecurity")
	af.PassToken = mStr(m, "passToken")
	af.UserID = mStr(m, "userId")
	af.CUserID = mStr(m, "cUserId")
	if err := pp.consumeLocation(ctx, &af, loc); err != nil {
		return zero, err
	}
	af.ExpireTime = time.Now().Add(30 * 24 * time.Hour).UnixMilli()
	if err := pp.saveAuth(af); err != nil {
		return zero, err
	}
	pp.sess = nil
	return af, nil
}

// consumeLocation: GET location 回调, 从 Set-Cookie 收 serviceToken
func (pp *Passport) consumeLocation(ctx context.Context, af *AuthFile, loc string) error {
	resp, body, err := ppGet(ctx, loc, af.UA, nil)
	if err != nil {
		return fmt.Errorf("location 回调: %w", err)
	}
	for _, ck := range resp.Cookies() {
		switch ck.Name {
		case "serviceToken":
			af.ServiceToken = ck.Value
		case "yetAnotherServiceToken":
			// 记不存: mina 只吃 serviceToken
		}
	}
	if af.ServiceToken == "" {
		return fmt.Errorf("回调未下发 serviceToken (http=%d body=%.120s)", resp.StatusCode, body)
	}
	return nil
}

// Refresh: passToken 静默续期 (30 天滚动)。token 仍活=成功; 失效=需重扫。
func (pp *Passport) Refresh(ctx context.Context) error {
	pp.mu.Lock()
	defer pp.mu.Unlock()
	af, err := pp.LoadAuth()
	if err != nil {
		return err
	}
	if af.PassToken == "" {
		return fmt.Errorf("无 passToken, 无法静默续期 (重新扫码)")
	}
	ensureDeviceIdentity(&af)
	resp, raw, err := ppGet(ctx, serviceLoginURL, af.UA, cookieFor(af))
	if err != nil {
		return fmt.Errorf("refresh serviceLogin: %w", err)
	}
	m, err := ppJSON(raw)
	if err != nil {
		return fmt.Errorf("%w (http=%d)", err, resp.StatusCode)
	}
	if c := mCode(m); c != 0 {
		return fmt.Errorf("passToken 失效 (code=%d desc=%s), 需重新扫码", c, mStr(m, "desc"))
	}
	loc := mStr(m, "location")
	if err := pp.consumeLocation(ctx, &af, loc); err != nil {
		return err
	}
	af.SSecurity = mStr(m, "ssecurity")
	af.ExpireTime = time.Now().Add(30 * 24 * time.Hour).UnixMilli()
	return pp.saveAuth(af)
}

// Session: 当前扫码会话的展示形 (lp 不出包)
func (pp *Passport) Session() *QRSession {
	pp.mu.Lock()
	defer pp.mu.Unlock()
	if pp.sess == nil {
		return nil
	}
	cp := *pp.sess
	cp.LP = ""
	return &cp
}
