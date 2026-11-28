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
		base = "http://106.53.220.204:8080/v1"
	}
	model := c.cfg.Model
	if model == "" {
		model = "GLM-5.3"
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
