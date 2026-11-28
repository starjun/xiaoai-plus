package command

import "testing"

func TestGuardNakedVerb(t *testing.T) {
	e := NewEngine()
	cases := map[string]bool{ // query → should match?
		"云音乐放首歌":       false, // 裸动词族(完全匹配, 空参) → skip
		"云音乐":           false, // 裸词 → skip
		"云音乐晴天":         true,  // 带歌名 → online_play
		"下一首":           true,
		"关机":            true, // isPlaying 语义由调用方传: 此处默认 true
		"在线音乐刘德华的朋友":   true,
	}
	for q, want := range cases {
		_, _, ok := e.Match(q, true)
		if ok != want {
			t.Errorf("Match(%q)=%v want %v", q, ok, want)
		}
	}
}
