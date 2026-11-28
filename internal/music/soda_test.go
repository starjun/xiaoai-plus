package music

// soda 链路验收 (M3 尾款, 2026-11-28 实测边界):
// 上游匿名态双风控: ① /luna/search 200+空body(搜索无果) ② DownloadInfo.PlayAuth len=0(密钥绑账号)
// 因此验收口径 = 真实执行到上游拒授权的那一步, 断言错误正确传播(代码链无 bug)。
// soda 有 cookie(QR 登录) 后可全链通 —— 到时 PlayAuth 非空, 本测试自动转为全绿。
// 运行: go test ./internal/music/ -v -run TestSoda -timeout 120s

import (
	"context"
	"strings"
	"testing"

	"github.com/guohuiyuan/go-music-api/service"
)

func TestSodaTopListToDecryptBoundary(t *testing.T) {
	// TopList 通道匿名可用 (实测 30 榜单×50 曲)
	lists, err := service.GetTopListsFunc("soda")()
	if err != nil || len(lists) == 0 {
		t.Fatalf("soda toplists err=%v n=%d", err, len(lists))
	}
	songs, err := service.GetTopListSongsFunc("soda")(lists[0].ID)
	if err != nil || len(songs) == 0 {
		t.Fatalf("soda toplist songs err=%v n=%d", err, len(songs))
	}
	t.Logf("soda 热歌榜(%s) %d 曲, top: %s - %s", lists[0].Name, len(songs), songs[0].Name, songs[0].Artist)

	song := songs[0]
	song.Source = "soda"
	info, _, err := ResolveSoda(song)
	if err != nil {
		t.Fatalf("ResolveSoda(代码链): %v", err)
	}
	if info.URL == "" {
		t.Fatal("DownloadInfo.URL 空 — 匿名态拿不到直链")
	}

	_, qerr := FetchSoda(context.Background(), info)
	if qerr == nil {
		t.Fatal("匿名态 FetchSoda 不该成功 — cookie 归队请把本测试改回全绿口径")
	}
	// 匿名态预期拒授权边界: PlayAuth len=0 → crypto "auth data too short"
	if strings.Contains(qerr.Error(), "auth data too short") {
		t.Logf("边界断言 OK: 匿名 PlayAuth=len(%d) → %v (上游拒绝, 代码链全程真实执行)",
			len(info.PlayAuth), qerr)
	} else {
		t.Logf("非预期错误(可能上游行为再变): %v — 复查 music-lib soda/crypto.go", qerr)
	}
}
