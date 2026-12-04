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
	// 完全匹配裸「分钟后关机」已被护栏挡 → 再验完全关闭语义: 未播放时 stop 族也必命中 (M16 取代旧降权断言)
	if op, _, ok := e.Match("关闭", false); !ok || op != OpStop {
		t.Errorf("未播放时「关闭」应命中 stop (完全关闭语义), got (%q,%v)", op, ok)
	}
}

// TestM16FullStop: "完全关闭"语义 — 喊「关机」不依赖我方播放状态, 任何状态必命中 stop
func TestM16FullStop(t *testing.T) {
	e := NewEngine()
	// 未播放时 stop 族完全匹配也必须命中 (原生电台/蓝牙/状态失同步全该死)
	for _, q := range []string{"关机", "关闭", "退出", "别放了", "音乐关掉", "停止"} {
		op, _, ok := e.Match(q, false)
		if !ok || op != OpStop {
			t.Errorf("Match(%q, isPlaying=false)=(%q,%v) want (stop,true) — 完全关闭语义被违", q, op, ok)
		}
	}
	// 口语反序/央求词形 (模糊含入; stop 键 arg 取 after, 恒空)
	cases := []struct {
		q, op, arg string
		ok         bool
	}{
		{"把音乐关掉", OpStop, "", true},    // 「音乐关掉」正中
		{"麻烦别放了", OpStop, "", true},    // 「别放了」正中
		{"我不听了", OpStop, "", true},      // 「不听了」正中
		{"小爱同学别唱了", OpStop, "", true}, // 「别唱了」正中
	}
	for _, c := range cases {
		op, arg, ok := e.Match(c.q, true)
		if ok != c.ok || op != c.op || arg != c.arg {
			t.Errorf("Match(%q)=(%q,%q,%v) want (%q,%q,%v)", c.q, op, arg, ok, c.op, c.arg, c.ok)
		}
	}
	// 长句误伤护栏仍在: 没播时长句含「关机」不得截胡 (疑问句保护)
	if _, _, ok := e.Match("关机怎么叫你取消呢", false); ok {
		t.Error("未播放长句「关机怎么叫你取消呢」不应触发")
	}
}

// TestM16BareWordExcludes: 兜底黑名单 — 控制/工具意图永不当歌名 (《取消-郑浩》《四点半》惨案反制)
func TestM16BareWordExcludes(t *testing.T) {
	banned := []string{"取消这个歌曲", "四点半提醒我", "别放这首歌", "帮我关掉音乐", "闭嘴"}
	for _, q := range banned {
		if LooksLikeSongName(q) {
			t.Errorf("LooksLikeSongName(%q)=true — 控制意图混进歌名兜底!", q)
		}
	}
	// 真歌名不受黑名单误伤
	for _, q := range []string{"晴天", "突然好想你", "七里香"} {
		if !LooksLikeSongName(q) {
			t.Errorf("LooksLikeSongName(%q)=false — 真歌名被误伤!", q)
		}
	}
}
