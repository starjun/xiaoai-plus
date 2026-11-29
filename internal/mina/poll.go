package mina

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"
)

// 单路对话轮询 (移植 xiaomusic conversation.get_latest_ask_from_xiaoai, S12 走 userprofile 版)
// 规格: acceptance-m0.md §A10/D6 —— 识别"对话记录无新条目 = 未听见"非故障。
const latestAskAPI = "https://userprofile.mina.mi.com/device_profile/v2/conversation?source=dialogu&hardware=%s&timestamp=%d&limit=2"

// Record: 对话记录 (userprofile 返回 records[0])
type Record struct {
	Time    int64  `json:"time"`
	Query   string `json:"query"`
	Answers []struct {
		TTS struct {
			Text string `json:"text"`
		} `json:"tts"`
	} `json:"answers"`
	Answer string `json:"-"` // 提取后的音箱自答文本 (防回环, C5)
}

// Poller: 按时间戳增量的单设备轮询器
type Poller struct {
	cl       *Client
	hardware string
	deviceID string
	lastTS   int64
	// OnQuery: 新话回调 (time>上次)。阻塞执行; 返回 error 仅记录。
	OnQuery func(r Record) error
	// OnAuthError: 401 ErrAuth 时的自愈钩子 (M10.1)。返回 nil=已续期+热换成功,
	// 轮询立刻重试; 返回错误=自愈失败, 按常规退避 (且回调至多 10 分钟一防风暴)。
	OnAuthError func(ctx context.Context) error

	lastHeal int64 // 上次自愈尝试的 unix 秒 (频控)
}

func NewPoller(cl *Client, hardware, deviceID string) *Poller {
	return &Poller{
		cl: cl, hardware: hardware, deviceID: deviceID,
		lastTS: time.Now().UnixMilli(),
	}
}

// PollOnce: 拉一次; 返回时间升序的新话 0~N 条 (time>上次)。
// 2026-11-28 review 修复: 旧逻辑只取 records[0] —— 连说两句/退避空窗里的
// 话会被静默丢弃 (limit=2 但第二条永远看不见)。现倒序遍历全量 records:
// 米家返回最新在前, 倒序即时间升序, lastTS 逐条推进, 保序不丢不重。
func (p *Poller) PollOnce(ctx context.Context) ([]Record, error) {
	u := fmt.Sprintf(latestAskAPI, p.hardware, time.Now().UnixMilli())
	raw, err := p.cl.do(ctx, u, nil, p.deviceID)
	if err != nil {
		return nil, err
	}
	var env struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("poll envelope decode: %w", err)
	}
	if env.Data == "" {
		return nil, nil
	}
	var inner struct {
		Records []Record `json:"records"`
	}
	if err := json.Unmarshal([]byte(env.Data), &inner); err != nil {
		return nil, fmt.Errorf("poll records decode: %w (%s)", err, truncate([]byte(env.Data), 200))
	}
	var fresh []Record
	for i := len(inner.Records) - 1; i >= 0; i-- { // 倒序 = 时间升序 (records 最新在前)
		r := inner.Records[i]
		if r.Time <= p.lastTS { // 幂等 (D6: 旧话无新不视为故障)
			continue
		}
		if len(r.Answers) > 0 {
			r.Answer = r.Answers[0].TTS.Text
		}
		fresh = append(fresh, r)
		p.lastTS = r.Time // 逐条推进: 回调失败也不重吃 (丢弃优于死循环重放)
	}
	return fresh, nil // len==0 = 无新话 (D6)
}

// Run: 阻塞轮询循环; interval 建议 1s; ctx 取消退出。
// 持久化运行铁律: 瞬时 API 错误(999 风控/3012 网络抖动) 指数退避消化, 绝不让进程因单点错误死亡——
// 2026-11-28 切流事故实锤: code=999 间歇出现, 旧逻辑"一错即退"导致 launchd 崩溃循环 10s 一重拉,
// 用户喊话落在死亡空窗即无响应。退避: 1s→2→4→…封顶 30s, 恢复即续跑。
func (p *Poller) Run(ctx context.Context, interval time.Duration) error {
	tk := time.NewTicker(interval)
	defer tk.Stop()
	var consec int
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tk.C:
			rs, err := p.PollOnce(ctx)
			if err != nil {
				consec++
				// M10.1: 自愈尝试 —— 401 立即触发; 其他错误 (999 风控/网络分区)
				// 连败 3 次后也试一把 (自愈=一次 serviceLogin 全程可逆, 广撒网零风险,
				// 频控 10 分钟防风暴)。实测教训: 自然过期为 401, 肉注入坏 token 是 999。
				if p.OnAuthError != nil && time.Now().Unix()-p.lastHeal > 600 &&
					(errors.Is(err, ErrAuth) || consec >= 3) {
					p.lastHeal = time.Now().Unix()
					if healErr := p.OnAuthError(ctx); healErr == nil {
						consec = 0
						log.Print("[auth自愈] passToken 续期+热换成功, 轮询原地复活")
						continue
					} else {
						log.Printf("[auth自愈] 续期失败 (回落退避, 面板可扫码): %v", healErr)
					}
				}
				wait := time.Second << minn(consec, 5) // 1s→32s 封顶 (注释曾写30s, 实际32s)
				if consec%5 == 1 || consec == 2 {      // 首错+每5次打一行, 不刷屏
					log.Printf("轮询连续失败%d次: %v — 退避%v后重试(进程不死)", consec, err, wait)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(wait):
				}
				continue
			}
			consec = 0
			for _, r := range rs { // 保序逐条回调 (修复: 连说不丢第二条)
				if p.OnQuery == nil {
					break
				}
				if err := p.OnQuery(r); err != nil {
					_ = err // 回调错误不打断轮询
				}
			}
		}
	}
}

func minn(a, b int) int {
	if a < b {
		return a
	}
	return b
}
