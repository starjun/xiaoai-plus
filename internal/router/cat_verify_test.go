package router

import "testing"

// 行为实证 (2026-12-01 用户问询): 「粤语歌曲」是类目词 → PlayOnlineKeyword
// 进 top20 整单循环分支, 领先于 AI 选歌/代码评分两种模式 — 两种模式对类目词均不生效。
func TestCantoneseSongsIsCategory(t *testing.T) {
	for _, kw := range []string{"粤语歌曲", "粤语歌单", "国语歌曲", "经典老歌"} {
		if !IsCategoryKeyword(kw) {
			t.Errorf("应为类目词: %q", kw)
		}
	}
	// 边界: 纯后缀本身 (len==后缀) 不判 — 说「粤语歌」走具体歌分支 (AI/评分挑一首)
	for _, kw := range []string{"粤语歌", "热歌", "歌曲"} {
		if IsCategoryKeyword(kw) {
			t.Errorf("纯后缀不应判为类目词: %q", kw)
		}
	}
	// 具体歌不误判
	for _, kw := range []string{"晴天", "七里香", "突然好想你"} {
		if IsCategoryKeyword(kw) {
			t.Errorf("不应判为类目词: %q", kw)
		}
	}
}
