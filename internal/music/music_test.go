package music

// M2 验收 (fixtures §B1/B2/B6/D3): 需网络, 真源实测。
// 运行: go test ./internal/music/ -v -run TestM2 -timeout 120s

import (
	"context"
	"testing"
	"time"
)

func TestM2SearchWhitelistSpeed(t *testing.T) {
	start := time.Now()
	songs := Search(context.Background(), "晴天")
	d := time.Since(start)
	t.Logf("搜索「晴天」: %d 条, 耗时 %s", len(songs), d)
	if len(songs) == 0 {
		t.Fatal("B1/B6: 白名单三源零结果")
	}
	sources := map[string]bool{}
	for _, s := range songs {
		sources[s.Source] = true
		if sources["netease"] || sources["qq"] || sources["kugou"] {
			t.Fatal("B6: 死平台混入:", s.Source)
		}
	}
	if d > 1500*time.Millisecond { // B1 旧栈基准 0.34s; 首跑含 DNS 放宽 5 倍
		t.Errorf("B1: 搜索耗时 %s 超标", d)
	}
	// B2: top 集合中必须存在 周杰伦 - 晴天 (原版)
	var top *Song
	for i := range songs {
		if songs[i].Name == "晴天" && songs[i].Artist == "周杰伦" && songs[i].Source == "kuwo" {
			top = &songs[i]
			break
		}
	}
	if top == nil {
		t.Fatal("B2: 未搜到 kuwo 原版 晴天-周杰伦")
	}
	t.Logf("B2 OK: %+v", top.Display())
}

func TestM2ResolveAndFetch(t *testing.T) {
	songs := Search(context.Background(), "晴天 周杰伦")
	if len(songs) == 0 {
		t.Fatal("前置: 搜索空")
	}
	var song Song
	for _, s := range songs {
		if s.Source == "kuwo" && s.Name == "晴天" {
			song = s
			break
		}
	}
	if song.ID == "" {
		t.Fatal("前置: 未定位 kuwo 晴天")
	}
	r, err := ResolveURL(song, "")
	if err != nil || r.URL == "" {
		t.Fatalf("ResolveURL: %v %+v", err, r)
	}
	resp, err := Fetch(context.Background(), song, "")
	if err != nil {
		t.Fatalf("Fetch(防盗链): %v", err)
	}
	defer resp.Body.Close()
	t.Logf("D3 OK: %s %s %s → HTTP %d, quality=%s ext=%s",
		song.Source, song.ID, song.Display(), resp.StatusCode, r.Quality, r.Ext)
	if resp := resp.StatusCode; resp/100 != 2 {
		t.Errorf("D3: 上游非 2xx")
	}
}
