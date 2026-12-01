// Package provider: LLM 网关客户端 (M4 / config 化 2026-11-28)
// 配置来源: ~/xiaoai_stack/xiaoai-plus/config.json ai 段 (key 600 权限文件内, 不再借道旧栈)
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/mac/xiaoai-plus/internal/config"
)

type Client struct {
	cfg config.AI
	hc  *http.Client
}

func NewClient(ai config.AI) *Client {
	return &Client{cfg: ai, hc: &http.Client{Timeout: 60 * time.Second}}
}

// Pick: AI 选歌 (2026-11-28 七里香案用户拍板: 不用规则评分器, AI 挑)
// query=用户原话, candidates=已编好号的候选行([N] 歌名|歌手|平台|时长)
// 返回 LLM 原始文本, 由调用方解析序号 (容错在 player 侧)
func (c *Client) Pick(ctx context.Context, query, candidates string) (string, error) {
	if c.cfg.APIKey == "" {
		return "", fmt.Errorf("provider: config.json ai.api_key 未配置")
	}
	base := c.cfg.BaseURL
	if base == "" {
		base = "https://api.deepseek.com/v1" // M14: 示例兜底 (实际以 config.json / 面板配置为准)
	}
	// 选歌模型: 独立配置 (ai.pick_model, 用户指定 GLM-5.3-Flash); 空=退回对话模型
	model := c.cfg.PickModel
	if model == "" {
		model = c.cfg.Model
	}
	if model == "" {
		model = "deepseek-chat"
	}
	sys := "你是音乐点唱台的选曲器。用户说想听的歌，你从候选列表里挑最匹配的那条。" +
		"要点： 歌名与用户说的对得上（含专辑/别名的常见写法）；" +
		"【硬规则】用户话里点名了歌手（如「刘德华的忘情水」「周杰伦的七里香」），那么选中项的歌手必须就是那位，" +
		"绝不许选其他歌手的翻唱/演绎版本；" +
		"时长特别短(≤30s)的试听片段、标题带 女声版/DJ版/live/cover/翻唱 的一律不选。" +
		"只回复选中项的序号数字，1 到 N，不要回复任何其他文字、标点或解释。"
	body, _ := json.Marshal(map[string]any{
		"model":      model,
		"max_tokens": 800,
		"messages": []chatMsg{
			{Role: "system", Content: sys},
			{Role: "user", Content: "用户想点歌:「" + query + "」\n候选列表：\n" + candidates +
				"\n\n哪条最匹配？只回复序号数字。"},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	resp, err := c.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return "", fmt.Errorf("pick llm %d: %s", resp.StatusCode, string(b))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 || out.Choices[0].Message.Content == "" {
		return "", fmt.Errorf("pick llm empty content")
	}
	return out.Choices[0].Message.Content, nil
}

type chatMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Chat: 单轮问答 (M4 简约: 无历史; max_tokens 留足 reasoning+answer)
func (c *Client) Chat(ctx context.Context, query string) (string, error) {
	if c.cfg.APIKey == "" {
		return "", fmt.Errorf("provider: config.json ai.api_key 未配置")
	}
	base := c.cfg.BaseURL
	if base == "" {
		base = "https://api.deepseek.com/v1" // M14: 示例兜底 (实际以 config.json / 面板配置为准)
	}
	model := c.cfg.Model
	if model == "" {
		model = "deepseek-chat"
	}
	prompt := c.cfg.Prompt
	if prompt == "" {
		prompt = config.Default().AI.Prompt
	}
	body, _ := json.Marshal(map[string]any{
		"model":      model,
		"max_tokens":  800,
		"messages": []chatMsg{
			{Role: "system", Content: prompt},
			{Role: "user", Content: query},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	resp, err := c.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return "", fmt.Errorf("llm %d: %s", resp.StatusCode, string(b))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 || out.Choices[0].Message.Content == "" {
		return "", fmt.Errorf("llm empty content")
	}
	return out.Choices[0].Message.Content, nil
}
