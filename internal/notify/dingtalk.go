// Package notify: 外发通知器 (M11 L3, 2026-11-29)
//
// 钉钉群自定义机器人 webhook: https://oapi.dingtalk.com/robot/send?access_token=...
// 开加签时: &timestamp=<ms>&sign=urlencode(base64(hmac-sha256(ts+"\n"+secret)))
// 本包不依赖配置系统 —— 值由 admin/config 注入, 保持纯函数可单测。
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type Dingtalk struct {
	Webhook string // 完整 webhook URL (含 access_token 查询串)
	Secret  string // 加签密钥; 空=明文模式(机器人未开加签)
}

func (d Dingtalk) Enabled() bool {
	return d.Webhook != ""
}

var hc = &http.Client{Timeout: 10 * time.Second}

// sign: 加签 —— hmac-sha256(ts+"\n"+secret) → base64 → urlencode
func (d Dingtalk) sign(ts int64) string {
	mac := hmac.New(sha256.New, []byte(d.Secret))
	mac.Write([]byte(fmt.Sprintf("%d\n%s", ts, d.Secret)))
	return url.QueryEscape(base64.StdEncoding.EncodeToString(mac.Sum(nil)))
}

// Send: markdown 消息 (title=通知栏摘要, text=正文 支持 md 语法)
// errcode!=0 时返回错误 (token 无效/被限流等), 调用方负责日志与频控。
func (d Dingtalk) Send(ctx context.Context, title, text string) error {
	if !d.Enabled() {
		return fmt.Errorf("钉钉未配置 webhook")
	}
	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": title,
			"text":  text,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	u := d.Webhook
	if d.Secret != "" {
		ts := time.Now().UnixMilli()
		u = fmt.Sprintf("%s&timestamp=%d&sign=%s", u, ts, d.sign(ts))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("钉钉网络: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("钉钉响应: %.120s", string(raw))
	}
	if env.ErrCode != 0 {
		return fmt.Errorf("钉钉 errcode=%d %s", env.ErrCode, env.ErrMsg)
	}
	return nil
}
