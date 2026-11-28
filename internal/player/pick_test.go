package player

import (
	"testing"

	"github.com/mac/xiaoai-plus/internal/music"
)

func TestParsePickIndex(t *testing.T) {
	cases := []struct {
		raw  string
		n    int
		want int // 0-based; -1=失败
	}{
		{"3", 5, 2},
		{"[3]", 5, 2},
		{"3。", 5, 2},
		{"第3首", 5, 2},
		{"3、七里香", 5, 2},
		{" 5 ", 5, 4},
		{"0", 5, -1},   // 越下界
		{"6", 5, -1},   // 越上界
		{"", 5, -1},    // 空
		{"十七", 5, -1}, // 汉字数字不接
	}
	for _, c := range cases {
		if got := parsePickIndex(c.raw, c.n); got != c.want {
			t.Errorf("parsePickIndex(%q,%d)=%d, want %d", c.raw, c.n, got, c.want)
		}
	}
}

func TestQualityGate(t *testing.T) {
	ss := []music.Song{
		{Name: "晴天", Artist: "周杰伦", Source: "kuwo", Duration: 269},
		{Name: "晴天", Artist: "周杰伦", Source: "migu", Duration: 15},                // 试听碎片
		{Name: "晴天", Artist: "x", Source: "migu", Duration: 0},                  // dur0 黑户
		{Name: "晴天 (女声版)", Artist: "x", Source: "soda", Duration: 240},              // 翻唱标签
		{Name: "晴天", Artist: "x", Source: "soda", Album: "重新寻找周杰伦", Duration: 240}, // 翻唱专辑
	}
	got := qualityGate(ss)
	if len(got) != 1 || got[0].Name != "晴天" || got[0].Artist != "周杰伦" {
		t.Fatalf("qualityGate 应只留原版, got %+v", got)
	}
	// 全灭退路在调用方 (clean 为空时退回原列表), 这里验证全灭场景返回空
	if all := qualityGate(ss[1:2]); len(all) != 0 {
		t.Fatalf("试听碎片该被剔干净")
	}
}
