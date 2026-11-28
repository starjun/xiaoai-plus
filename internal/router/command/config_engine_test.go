package command

// config 化词表 (config.json music.word_dict/match_order) 与引擎内置默认表行为等价验证。
// 保护目标: 用户 edit config.json 加词/改词后, 引擎语义不漂移 (空参护栏/裸词殿后等)。

import (
	"testing"

	"github.com/mac/xiaoai-plus/internal/config"
)

func loadEngineFromProdConfig(t *testing.T) *Engine {
	t.Helper()
	c, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	return NewEngineFromConfig(c.Music.WordDict, c.Music.MatchOrder)
}

func TestConfigEngineParityWithBuiltIn(t *testing.T) {
	builtIn := NewEngine()
	cfgEng := loadEngineFromProdConfig(t)

	cases := []struct {
		q    string
		play bool
	}{
		{"云音乐晴天", true},
		{"云音乐放首歌", true},   // 裸动词族 skip (空参护栏)
		{"云音乐", true},       // 裸词 skip
		{"下一首", true},
		{"关机", true},
		{"关机", false}, // 未播放不误停
		{"云音乐来一首红尘", true},
		{"在线音乐刘德华", true},
	}
	for _, c := range cases {
		opB, argB, okB := builtIn.Match(c.q, c.play)
		opC, argC, okC := cfgEng.Match(c.q, c.play)
		if okB != okC || opB != opC || argB != argC {
			t.Errorf("行为漂移 %q: 内置=(%v,%q,%v) 配置=(%v,%q,%v)",
				c.q, okB, opB, argB, okC, opC, argC)
		}
	}
}

func TestConfigWordDictRank(t *testing.T) {
	// 裸词必须在 match_order 殿后 (动词粘歌名防护)
	eng := loadEngineFromProdConfig(t)
	for i, k := range eng.order {
		if (k == "云音乐" || k == "在线音乐") && i < len(eng.order)-3 {
			t.Errorf("裸词 %q 未殿后 (idx=%d/%d)", k, i, len(eng.order))
		}
	}
}
