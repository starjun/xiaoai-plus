// Package router: 评分排序器 (M3 —— 1:1 移植 js_plugin_manager.calculate_match_score)
// 规格: acceptance-m0.md §B2/B3/B4/B5: 真的爱你 case-bug(大小写折叠)/dur0 罚/翻唱罚/类目词整单
package router

import (
	"strings"
	"sync"

	"github.com/mac/xiaoai-plus/internal/music"
)

// FAMOUS_ARTISTS (旧栈 43+1 名单, 比对一律 ToLower)
var famousArtistsLower = map[string]struct{}{}
var famousArtists = []string{
	"周杰伦", "林俊杰", "陈奕迅", "王菲", "张学友", "刘德华", "邓紫棋",
	"薛之谦", "毛不易", "李荣浩", "王力宏", "五月天", "许嵩", "汪苏泷",
	"周深", "张杰", "任贤齐", "孙燕姿", "蔡依林", "梁静茹", "张惠妹",
	"王心凌", "杨丞琳", "田馥甄", "林宥嘉", "萧敬腾", "吴青峰", "华晨宇",
	"凤凰传奇", "李宇春", "张靓颖", "谭咏麟", "Beyond", "李克勤", "莫文蔚",
	"陈慧娴", "朴树", "许巍", "汪峰", "那英", "刀郎", "凤凰传奇", "赵雷",
}

func init() {
	for _, a := range famousArtists {
		famousArtistsLower[strings.ToLower(a)] = struct{}{}
	}
}

// categorySuffixes: 类目词后缀表 (patch 2026-11-28, 详见 acceptance §A3)
var categorySuffixes = []string{
	"歌曲", "金曲", "情歌", "老歌", "音乐", "舞曲", "串烧",
	"粤语歌", "国语歌", "热歌", "歌单",
}

// IsCategoryKeyword: "粤语歌曲"→true (末尾命中类目后缀且长于后缀)
func IsCategoryKeyword(kw string) bool {
	kw = strings.TrimSpace(kw)
	if kw == "" {
		return false
	}
	for _, s := range categorySuffixes {
		if strings.HasSuffix(kw, s) && len(kw) > len(s) {
			return true
		}
	}
	return false
}

var coverTitleTags = []string{"女声版", "dj版", "cover", "翻唱", "live", "ptonly", "feat"}
var coverAlbumTags = []string{"翻唱", "致敬", "再次寻找", "重新寻找", "寻找周杰伦", "cover"}

// Score: 单曲对 (kw, ar) 的综合分。kw/ar 全部 ToLower (真的爱你 case-bug 教训)。
func Score(s *music.Song, kw, ar string) int {
	title := strings.ToLower(s.Name)
	artist := strings.ToLower(s.Artist)

	titleScore := 0
	if kw != "" {
		switch {
		case kw == title:
			titleScore = 400
		case strings.HasPrefix(title, kw):
			titleScore = 300
		case strings.Contains(title, kw):
			titleScore = 200
		case strings.Contains(kw, title):
			// [patch 2026-11-28 七里香案] 反向包含: kw="周杰伦的七里香"/"周杰伦 晴天"
			// 里完整含着 title="七里香"/"晴天" → 弱命中。精确(400/300/200 前三 case)
			// 仍然优先; 弱命中 200 与 famous bias 同级, 名歌手本尊靠 artist 分胜出。
			titleScore = 200
		}
	}
	artistScore := 0
	if ar != "" {
		switch {
		case ar == artist:
			artistScore = 1000
		case strings.HasPrefix(artist, ar):
			artistScore = 800
		case strings.Contains(artist, ar):
			artistScore = 600
		}
	}
	// [case-bug] artist 已 lower, 名单也 lower 才可能命中 (Beyond/beyond)
	// [patch 2026-11-28 笑看风云案] bias 500→200: 500 会跨标题碾压 title==kw(400)。
	// 实锤: 搜"笑看风云" top1=《谁伴我闯荡》Beyond(title 0 + bias 500) 压过正主《笑看风云》
	// 郑少秋(400+0)。200 保住防翻藏语义: 同标题时名牌(400+200)仍赢翻唱(400+0)。
	if ar == "" {
		if _, ok := famousArtistsLower[artist]; ok {
			artistScore = 200
		}
	}
	// 短视频片段降权 / dur0 温和罚 (403 假播案帮凶)
	if s.Duration > 0 && s.Duration < 30 {
		artistScore -= 300
	} else if s.Duration == 0 {
		artistScore -= 100
	}
	coverPenalty := 0
	for _, tag := range coverTitleTags {
		if strings.Contains(title, tag) {
			coverPenalty -= 1500
			break
		}
	}
	albumLow := strings.ToLower(s.Album)
	for _, tag := range coverAlbumTags {
		if strings.Contains(albumLow, tag) {
			coverPenalty -= 800
			break
		}
	}
	// platform_bonus: 旧栈 OpenAPI- 20 / 插件权重 9; Go 版单插件三源不再分层 → 0
	return titleScore + artistScore + coverPenalty
}

// RankedSong: 排序结果携带
type RankedSong struct {
	Song  music.Song
	Score int
}

// Rank: 稳定排序 (等分保持源返回序, 与旧序一致的确定性)
func Rank(songs []music.Song, kw, ar string) []RankedSong {
	kl := strings.ToLower(strings.TrimSpace(kw))
	al := strings.ToLower(strings.TrimSpace(ar))
	out := make([]RankedSong, len(songs))
	for i := range songs {
		out[i] = RankedSong{Song: songs[i], Score: Score(&songs[i], kl, al)}
	}
	// 简单插入排序 (结果集 ~30, 语义直观 + 稳定)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Score > out[j-1].Score; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

var rankOnce sync.Once

// Prepare 预留: 无
func RankOnce() { rankOnce.Do(func() {}) }
