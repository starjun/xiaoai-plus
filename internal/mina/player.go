package mina

import (
	"context"
	"encoding/json"
	"fmt"
)

// ubus 推送 (移植 miservice MiNAService): POST /remote/ubus
// 规格: acceptance-m0.md §D1/D2 —— 小米AI音箱 (config.device 指定) 走 ubus 通道。
func (c *Client) ubusRequest(ctx context.Context, deviceID, method, path string, message any, enveloped bool) (json.RawMessage, error) {
	if message == nil {
		message = map[string]any{}
	}
	mb, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"deviceId": deviceID,
		"message":  string(mb),
		"method":   method,
		"path":     path,
	}
	raw, err := c.do(ctx, apiBase+"/remote/ubus", payload, c.deviceID)
	if err != nil {
		return nil, err
	}
	if !enveloped {
		return raw, nil
	}
	// {code:0,data:{code:0,info:"<json>"}}
	var env struct {
		Code int `json:"code"`
		Data struct {
			Code int    `json:"code"`
			Info string `json:"info"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("ubus envelope decode: %w (%s)", err, truncate(raw, 200))
	}
	if env.Code != 0 || env.Data.Code != 0 {
		return raw, fmt.Errorf("ubus %s/%s code=%d/%d (3012型瞬时自愈, 可重试)", method, path, env.Code, env.Data.Code)
	}
	return json.RawMessage(env.Data.Info), nil
}

// TextToSpeech: 音箱说话 (验收: "我在线")
func (c *Client) TTS(ctx context.Context, deviceID, text string) error {
	_, err := c.ubusRequest(ctx, deviceID, "text_to_speech", "mibrain", map[string]any{"text": text}, false)
	return err
}

// PlayURL: 推流播放 (_type=2; S12 不在 _USE_PLAY_MUSIC_API LX 列表, 走 player_play_url)
func (c *Client) PlayURL(ctx context.Context, deviceID, url string, playType int) error {
	_, err := c.ubusRequest(ctx, deviceID, "player_play_url", "mediaplayer",
		map[string]any{"url": url, "type": playType, "media": "app_ios"}, false)
	return err
}

// Stop / Pause / Play: 播放控制
func (c *Client) PlayerAction(ctx context.Context, deviceID, action string) error {
	_, err := c.ubusRequest(ctx, deviceID, "player_play_operation", "mediaplayer",
		map[string]any{"action": action, "media": "app_ios"}, false)
	return err
}

func (c *Client) Stop(ctx context.Context, deviceID string) error {
	return c.PlayerAction(ctx, deviceID, "stop")
}
func (c *Client) Pause(ctx context.Context, deviceID string) error {
	return c.PlayerAction(ctx, deviceID, "pause")
}

// SetVolume: 0-100
func (c *Client) SetVolume(ctx context.Context, deviceID string, volume int) error {
	_, err := c.ubusRequest(ctx, deviceID, "player_set_volume", "mediaplayer",
		map[string]any{"volume": volume, "media": "app_ios"}, false)
	return err
}
