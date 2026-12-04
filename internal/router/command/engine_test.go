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

// TestM15XiaomusicParity: 对标 xiaomusic 默认指令 (M15) — 参数前置族/stop 变体族/online 变体族
func TestM15XiaomusicParity(t *testing.T) {
	e := NewEngine()
	cases := []struct {
		q, op, arg string
		ok         bool
	}{
		// 分钟后关机: 参数前置 (argBefore), 纯数字或数字+分钟 皆可
		{"30分钟后关机", OpStopAfter, "30", true},
		{"15分钟后关机", OpStopAfter, "15", true},
		{"分钟后关机", "", "", false}, // 裸四字无参数
		// 中文数字不支持 → 模糊循环降级命中「关机」立即停 (合理兜底, xiaomusic 同样只认阿拉伯数字)
		{"半小时分钟后关机", OpStop, "", true},
		// stop 变体族 (2026-11 对齐 xiaomusic keywords_stop)
		{"关闭", OpStop, "", true},
		{"退出", OpStop, "", true},
		{"关掉音乐", OpStop, "", true},
		// online 变体族
		{"搜索歌曲晴天", OpOnlinePlay, "晴天", true},
		{"在线歌单周杰伦", OpOnlinePlay, "周杰伦", true},
		{"搜索歌单粤语经典", OpOnlinePlay, "粤语经典", true},
		{"播放歌手李克勤", OpOnlinePlay, "李克勤", true},
		// 截胡回归: 「关机」靠后, 不得先吃掉 stop_after 语句
		{"30分钟后关机", OpStopAfter, "30", true},
	}
	for _, c := range cases {
		op, arg, ok := e.Match(c.q, true)
		if ok != c.ok || op != c.op || arg != c.arg {
			t.Errorf("Match(%q)=(%q,%q,%v) want (%q,%q,%v)", c.q, op, arg, ok, c.op, c.arg, c.ok)
		}
	}
	// 完全匹配裸「分钟后关机」已被护栏挡 → 再验一次 isPlaying=false 时 stop 族不误停
	if _, _, ok := e.Match("关闭", false); ok {
		t.Error("未播放时「关闭」不应触发 stop")
	}
}
