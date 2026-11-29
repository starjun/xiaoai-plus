// Package config: xiaoai-plus 配置体系
// 文件: ~/xiaoai_stack/xiaoai-plus/config.json (600, 含 AI key)
// 行为: 文件存在→覆盖默认; 缺失/字段空→用编译期默认(开箱即用, 不 Fatal——配置坏了不杀常驻)
package config

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

type AI struct {
	APIKey  string   `json:"api_key,omitempty"`
	BaseURL string   `json:"base_url"`
	Model   string   `json:"model"`
	Keyword []string `json:"keyword"` // v1 兼容字段(未入场景时场景迁移源)
	Prompt  string   `json:"prompt"`
	// M9 BrainLink Phase A (2026-11-28): 音箱语音 ⇄ QwenPaw console 后台任务通道
	Mode       string `json:"mode"`        // qwenpaw=走本机 console agent; 空/direct=直调 LLM 网关(兼兜底)
	ConsoleURL string `json:"console_url"` // qwenpaw 默认 http://127.0.0.1:8088
	Session    string `json:"session"`     // 独立 speaker 会话, 默认 "speaker" (console 聊天列表可见)
	TimeoutS   int    `json:"timeout_s"`   // 单轮总预算秒, 默认 45

	// AI 选歌专用模型 (2026-11-28 用户指定 GLM-5.3-Flash: 快); 空=跟随 Model
	PickModel string `json:"pick_model,omitempty"`
}

// Scenario: 触发词档案包 (场景=整套词表)
type Scenario struct {
	Name       string            `json:"name"`
	AIKeywords []string          `json:"ai_keywords"`
	WordDict   map[string]string `json:"word_dict"`
	MatchOrder []string          `json:"match_order"`
}

// Confirm: 执行提示音 (earcon) —— 命中我方指令先 TTS 报幕, 耳朵可分辨是谁在处理
type Confirm struct {
	Enabled bool   `json:"enabled"` // 总开关
	Music   string `json:"music"`   // 音乐侧报幕文案
	AI      string `json:"ai"`      // AI 侧报幕文案
}

type Services struct {
	Music bool `json:"music"`
	AI    bool `json:"ai"`
}

type Music struct {
	Sources    []string          `json:"sources"`     // 白名单源
	WordDict   map[string]string `json:"word_dict"`   // 口令 → opvalue
	MatchOrder []string          `json:"match_order"` // 匹配顺序
}

type Stream struct {
	Host string `json:"host"` // 音箱回连地址
	Port int    `json:"port"`
}

// Device: 目标音箱标识 (did/hardware 按用户环境填在私有 config.json, 源码不含个人信息)
type Device struct {
	Did      string `json:"did"`      // miot 数字 id (来自 mina DeviceList.MiDID)
	Hardware string `json:"hardware"` // 型号 (如 S12)
}

// Account: 小米账号保活配置 (M11, 2026-11-29) —— 全部可空, 空则对应层静默禁用
// 安全注: password 明文落 config.json (600) 是协议必然 (登录需原文做 MD5);
// 文件已在 .gitignore 封堵; 所有日志/响应永不回显密码。
type Account struct {
	Username        string `json:"username,omitempty"`         // 小米账号 (手机号/邮箱)
	Password        string `json:"password,omitempty"`         // 登录密码; 空=L2 账密复活跳过
	DingtalkWebhook string `json:"dingtalk_webhook,omitempty"` // 群自定义机器人 webhook (含 access_token)
	DingtalkSecret  string `json:"dingtalk_secret,omitempty"`  // 加签密钥 (未开加签可空)
}

// MusicAPI: 汽水音乐上游凭证 (M13 music-api tab, 2026-11-29) —— soda 源归队的材料来源
// 现状: soda 匿名态双风控 (搜索空 body + PlayAuth 空); sessionid/签名头注入后即归队。
// 保存语义沿 M11.1 账密拍板: 全量替换 + 回显真值 (回填表单), 空字段=清除。
// sessionid/x_helios 同 password: 明文落 config.json (600), 仅供上游验签/账号态重放。
type MusicAPI struct {
	Enabled   bool   `json:"enabled"`              // true=soda 进搜索白名单 (联动 music.sources)
	SessionID string `json:"sessionid,omitempty"`  // 抖音 QR 扫码 sessionid (汽水登录态)
	XHelios   string `json:"x_helios,omitempty"`   // PC 搜索签名 header X-Helios (抓包注入)
	XMedusa   string `json:"x_medusa,omitempty"`   // PC 搜索签名 header X-Medusa
	DeviceID  string `json:"device_id,omitempty"`  // PC 设备标识; 空=运行时随机探测
	InstallID string `json:"install_id,omitempty"` // PC install_id (iid)
	FP        string `json:"fp,omitempty"`         // 指纹 (fp 参数)
}

type Config struct {
	AI     AI     `json:"ai"`
	Music  Music  `json:"music"`
	Stream Stream `json:"stream"`
	Device Device `json:"device"`

	// v2: 管理后台字段
	Services  Services   `json:"services"`        // 服务开关
	Scenarios []Scenario `json:"scenarios"`       // 场景=触发词档案包
	ActiveScn string     `json:"active_scenario"` // 当前激活场景
	Confirm   Confirm    `json:"confirm"`         // 执行提示音 (earcon)

	// M9 BrainLink Phase B (2026-11-28): coco 回调音乐控制 API 的门禁
	APIToken string `json:"api_token,omitempty"` // /api/v1/* 校验 X-Api-Token; 空=该组 API 一律 401

	// M11 账号保活工程 (2026-11-29): L2 账密复活 + L3 钉钉报警的材料
	Account Account `json:"account"`

	// M13 music-api (2026-11-29): 汽水音乐上游凭证 — admin「音乐服务 · Music API」tab 读写
	MusicAPI MusicAPI `json:"music_api"`
}

// 默认值与旧栈 setting.json 口令表对齐 (引擎内置兜底; config.json 可覆盖)
func Default() Config {
	return Config{
		AI: AI{
			BaseURL: "http://106.53.220.204:8080/v1",
			Model:   "GLM-5.3",
			Keyword: []string{"AI"},
			Prompt:  "你是运行在小爱音箱上的语音助手，回答务必简洁（100字以内），口语化，不要输出链接和markdown。",
		},
		Music: Music{
			Sources: []string{"kuwo", "migu"},
		},
		Stream:  Stream{Host: "", Port: 18092}, // Host 空 → main 启动时自动探测本机局域网 IP
		Confirm: Confirm{Enabled: true, Music: "在线音乐", AI: "AI 对话"},
	}
}

// Path: 生产配置路径
func Path() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "xiaoai_stack", "xiaoai-plus", "config.json")
}

// Load: 文件不存在→返回默认+nil 错误 (开源分发友好)
func Load() (Config, error) {
	c := Default()
	p := Path()
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			log.Printf("config: %s 不存在, 用内置默认 (AI key 将取不到,需建文件)", p)
			return c, nil
		}
		return Default(), fmt.Errorf("读取 %s: %w", p, err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return Default(), fmt.Errorf("解析 %s: %w (已回退内置默认)", p, err)
	}
	// confirm 段缺省(旧文件从未写) → 视为默认开;
	// 写过 → 尊重 enabled 原值, 空文案兜默认文案 (防 TTS 静默空报)
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(b, &raw)
	_, hasConfirm := raw["confirm"]
	if !hasConfirm {
		c.Confirm = Default().Confirm
	}
	c = validateWithDefaults(c)
	c = MigrateScenarios(c) // v1→v2: music.word_dict + ai.keyword → scenarios[0]
	return c, nil
}

// Normalize: 外部输入的管理配置的兜底流水线 (admin PUT/其它写入口复用)
// 空 BaseURL/模型/提示词回默认, 无场景自动迁移, 防写进残疾配置后重启即瘸
func Normalize(c Config) Config {
	c = validateWithDefaults(c)
	c = MigrateScenarios(c)
	return c
}

// validateWithDefaults: 字段级兜底, 关键项空则回默认
func validateWithDefaults(c Config) Config {
	d := Default()
	if c.AI.BaseURL == "" {
		c.AI.BaseURL = d.AI.BaseURL
	}
	if c.AI.Model == "" {
		c.AI.Model = d.AI.Model
	}
	if c.AI.Prompt == "" {
		c.AI.Prompt = d.AI.Prompt
	}
	if len(c.Music.Sources) == 0 {
		c.Music.Sources = d.Music.Sources
	}
	if c.Stream.Host == "" {
		c.Stream.Host = d.Stream.Host
	}
	if c.Stream.Port == 0 {
		c.Stream.Port = d.Stream.Port
	}
	if c.Confirm.Music == "" {
		c.Confirm.Music = d.Confirm.Music
	}
	if c.Confirm.AI == "" {
		c.Confirm.AI = d.Confirm.AI
	}
	// M9 BrainLink: qwenpaw 模式缺省兜底 (direct/空为旧默认, 零迁移)
	if c.AI.Mode == "" {
		c.AI.Mode = "direct"
	}
	if c.AI.Mode == "qwenpaw" {
		if c.AI.ConsoleURL == "" {
			c.AI.ConsoleURL = "http://127.0.0.1:8088"
		}
		if c.AI.Session == "" {
			c.AI.Session = "speaker"
		}
		if c.AI.TimeoutS <= 0 {
			c.AI.TimeoutS = 45
		}
	}
	return c
}

// MigrateScenarios: v1(config 无 scenarios) → v2
// 规则: 现 word_dict/可 keyword 表整体打包为"default"场景; services 未写过则视为双开
func MigrateScenarios(c Config) Config {
	if len(c.Scenarios) > 0 {
		return c // 已是 v2
	}
	kw := c.AI.Keyword
	if len(kw) == 0 {
		kw = []string{"AI"}
	}
	c.Scenarios = []Scenario{{
		Name:       "默认",
		AIKeywords: kw,
		WordDict:   c.Music.WordDict,
		MatchOrder: c.Music.MatchOrder,
	}}
	// word_dict 为空(全新装机) → 空场景也合法, 由管理页添加
	c.ActiveScn = "默认"
	// v1 从未写 services 字段 → json 零值 false, 视为双开
	if !c.Services.Music && !c.Services.AI {
		c.Services = Services{Music: true, AI: true}
	}
	// v1 也从未写 confirm → 默认开 (v2 文件的 confirm 缺失由 Load 的 raw 键检测兜)
	c.Confirm = Default().Confirm
	return c
}

// ActiveScenario: 当前激活场景 (找不到时回落第一个并自愈 ActiveScn)
func (c Config) ActiveScenario() Scenario {
	for _, s := range c.Scenarios {
		if s.Name == c.ActiveScn {
			return s
		}
	}
	if len(c.Scenarios) > 0 {
		c.ActiveScn = c.Scenarios[0].Name
		return c.Scenarios[0]
	}
	return Scenario{Name: "默认", AIKeywords: []string{"AI"}, WordDict: map[string]string{}, MatchOrder: []string{}}
}

// SanitizeScenario: 情景重名/空造冲突消解 (新增与重命名用)
func SanitizeScenarios(list []Scenario, active string) ([]Scenario, string) {
	seen := map[string]int{}
	out := make([]Scenario, 0, len(list))
	for _, s := range list {
		s.Name = strings.TrimSpace(s.Name)
		if s.Name == "" {
			s.Name = "场景"
		}
		seen[s.Name]++
		if seen[s.Name] > 1 { // 重名消解: 第2个"默认"→"默认-2"
			s.Name = fmt.Sprintf("%s-%d", s.Name, seen[s.Name])
			seen[s.Name] = 1
		}
		if s.AIKeywords == nil {
			s.AIKeywords = []string{}
		}
		if s.WordDict == nil {
			s.WordDict = map[string]string{}
		}
		if s.MatchOrder == nil {
			s.MatchOrder = []string{}
		}
		out = append(out, s)
	}
	activeOK := false
	for _, s := range out {
		if s.Name == active {
			activeOK = true
			break
		}
	}
	if !activeOK && len(out) > 0 {
		active = out[0].Name
	}
	return out, active
}

// Save: 生成配置文件 (600)
func Save(c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	p := Path()
	if err := os.WriteFile(p, b, 0600); err != nil {
		return err
	}
	return os.Chmod(p, 0600)
}
