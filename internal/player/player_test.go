package player

import (
	"strings"
	"testing"

	"github.com/mac/xiaoai-plus/internal/music"
)

// TestM162StopEpoch: 「完全关闭」语义核心 — Stop 翻转代数后, 死世代续推必须被拒
func TestM162StopEpoch(t *testing.T) {
	p := &Player{q: []music.Song{{Name: "晴天", Artist: "周杰伦", URL: "http://x/1", Duration: 120}}, cur: 0, loop: "all"}
	p.mu.Lock()
	p.playing = true
	p.mu.Unlock()

	// 捕获当前代数 (模拟 scheduleNext goroutine 的 lock 内捕获取样; 0 是"不参战"哨兵, 真实世代从 1 起)
	p.mu.Lock()
	p.epoch = 1
	myEpoch := p.epoch
	p.mu.Unlock()

	// Stop 语义: 停止动作翻转代数 (1→2), 在飞 goroutine 手里的旧世代 1 即死
	p.mu.Lock()
	p.epoch++
	p.mu.Unlock()

	if err := p.playCurrent(nil, "queue", myEpoch); err == nil || !strings.Contains(err.Error(), "死世代") {
		t.Errorf("死世代 playCurrent 未被拒: err=%v", err)
	}
	// 活世代但代数不匹配同样拒
	if err := p.playCurrent(nil, "loop_one", 99); err == nil {
		t.Error("代数不匹配的续推未被拒")
	}

	// epoch=0 (用户面调用 next/prev/restore) 不参与代数校验, 不受影响
	p.mu.Lock()
	p.epoch++
	p.q = p.q[:0] // 清队列制造越界, 确认 0 走的是常规路径而非代数拒
	p.mu.Unlock()
	if err := p.playCurrent(nil, "next", 0); err == nil || strings.Contains(err.Error(), "死世代") {
		t.Errorf("epoch=0 应走常规越界错而非代数拒: err=%v", err)
	}
}
