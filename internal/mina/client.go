package mina

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MiNA 接口基准 (miservice Py 参考)
const (
	apiBase    = "https://api2.mina.mi.com"
	miHomeUA   = "MiHome/6.0.103 (com.xiaomi.mihome; build:6.0.103.1; iOS 14.4.0) Alamofire/6.0.103 MICO/iOSApp/appStore/6.0.103"
	cookiesFmt = "deviceId=%s; serviceToken=%s; userId=%s"
)

var ErrAuth = errors.New("mina: auth error (token expired, need QR relogin)")

// Client: MiNA HTTP 客户端; deviceID 即 cookie 的 deviceId (轮询/推流按设备覆写)
type Client struct {
	hc       *http.Client
	token    *Token
	deviceID string
}

func NewClient(t *Token, deviceID string) *Client {
	if deviceID == "" {
		deviceID = t.DeviceID
	}
	return &Client{
		hc:    &http.Client{Timeout: 15 * time.Second},
		token: t, deviceID: deviceID,
	}
}

func (c *Client) cookie(deviceID string) string {
	if deviceID == "" {
		deviceID = c.deviceID
	}
	return fmt.Sprintf(cookiesFmt, deviceID, c.token.ServiceToken, c.token.UserID)
}

func requestID() string {
	const cs = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 30)
	for i := range b {
		b[i] = cs[rand.Intn(len(cs))]
	}
	return "app_ios_" + string(b)
}

// do: GET(无 body)/POST(form-urlencoded body)。MiNA 后端只吃 form 参数
// (miservice Py 用 aiohttp data= → x-www-form-urlencoded, 实测 JSON 会 400 Missing deviceId)。
// mina envelope {code:0,...}; code!=0 且 message 含 auth → ErrAuth (供上层重登判定)。
func (c *Client) do(ctx context.Context, u string, payload map[string]any, deviceID string) ([]byte, error) {
	method := http.MethodGet
	var body io.Reader
	if payload != nil {
		method = http.MethodPost
		form := url.Values{}
		form.Set("requestId", requestID()) // Py: mina_request data["requestId"]
		for k, v := range payload {
			form.Set(k, fmt.Sprint(v))
		}
		body = strings.NewReader(form.Encode())
	} else {
		// GET 追加 requestId
		u = u + "&requestId=" + requestID()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", c.cookie(deviceID))
	req.Header.Set("User-Agent", miHomeUA)
	if payload != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("%w: %s %s", ErrAuth, u, resp.Status)
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("mina: http %d %s: %s", resp.StatusCode, u, truncate(raw, 200))
	}
	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &env) == nil && env.Code != 0 {
		if contains(env.Message, "auth") {
			return nil, fmt.Errorf("%w: %s code=%d msg=%s", ErrAuth, u, env.Code, env.Message)
		}
		return nil, fmt.Errorf("mina: %s code=%d msg=%s", u, env.Code, env.Message)
	}
	return raw, nil
}

func truncate(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "..."
	}
	return string(b)
}

func contains(s, sub string) bool {
	if len(s) < len(sub) {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
