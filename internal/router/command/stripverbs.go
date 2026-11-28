// [patch 2026-11-28 播放周杰伦的七里香案]
// 动式剥头兜底: 小爱 NLU/ASR 常吞掉 "AI" 前缀, 上报 "播放周杰伦的七里香"
// 这类自然句型; 口令表管不到、裸词护栏因含动词而拒 → 播歌动式剥头后
// 把余料(含 "X的Y" 结构)整串交给搜索链, 音乐平台自身的相关性引擎能消化。
package command

import "strings"

// playLeadWords: 动词引导词, 全部 ≥2 字 (单字 "放" 太激进: "放心去飞" 会误伤)
var playLeadWords = []string{
	"播放", "点播", "单曲",
	"放首", "放一首", "放个", "放一个",
	"来首", "来一首", "来个", "来点",
	"点首", "点一首", "点个",
	"听首", "听一首", "唱首", "来一首歌",
}

// stripRejects: 剥头后若含这些片段 → 不是播歌意图 (管理词/信息词/循环控制词)
var stripRejects = []string{
	"列表", "歌单", "收藏", "电台", "音量", "声音",
	"停止", "暂停", "下一首", "上一首", "单曲循环",
	"关机", "时间", "几号", "日期", "天气", "新闻", "笑话",
	"大点", "小点", "大声一点", "小声一点",
}

// StripPlayVerbs: 播歌动式兜底剥头 (最多两轮, 支持 "给我播放X" 复合前缀)
//   "播放周杰伦的七里香" → "周杰伦的七里香"   (具体歌, top1 单曲)
//   "播放粤语歌曲"       → "粤语歌曲"          (类目词命中, top20 整单)
//   "给我放首歌" / "放假" / "播放列表" → ""    (空料/误伤/管理词, 全拒)
func StripPlayVerbs(q string) string {
	rest := strings.TrimSpace(q)
	// 两轮剥: 第一轮剥 "给我/帮我/跟我" 类客气词, 第二轮剥播歌动词
	for _, w := range []string{"给我", "帮我", "和我", "给我来"} {
		rest = strings.TrimPrefix(rest, w)
	}
	rest = strings.TrimSpace(rest)
	stripped := ""
	for _, w := range playLeadWords {
		if strings.HasPrefix(rest, w) {
			stripped = strings.TrimSpace(strings.TrimPrefix(rest, w))
			break
		}
	}
	if stripped == "" {
		return ""
	}
	r := []rune(stripped)
	if len(r) < 2 || len(r) > 12 { // 剩料 2~12 字才有资格当歌名/关键词
		return ""
	}
	for _, b := range stripRejects {
		if strings.Contains(stripped, b) {
			return ""
		}
	}
	return stripped
}
