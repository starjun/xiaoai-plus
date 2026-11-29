// Package mina: 小米账密登录 serviceLoginAuth2 (M11 L2, 2026-11-29)
//
// 协议 (miservice MiAccount.login 同源, Go 移植):
//   1) GET serviceLogin?sid=mijia 先探 → code!=0 拿 qs/_sign/callback/sid
//   2) POST serviceLoginAuth2 (form): qs/sid/_sign/callback/user/
//      hash=MD5(password).upper → code=0 → userId/passToken/ssecurity/location/nonce
//   3) location 回调收 serviceToken → 完整 auth.json 产物 (与 QR 扫码同构)
//
// 风控组合拳 (70016 教训的工程化对策):
//   - 固定 UA/deviceId/pass_o: 全程沿用本机既有档案 (与 QR 登录/保活同一指纹),
//     不学 miservice 用 fake_useragent 随机换脸 —— 设备一致性是被风控忽略的关键
//   - 熔断: 连续失败 2 次 → 24h 内不再尝试 (防触发账号锁定的暴力探测特征)
package mina

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const loginAuth2URL = passportBase + "/pass/serviceLoginAuth2?_json=true"

var (
	pwdMu          sync.Mutex
	pwdFails       int
	pwdDisabledTill time.Time
)

// PasswordLogin: 账密登出全套新凭据, 产物写 state/auth.json (Passport.path)。
// 返回 sentinel ErrPwdLocked 表示熔断中 (24h)。
func (pp *Passport) PasswordLogin(ctx context.Context, username, password string) (AuthFile, error) {
	var zero AuthFile
	pwdMu.Lock()
	if time.Now().Before(pwdDisabledTill) {
		pwdMu.Unlock()
		return zero, fmt.Errorf("%w (至 %s)", ErrPwdLocked, pwdDisabledTill.Format("15:04"))
	}
	pwdMu.Unlock()

	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return zero, fmt.Errorf("账号或密码未配置")
	}

	af, _ := pp.LoadAuth()
	ensureDeviceIdentity(&af) // 沿用本机既有 UA/deviceId/pass_o 指纹

	// 1) 初探: serviceLogin 拿 qs/_sign/callback (code!=0 = 未登录态, 正常)
	_, raw, err := ppGet(ctx, serviceLoginURL, af.UA, cookieFor(af))
	if err != nil {
		return zero, fmt.Errorf("初探 serviceLogin: %w", err)
	}
	m, err := ppJSON(raw)
	if err != nil {
		return zero, err
	}
	if c := mCode(m); c == 0 {
		return zero, fmt.Errorf("passToken 仍活着 (code=0), 走续期而非账密") // 上层应先走 Refresh
	}
	qs, sid, sign, cb := mStr(m, "qs"), mStr(m, "sid"), mStr(m, "_sign"), mStr(m, "callback")
	if qs == "" || sid == "" || sign == "" {
		return zero, fmt.Errorf("初探缺 qs/sid/_sign (code=%d desc=%s)", mCode(m), mStr(m, "desc"))
	}

	// 2) 账密提交 (form; hash=MD5(password).upper 与 miservice 一致)
	sum := md5.Sum([]byte(password))
	form := url.Values{
		"qs":       {qs},
		"sid":      {sid},
		"_sign":    {sign},
		"callback": {cb},
		"user":     {username},
		"hash":     {strings.ToUpper(hex.EncodeToString(sum[:]))},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		loginAuth2URL, strings.NewReader(form.Encode()))
	if err != nil {
		return zero, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", af.UA)
	req.Header.Set("Cookie", "sdkVersion=3.9; deviceId="+af.DeviceID)
	resp, err := ppHC.Do(req)
	if err != nil {
		return zero, fmt.Errorf("serviceLoginAuth2: %w", err)
	}
	defer resp.Body.Close()
	raw2, err := io.ReadAll(resp.Body)
	if err != nil {
		return zero, err
	}
	m2, err := ppJSON(raw2)
	if err != nil {
		return zero, fmt.Errorf("%w (http=%d)", err, resp.StatusCode)
	}
	if c := mCode(m2); c != 0 {
		pwdMu.Lock()
		pwdFails++
		if pwdFails >= 2 {
			pwdDisabledTill = time.Now().Add(24 * time.Hour)
		}
		pwdMu.Unlock()
		return zero, fmt.Errorf("账密被拒 code=%d desc=%s (第%d次, 熔断线2)", c, mStr(m2, "desc"), pwdFails)
	}

	// 3) 成功 → 填档 + location 回调 + 落盘
	af.UserID = mStr(m2, "userId")
	af.PassToken = mStr(m2, "passToken")
	af.CUserID = mStr(m2, "cUserId")
	af.SSecurity = mStr(m2, "ssecurity")
	af.PSecurity = mStr(m2, "psecurity")
	af.Nonce = mStr(m2, "nonce")
	if af.UserID == "" || af.PassToken == "" {
		return zero, fmt.Errorf("账密 code=0 但响应缺 userId/passToken")
	}
	if err := pp.consumeLocation(ctx, &af, mStr(m2, "location")); err != nil {
		return zero, err
	}
	// ServiceToken 已由 consumeLocation 填; ExpireTime 留 0 由 saveAuth 补 30 天
	if err := pp.saveAuth(af); err != nil {
		return zero, err
	}
	pwdMu.Lock()
	pwdFails = 0
	pwdMu.Unlock()
	return af, nil
}

// ErrPwdLocked: 账密熔断中 sentinel
var ErrPwdLocked = errors.New("账安全熔断中: 连续失败已达上限, 24h 后自动解禁")

// PwdLocked: 当面探熔断态 (面板显示)
func PwdLocked() bool {
	pwdMu.Lock()
	defer pwdMu.Unlock()
	return time.Now().Before(pwdDisabledTill)
}
