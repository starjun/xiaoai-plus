// Package notify 补充: ntfy 推送 (M14, 2026-11-29)
//
// 协议: POST {server}/{topic}, body 即消息正文; JSON 形态可带 title/priority/tags。
// 鉴权: 自建 server 配 token 时 Bearer (Authorization header); 公共 ntfy.sh 匿名可用。
// Sub(订阅): 手机装 ntfy App (iOS/Android) 或 web ui 订阅同一 topic 即收推送。
// 安全注: 公共服务的“访问控制”就是 topic 名本身 — 请用 32+ 位随机串。
// 参考 https://docs.ntfy.sh/publish/ (2026-11-29 调研: X-Title/X-Priority/X-Tags / JSON /poll)
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type Ntfy struct {
	Server string // 如 https://ntfy.sh 或自建 https://ntfy.example.com (不带尾 /)
	Topic  string // 订阅主题
	Token  string // 可选 access token (自建+鉴权时)
}

func (n Ntfy) Enabled() bool { return n.Topic != "" }

func (n Ntfy) base() string {
	s := strings.TrimRight(n.Server, "/")
	if s == "" {
		s = "https://ntfy.sh"
	}
	return s
}

// Send: title=通知标题, text=正文 (纯文本; ntfy 不渲染 markdown)
func (n Ntfy) Send(ctx context.Context, title, text string) error {
	if !n.Enabled() {
		return fmt.Errorf("ntfy 未配置 topic")
	}
	payload := map[string]any{
		"topic":   n.Topic,
		"message": text,
		"title":   title,
		"tags":    []string{"loudspeaker"}, // 音箱图标 📢
		"priority": 4,                       // high
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.base(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if n.Token != "" {
		req.Header.Set("Authorization", "Bearer "+n.Token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("ntfy 网络: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("ntfy HTTP %d", resp.StatusCode)
	}
	return nil
}
