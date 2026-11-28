package command

import "testing"

// [patch 2026-11-28 笑看风云案-三案] 裸词兜底门槛回归
func TestLooksLikeSongName(t *testing.T) {
	yes := []string{"笑看风云", "晴天", "富士山下", "爱在西元前", "突然好想你"}
	no := []string{
		"", "的",                       // 空/剥后空
		"声音大一点", "关机", "暂停一下", // 控制语(声/关/停)
		"打开音乐",                       // 引导词(放/音乐)
		"今天天气怎么样", "现在几点了",       // 时间天气族
		"你好小爱", "你是谁", "谢谢再再见",  // 寒暄(你好/你/谢)
		"来首歌", "点歌啦",               // 点歌引导
		"播放剑来", "在线播放笑看风云",     // 完整口令本就该走词表, 不进兜底
		"富士山下英文版",                   // 混非CJK
	}
	for _, q := range yes {
		if !LooksLikeSongName(q) {
			t.Errorf("应过门槛却被拒: %q", q)
		}
	}
	for _, q := range no {
		if LooksLikeSongName(q) {
			t.Errorf("应被黑名单拦下却放行: %q", q)
		}
	}
}
