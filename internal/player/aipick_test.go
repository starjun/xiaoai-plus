package player

import (
	"testing"

	"github.com/mac/xiaoai-plus/internal/music"
)

// M14: AI 选歌开关系 — nil 闭包/config 未设置 = 开 (历史行为兼容), 显式 false 才关。
func TestAIPickToggleSemantics(t *testing.T) {
	var p Player
	if !p.aipickEnabled() {
		t.Fatal("nil 闭包应默认视为开 (AI 选歌)")
	}
	p.SetAIPickFn(func() bool { return false })
	if p.aipickEnabled() {
		t.Fatal("闭包显式 false 应走代码评分")
	}
}

// M14 复活的 splitArtistKw: 拆歌手必须以「歌手串真出现在候选歌手列」为准。
func TestSplitArtistKwRevived(t *testing.T) {
	songs := []music.Song{{Name: "晴天", Artist: "周杰伦"}}
	if kw, ar := splitArtistKw("周杰伦的晴天", songs); kw != "晴天" || ar != "周杰伦" {
		t.Fatalf("拆分失败: kw=%q ar=%q", kw, ar)
	}
	// 歌手串不在候选里 → 不拆, 防误拆
	if kw, ar := splitArtistKw("突然好想你的", songs); ar != "" || kw != "突然好想你的" {
		t.Fatalf("歌手未验证却拆分: kw=%q ar=%q", kw, ar)
	}
}
