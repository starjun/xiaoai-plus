// M9 BrainLink (Phase A, 2026-11-28): 音箱语音 ⇄ QwenPaw console 后台任务通道
//
// 设计锚 (console.py 源码级侦察结论):
//   POST {console}/api/console/chat/task {user_id, session_id, timeout, input}
//     → {task_id, timeout}                          [本地实测 3s 完成 PONG 往返]
//   轮询 GET /api/console/chat/task/{task_id} → {status: submitted|running|finished}
//   finished.result = {status, session_id, output[]}
//   output[].type=="reasoning" 是思维链(不播), =="message" 才是正式回复
//   并发 409 = 上一条未完 → POST /api/console/chat/stop?chat_id={session} 停掉重试
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mac/xiaoai-plus/internal/config"
)

type consoleTaskResp struct {
	TaskID string `json:"task_id"`
}

type consoleTaskResult struct {
	Status string `json:"status"` // submitted|running|finished
	Result *struct {
		Status    string `json:"status"` // completed|failed
		SessionID string `json:"session_id"`
		Output    []struct {
			Type    string `json:"type"`
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"result"`
}

// askQwenpaw: 提交 speaker 会话任务并轮询至完成, 返回最终 message 文本。
// onBeep: 每 10s 一次进度回调(累计时长), 供音箱端"还在思考"TTS 托底体验。
func askQwenpaw(ctx context.Context, ai config.AI, q string, onBeep func(elapsed time.Duration)) (string, error) {
	if ai.Mode != "qwenpaw" || ai.ConsoleURL == "" {
		return "", fmt.Errorf("mode 非 qwenpaw 或 console_url 为空")
	}
	base := strings.TrimRight(ai.ConsoleURL, "/")
	payload, _ := json.Marshal(map[string]any{
		"user_id":    ai.Session,
		"session_id": ai.Session,
		"timeout":    ai.TimeoutS + 30, // 服务端守卫略宽于客户端预算
		"input":      []map[string]any{{"content": []map[string]any{{"type": "text", "text": q}}}},
		// M9 Phase B: 音箱是无人值守链路, shell 等工具卡审批会 90s 死等 → 审批级=OFF
		"request_context": map[string]any{"approval_level": "OFF"},
	})

	taskID, err := submitTask(ctx, base, payload, ai.Session)
	if err != nil {
		return "", fmt.Errorf("提交失败: %w", err)
	}

	deadline := time.Now().Add(time.Duration(ai.TimeoutS) * time.Second)
	started := time.Now()
	nextBeep := 10 * time.Second
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(800 * time.Millisecond):
		}
		res, err := pollTask(ctx, base, taskID)
		if err != nil {
			continue // 瞬时轮询失败不致命, 下轮再看
		}
		if res.Status != "finished" {
			if el := time.Since(started); el >= nextBeep && onBeep != nil {
				nextBeep += 10 * time.Second
				onBeep(el)
			}
			continue
		}
		if res.Result == nil {
			return "", fmt.Errorf("task finished 但无 result")
		}
		if res.Result.Status != "completed" {
			msg := "unknown"
			if res.Result.Error != nil && res.Result.Error.Message != "" {
				msg = res.Result.Error.Message
			}
			return "", fmt.Errorf("task %s: %s", res.Result.Status, msg)
		}
		// 取最后一条 assistant 的正式 message (reasoning 思维链不播)
		last := -1
		for i, m := range res.Result.Output {
			if m.Type == "message" && m.Role == "assistant" {
				last = i
			}
		}
		if last < 0 {
			return "", fmt.Errorf("output 无 message 文本")
		}
		var sb strings.Builder
		for _, c := range res.Result.Output[last].Content {
			if c.Type == "text" {
				sb.WriteString(c.Text)
			}
		}
		return sb.String(), nil
	}
	return "", fmt.Errorf("超时 %ds", ai.TimeoutS)
}

// submitTask: 409(上一条未完)时先 stop 旧任务再重试一次, 防同会话互踩卡死
func submitTask(ctx context.Context, base string, payload []byte, session string) (string, error) {
	tid, err := postTask(ctx, base, payload)
	if err == nil {
		return tid, nil
	}
	if !strings.Contains(err.Error(), "409") {
		return "", err
	}
	// 源码支持 chat_id 传 session_id 反查 chat
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost,
		base+"/api/console/chat/stop?chat_id="+url.QueryEscape(session), nil)
	hc := &http.Client{Timeout: 10 * time.Second}
	if r2, e2 := hc.Do(req); e2 == nil {
		io.Copy(io.Discard, r2.Body)
		r2.Body.Close()
	} else {
		log.Printf("[AI] brainlink stop 旧任务失败: %v", e2)
	}
	return postTask(ctx, base, payload)
}

func postTask(ctx context.Context, base string, payload []byte) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		base+"/api/console/chat/task", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := &http.Client{Timeout: 15 * time.Second}
	r, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d: %s", r.StatusCode, truncateForLog(b, 120))
	}
	var tr consoleTaskResp
	if err := json.Unmarshal(b, &tr); err != nil {
		return "", fmt.Errorf("解析 task 响应: %w", err)
	}
	if tr.TaskID == "" {
		return "", fmt.Errorf("task_id 为空")
	}
	return tr.TaskID, nil
}

func pollTask(ctx context.Context, base, taskID string) (*consoleTaskResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		base+"/api/console/chat/task/"+taskID, nil)
	if err != nil {
		return nil, err
	}
	hc := &http.Client{Timeout: 5 * time.Second}
	r, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", r.StatusCode)
	}
	var res consoleTaskResult
	if err := json.NewDecoder(r.Body).Decode(&res); err != nil {
		return nil, err
	}
	return &res, nil
}

func truncateForLog(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "..."
	}
	return string(b)
}

// stripMarkdown: TTS 播报前脱敏 markdown 噪声符号
// (coco 的回复常带 **加粗**/#标题/`代码` — MiNA 会把星号井号读出星号」, 社死)
func stripMarkdown(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	var b strings.Builder
	for _, ln := range strings.Split(s, "\n") {
		t := strings.TrimLeft(strings.TrimSpace(ln), "#> ")
		b.WriteString(t)
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}
