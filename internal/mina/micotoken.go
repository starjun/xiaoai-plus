// Package mina: ~/.mi.token (micoapi 格式, micli/miservice 生态共享位) 的
// passToken 静默续期 —— M10.1 (2026-11-29)
//
// 背景: serviceToken 短命 (2周~1月), 但同文件里的 passToken 是长效凭据。
// 2026-11-29 401 事故实测验证此通路: serviceLogin(sid=micoapi) 携 passToken
// cookie → code=0 + location/nonce/ssecurity → clientSign(sha1) →
// location&clientSign 收新 serviceToken → 写回 micoapi[1]。
// 全程无密码无扫码, 账号凭据永不离开本机文件。
package mina

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
)

const miServiceLoginURL = passportBase + "/pass/serviceLogin?sid=micoapi&_json=true"

const desktopUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

// RefreshMiToken: 读 micoapi 格式 token 文件, passToken 续期出新 serviceToken,
//原样写回 (PassToken/userId/deviceId 不动), 返回可热换的 Token。
// passToken 本身也失效时返回错误 (上层回落人工扫码)。
func RefreshMiToken(ctx context.Context, path string) (*Token, error) {
	p := expandHome(path)
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("读 %s: %w", p, err)
	}
	var mt miTokenFile
	if err := json.Unmarshal(raw, &mt); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", p, err)
	}
	if mt.PassToken == "" || len(mt.Micoapi) < 2 {
		return nil, fmt.Errorf("%s 缺 passToken/micoapi 结构", p)
	}

	// 1) serviceLogin(sid=micoapi) 携 passToken → location/nonce/ssecurity
	cookies := map[string]string{
		"sdkVersion": "3.9",
		"deviceId":   mt.DeviceID,
		"passToken":  mt.PassToken,
		"userId":     anyToStr(mt.UserID),
		"uLocale":    "zh_CN",
	}
	_, rawJSON, err := ppGet(ctx, miServiceLoginURL, desktopUA, cookies)
	if err != nil {
		return nil, fmt.Errorf("serviceLogin: %w", err)
	}
	m, err := ppJSON(rawJSON)
	if err != nil {
		return nil, err
	}
	if c := mCode(m); c != 0 {
		return nil, fmt.Errorf("passToken 续期被拒 (code=%d desc=%s), 需人工扫码", c, mStr(m, "desc"))
	}
	loc, nonce, ssec := mStr(m, "location"), mStr(m, "nonce"), mStr(m, "ssecurity")
	if loc == "" || nonce == "" || ssec == "" {
		return nil, fmt.Errorf("serviceLogin 响应缺 location/nonce/ssecurity")
	}

	// 2) clientSign = base64(sha1("nonce="+nonce+"&"+ssecurity)) (miservice _securityTokenService 同款)
	nsec := "nonce=" + nonce + "&" + ssec
	sum := sha1.Sum([]byte(nsec))
	clientSign := base64.StdEncoding.EncodeToString(sum[:])
	full := loc + "&clientSign=" + url.QueryEscape(clientSign)
	resp, _, err := ppGet(ctx, full, desktopUA, nil)
	if err != nil {
		return nil, fmt.Errorf("clientSign 回调: %w", err)
	}
	newST := ""
	for _, ck := range resp.Cookies() {
		if ck.Name == "serviceToken" && ck.Value != "" {
			newST = ck.Value
			break
		}
	}
	if newST == "" {
		return nil, fmt.Errorf("回调未下发 serviceToken (http=%d)", resp.StatusCode)
	}

	// 3) 原样写回 (600)
	mt.Micoapi[1] = newST
	b, err := json.MarshalIndent(mt, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(p, b, 0600); err != nil {
		return nil, fmt.Errorf("写回 %s: %w", p, err)
	}
	if err := os.Chmod(p, 0600); err != nil {
		return nil, err
	}
	return &Token{
		DeviceID:     mt.DeviceID,
		UserID:       anyToStr(mt.UserID),
		ServiceToken: newST,
		PassToken:    mt.PassToken,
		Source:       p,
	}, nil
}
