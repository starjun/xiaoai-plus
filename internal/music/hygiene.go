// Package music: 数据卫生清洗 (2026-11-29 M12.2 从 player 包私有提升公共)
// 定位: 全链唯一过滤层 —— 不排名, 只剔明确垃圾。
//   语音主链 (PlayOnlineKeyword) 与 admin 搜索 (/api/music/search) 共用,
//   保证"在后台看到的候选质量 = 音箱实际会播的质量"。
// 2026-11-28 用户拍板评分器退役后, 这是唯一过滤层; AI 选歌 prompt 里也同步要求避开。
package music

import "strings"

// QualityGate: 数据卫生清洗 (不排名, 只剔明确垃圾: ≤30s 试听碎片、dur0 黑户、翻唱标签)
func QualityGate(songs []Song) []Song {
	var out []Song
	for _, s := range songs {
		if s.Duration <= 30 { // dur0 黑户(403 假播帮凶) 与 ≤30s 试听碎片全剔
			continue
		}
		title := strings.ToLower(s.Name)
		album := strings.ToLower(s.Album)
		if containsAny(title, "女声版", "dj版", "翻唱", "cover", "试听") ||
			containsAny(album, "翻唱", "致敬", "重新寻找") {
			continue
		}
		out = append(out, s)
	}
	return out
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
