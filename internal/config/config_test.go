// Package config 测试: v1→v2 场景迁移 + 重名消解 (M7)
package config

import (
	"reflect"
	"testing"
)

func v1() Config {
	return Config{
		AI: AI{Keyword: []string{"AI"}},
		Music: Music{
			WordDict:   map[string]string{"云音乐": "online_play", "下一首": "next"},
			MatchOrder: []string{"下一首", "云音乐"},
		},
	}
}

func TestMigrateScenarios(t *testing.T) {
	c := MigrateScenarios(v1())
	if len(c.Scenarios) != 1 {
		t.Fatalf("场景数=%d want 1", len(c.Scenarios))
	}
	s := c.Scenarios[0]
	if s.Name != "默认" || len(s.AIKeywords) != 1 || s.AIKeywords[0] != "AI" {
		t.Fatalf("默认场景坏: %+v", s)
	}
	if !reflect.DeepEqual(s.WordDict["云音乐"], "online_play") || len(s.MatchOrder) != 2 {
		t.Fatalf("词表迁移丢: %+v", s)
	}
	if c.ActiveScn != "默认" {
		t.Fatalf("active=%q", c.ActiveScn)
	}
	if !c.Services.Music || !c.Services.AI {
		t.Fatal("v1 存量应视为双开")
	}
	// 幂等: 二次迁移不动
	c2 := MigrateScenarios(c)
	if len(c2.Scenarios) != 1 || c2.Scenarios[0].Name != "默认" {
		t.Fatalf("幂等破坏: %+v", c2.Scenarios)
	}
}

func TestMigrateKeepsExplicitServices(t *testing.T) {
	// 已写 services=false,false 的存量 (双关) 不应被迁移改写 —— 但 v1 判据是 scenarios 为空,
	// 极端场景: 双关+无 scenarios. 这里按产品决策: v1 迁移前提是旧文件, 旧文件没这个组合, 只验 v2 保持
	c := MigrateScenarios(Config{Scenarios: []Scenario{{Name: "x"}}, Services: Services{}})
	if c.Services.Music || c.Services.AI {
		t.Fatal("v2 双关被改写")
	}
}

func TestActiveScenarioSelfHeal(t *testing.T) {
	c := v1()
	c.Scenarios = []Scenario{{Name: "a", WordDict: map[string]string{}, MatchOrder: []string{}}, {Name: "b"}}
	c.ActiveScn = "不存在"
	if got := c.ActiveScenario().Name; got != "a" {
		t.Fatalf("自愈回落=%q want a", got)
	}
}

func TestSanitizeScenariosDedup(t *testing.T) {
	list := []Scenario{{Name: " 默认 "}, {Name: "默认"}, {Name: ""}}
	out, active := SanitizeScenarios(list, "默认-2")
	if out[0].Name != "默认" || out[1].Name != "默认-2" || out[2].Name != "场景" {
		t.Fatalf("消解错: %q %q %q", out[0].Name, out[1].Name, out[2].Name)
	}
	// "默认-2" 是外露名还是消解产物不保证, 但 active 必须指向存在的
	if active != out[1].Name {
		t.Fatalf("active=%q want %q", active, out[1].Name)
	}
}

func TestSanitizeScenariosNilFields(t *testing.T) {
	out, _ := SanitizeScenarios([]Scenario{{Name: "s"}}, "s")
	s := out[0]
	if s.AIKeywords == nil || s.WordDict == nil || s.MatchOrder == nil {
		t.Fatal("nil 字段未兜底, 前端/引擎会踩空")
	}
}

// 2026-11-28 review 回归: 零值/半截 PUT 不得产出残疾配置
func TestNormalizeRescuesZeroConfig(t *testing.T) {
	c := Normalize(Config{}) // 裸 PUT 传 {} 的极端等价
	if c.AI.BaseURL == "" || c.AI.Model == "" || c.AI.Prompt == "" {
		t.Fatal("零值 AI 未被默认救回")
	}
	if len(c.Scenarios) == 0 || c.ActiveScn == "" {
		t.Fatalf("零值未生成默认场景: scn=%d active=%q", len(c.Scenarios), c.ActiveScn)
	}
	if c.Stream.Port == 0 || len(c.Music.Sources) == 0 {
		t.Fatal("流/音乐源未救回")
	}
	// confirm: 走 v1 分支 (scenarios 空→迁移) 时应为默认开
	if !c.Confirm.Enabled {
		t.Fatal("迁移后 confirm 应默认开")
	}
}

// review 回归: v2 半截 (有场景但 confirm/music 残缺) —— validate 兜文案, 尊重字段
func TestNormalizeV2Partial(t *testing.T) {
	c := Normalize(Config{
		Scenarios: []Scenario{{Name: "家"}}, ActiveScn: "家",
		Confirm: Confirm{Enabled: false, Music: "", AI: ""},
	})
	if c.Confirm.Music == "" || c.Confirm.AI == "" {
		t.Fatal("空文案未兜默认 (TTS 会静默空报)")
	}
	if c.Confirm.Enabled {
		t.Fatal("显式关闭被改写")
	}
}
