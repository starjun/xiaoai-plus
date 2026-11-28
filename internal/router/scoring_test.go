package router

import (
	"testing"

	"github.com/mac/xiaoai-plus/internal/music"
)

func mkSong(name, artist, album string, dur int) music.Song {
	return music.Song{Name: name, Artist: artist, Album: album, Duration: dur}
}

// [patch 2026-11-28 笑看风云案] bias 500→200 回归: 标题精确匹配必须赢大名单艺人
func TestFamousBiasMustNotBeatTitleExact(t *testing.T) {
	songs := []music.Song{
		mkSong("谁伴我闯荡", "Beyond", "", 254),   // 大名单艺人, 标题 0 分 (旧: 0+500=500 犯案值)
		mkSong("笑看风云", "郑少秋", "", 264),      // 正主: 标题精确 400 + 郑少秋不在名单
		mkSong("晴天", "周杰伦", "", 269),          // 名单艺人 + 标题精确 400+200
		mkSong("晴天", "无名翻唱甲", "翻唱合集", 240), // 翻唱: 400 + 翻唱专辑罚 -800
	}
	ranked := Rank(songs, "笑看风云", "")
	want := ranked[0]
	if want.Song.Name != "笑看风云" || want.Song.Artist != "郑少秋" {
		t.Fatalf("top1 应=《笑看风云》郑少秋(400), 实得 %d分 %s-%s", want.Score, want.Song.Name, want.Song.Artist)
	}
	if want.Score != 400 {
		t.Errorf("正主应 400 分, 实 %d", want.Score)
	}
}

// bias=200 仍保留防翻唱语义: 同标题下名牌赢翻唱
func TestBiasKeepsAntiCoverSemantics(t *testing.T) {
	songs := []music.Song{
		mkSong("晴天", "周杰伦", "叶惠美", 269),
		mkSong("晴天", "阿梨粤", "晴天(翻唱)", 240), // 翻唱专辑 -800
		mkSong("晴天", "路人歌手乙", "", 240),        // 无翻唱标记但非名牌
	}
	ranked := Rank(songs, "晴天", "")
	if ranked[0].Song.Artist != "周杰伦" {
		t.Errorf("同标题下名牌应第一, 实得 %s(%d分)", ranked[0].Song.Artist, ranked[0].Score)
	}
}
