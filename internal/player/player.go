// Package player: 播放状态机 + 本地流服务 (M3)
// 规格: D2(silence 先推)/D4(跳拍护栏)/队列推进(全部循环)
package player

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mac/xiaoai-plus/internal/mina"
	"github.com/mac/xiaoai-plus/internal/music"
	"github.com/mac/xiaoai-plus/internal/provider"
	"github.com/mac/xiaoai-plus/internal/router"
)

// StreamConfig: 音箱从本机拉流的 HTTP 服务
type StreamConfig struct {
	Host    string // LAN IP (http://192.168.x.x); 空则自动探测
	Port    int    // 18092 (避开旧栈 18091)
	Silence string // assets/silence.mp3 绝对路径
}

type Player struct {
	mu       sync.Mutex
	dev      *mina.Device
	minaCl   *mina.Client
	cfg      StreamConfig
	llm      *provider.Client // [选歌] nil=纯平台序兜底模式
	q        []music.Song
	cur      int
	loop     string // one/all/seq/sin/random
	playing  bool
	stopCh   chan struct{}
	stopped  func() // 播放停止回调(触发台)
	epoch    uint64 // M16.2: 会话代数 — Stop 时翻转, 在飞的续推 goroutine 到点即死于代数比对
	stopAft  map[chan struct{}]struct{} // M15: 存活的定时停止集合 (重复喊即全数作废, 只认最新)
	snapPath string // B案: 队列快照路径 (空=不持久化)
	aiPickOn func() bool // M14: AI 选歌开关热读; nil=开 (Music.AIPick 默认开)

	SourcesFn func() []string // M13: 搜索白名单解析 (main 注入 State 快照闭包; nil=默认源)
}

func New(dev *mina.Device, c *mina.Client, cfg StreamConfig, llm *provider.Client, snapPath string) *Player {
	return &Player{dev: dev, minaCl: c, cfg: cfg, llm: llm, loop: "all", stopCh: make(chan struct{}), snapPath: snapPath}
}

// SetAIPickFn: M14 — 注入 AI 选歌开关热读闭包 (nil/未注入 = 开, 保守默认走 AI)。
func (p *Player) SetAIPickFn(fn func() bool) { p.aiPickOn = fn }

// aipickEnabled: nil 闭包视为开 (与 config.Music.AIPickOn 同语义)
func (p *Player) aipickEnabled() bool {
	if p.aiPickOn == nil {
		return true
	}
	return p.aiPickOn()
}

// Mux: 本地流服务 (/stream 反代 + /silence.mp3)
// 返回具体类型 *http.ServeMux: 管理后台(admin)可在同端口追加路由 (单进程单端口架构)
func (p *Player) Mux() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("/silence.mp3", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		sil := p.cfg.Silence
		p.mu.Unlock()
		f, err := os.Open(sil)
		if err != nil {
			http.Error(w, "silence missing", 500)
			return
		}
		defer f.Close()
		st, _ := f.Stat()
		w.Header().Set("Content-Type", "audio/mpeg")
		http.ServeContent(w, r, "silence.mp3", time.Now(), io.NewSectionReader(f, 0, st.Size()))
	})
	m.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		song := music.Song{
			ID:     r.URL.Query().Get("id"),
			Name:   r.URL.Query().Get("name"),
			Artist: r.URL.Query().Get("artist"),
			Source: r.URL.Query().Get("source"),
			Ext:    r.URL.Query().Get("ext"),
		}
		// soda: 加密流暂不支持(旧栈由 handler 特殊解密; shadow 期补) → 404 让位其他源
		log.Printf("»» stream 被拉取: id=%s name=%s src=%s UA=%s from=%s",
			song.ID, song.Name, song.Source, r.UserAgent(), r.RemoteAddr)
		if song.Source == "soda" {
			// soda 加密流: 进程内解密后整段回放 (平移旧栈 handler StreamMusic soda 分支)
			info, q, err := music.ResolveSoda(song)
			if err != nil {
				http.Error(w, "soda info: "+err.Error(), http.StatusBadGateway)
				return
			}
			data, err := music.FetchSoda(r.Context(), info)
			if err != nil {
				http.Error(w, "soda fetch: "+err.Error(), http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "audio/"+info.Format)
			w.Header().Set("X-Audio-Quality", q)
			http.ServeContent(w, r, "soda."+info.Format, time.Now(), data)
			return
		}
		resp, err := music.Fetch(r.Context(), song, "")
		if err != nil {
			http.Error(w, "upstream: "+err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			if k == "Transfer-Encoding" || k == "Date" {
				continue
			}
			for _, vv := range v {
				w.Header().Add(k, vv)
			}
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	})
	return m
}

// PlayList: 换队列并开播 (设置 silence 先推防哑, D2)
func (p *Player) PlayList(ctx context.Context, songs []music.Song, listName string) error {
	p.mu.Lock()
	if len(songs) == 0 {
		p.mu.Unlock()
		return fmt.Errorf("playlist empty")
	}
	p.q = songs
	p.cur = 0
	p.mu.Unlock()
	return p.playCurrent(ctx, listName, 0)
}

// M12.2: 后台搜索加歌 — 追加到队列尾
// 空闲态(未播+空队)追加后自动起播首曲; 播放中/暂停态只入队不动当前播放。
func (p *Player) Append(ctx context.Context, songs []music.Song, listName string) error {
	p.mu.Lock()
	if len(songs) == 0 {
		p.mu.Unlock()
		return nil
	}
	wasIdle := !p.playing && len(p.q) == 0
	p.q = append(p.q, songs...)
	p.mu.Unlock()
	if wasIdle {
		p.cur = 0
		return p.playCurrent(ctx, listName, 0) // 快照在 playCurrent 内落盘
	}
	p.saveSnap()
	return nil
}

func (p *Player) URL(s music.Song) string {
	q := url.Values{}
	q.Set("id", s.ID)
	q.Set("name", s.Name)
	q.Set("artist", s.Artist)
	q.Set("source", s.Source)
	q.Set("ext", s.Ext)
	return fmt.Sprintf("%s:%d/stream?%s", p.cfg.Host, p.cfg.Port, q.Encode())
}

// playCurrent: 推当前曲 URL 到音箱 (D2: 先 silence 防哑)
func (p *Player) playCurrent(ctx context.Context, listName string, epoch uint64) error {
	p.mu.Lock()
	// M16.2: 停止后窜入的死世代续推 (epoch!=0 且不匹配) 一律拒推 — 关机后队列永不复活的最后一道闸
	if epoch != 0 && epoch != p.epoch {
		p.mu.Unlock()
		return fmt.Errorf("死世代拒推: epoch=%d now=%d listName=%s", epoch, p.epoch, listName)
	}
	if p.cur >= len(p.q) || p.cur < 0 {
		p.mu.Unlock()
		return fmt.Errorf("out of range")
	}
	song := p.q[p.cur]
	silence := fmt.Sprintf("%s:%d/silence.mp3", p.cfg.Host, p.cfg.Port)
	devID := p.dev.DeviceID
	p.mu.Unlock()

	_ = p.minaCl.PlayURL(ctx, devID, silence, 2) // D2 防哑静音
	if err := p.minaCl.PlayURL(ctx, devID, p.URL(song), 2); err != nil {
		return err
	}
	log.Printf("[%s] 开播: %s - %s (dur=%ds, %s)", listName, song.Name, song.Artist, song.Duration, song.Source)
	p.mu.Lock()
	p.playing = true
	p.mu.Unlock()
	p.scheduleNext(song.Duration)
	p.saveSnap() // B案: 播放会话存档 (重启可续播)
	return nil
}

// scheduleNext: 按时长调度下一首 (D4 跳拍护栏: duration<5s 视为坏流, 直接推下一首即跳过)
// M16.2: 捕获会话代数 epoch — 「完全关闭」语义核心。Stop 时代数翻转,
// 在飞续推 goroutine 到点后死于代数比对, 关机后队列永不复活 (原竞缝: guard 过→unlock→playCurrent)
func (p *Player) scheduleNext(durSeconds int) {
	p.mu.Lock()
	if p.stopped != nil {
		p.stopped() // 掐掉上一个 timer goroutine
		p.stopped = nil
	}
	wait := time.Duration(durSeconds)*time.Second + 2*time.Second
	if durSeconds <= 0 {
		wait = 5 * time.Second // dur 未知: 短探针周期(流自己会终结; 过早早推会截断)
	}
	done := make(chan struct{})
	p.stopped = func() { close(done) }
	q := p.q
	cur := p.cur
	myEpoch := p.epoch
	p.mu.Unlock()

	go func() {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-done:
			return
		case <-t.C:
		}
		p.mu.Lock()
		if !p.playing || p.stopped == nil || p.epoch != myEpoch {
			p.mu.Unlock()
			if p.epoch != myEpoch {
				log.Printf("[epoch] 世代 %d 在飞续推死于代数 %d (会话已被停止终结)", myEpoch, p.epoch)
			}
			return
		}
		switch p.loop {
		case "one":
			p.mu.Unlock()
			_ = p.playCurrent(context.Background(), "loop_one", myEpoch)
			return
		case "sin": // 单曲播放: 播完即停
			p.playing = false
			p.mu.Unlock()
			p.clearSnap() // B案: 会话自然终局, 不留恢复点
			log.Printf("单曲播放完成, 停")
			return
		case "random":
			p.cur = int(time.Now().UnixNano()) % len(q)
		default: // all/seq
			p.cur = cur + 1
			if p.cur >= len(q) {
				p.cur = 0 // 全部循环 wrap; seq 到尾即停
				if p.loop == "seq" {
					p.playing = false
					p.mu.Unlock()
					p.clearSnap() // B案: seq 到尾=会话终结
					return
				}
			}
		}
		p.mu.Unlock()
		_ = p.playCurrent(context.Background(), "queue", myEpoch)
	}()
}

// Actions
// 2026-11-28 实测教训: 原生电台播放中喊「下一首」, 我方若无会话不能抢答推流 (打断原生);
// 无会话/空队列 → 返回明错, main 打日志放行给原生, 不静默。
func (p *Player) Next(ctx context.Context) error {
	p.mu.Lock()
	if !p.playing || len(p.q) == 0 {
		p.mu.Unlock()
		return fmt.Errorf("无我方播放会话(playing=%v 队列=%d), 放行给原生", p.playing, len(p.q))
	}
	p.cur = (p.cur + 1) % len(p.q)
	p.mu.Unlock()
	return p.playCurrent(ctx, "next", 0)
}

func (p *Player) Prev(ctx context.Context) error {
	p.mu.Lock()
	if !p.playing || len(p.q) == 0 {
		p.mu.Unlock()
		return fmt.Errorf("无我方播放会话(playing=%v 队列=%d), 放行给原生", p.playing, len(p.q))
	}
	p.cur = (p.cur - 1 + len(p.q)) % len(p.q)
	p.mu.Unlock()
	return p.playCurrent(ctx, "prev", 0)
}

func (p *Player) SetLoop(mode string) {
	p.mu.Lock()
	p.loop = mode
	p.mu.Unlock()
	p.saveSnap()
}

func (p *Player) Stop(ctx context.Context) error {
	p.mu.Lock()
	wasPlaying := p.playing
	p.playing = false
	p.epoch++ // M16.2: 代数翻转 — 在飞的一切续推 goroutine 到点后死于代数比对 (关机后队列永不复活)
	if p.stopped != nil {
		p.stopped()
		p.stopped = nil
	}
	p.mu.Unlock()
	p.clearSnap() // B案: 主动叫停=会话终结, 不留恢复点
	// M16.2 固件级保险 (xiaomusic enable_force_stop 同思路): MiNA 单条 stop 对活跃拉流会话
	// 偶有不彻底 — 先推 1s 静音终结媒体会话, 再 stop 清队列。仅在会话活跃时执行, 无会话喊关机不打嗝。
	if wasPlaying {
		sil := fmt.Sprintf("%s:%d/silence.mp3", p.cfg.Host, p.cfg.Port)
		if err := p.minaCl.PlayURL(ctx, p.dev.DeviceID, sil, 2); err != nil {
			log.Printf("[force_stop] 静音覆盖失败(继续常规 stop): %v", err)
		} else {
			time.Sleep(250 * time.Millisecond)
		}
	}
	return p.minaCl.Stop(ctx, p.dev.DeviceID)
}

// StopAfter: N分钟后关机 (M15, 对标 xiaomusic stop_after_minute)。
// 取消式: 重复设置时旧定时全体作废只认最新; Stop 后再喊则立即重设 (体验对齐"设闹钟")。
// ManualStop 由真实停止操作调用, 作废一切未到点的定时。
func (p *Player) StopAfter(d time.Duration) {
	p.mu.Lock()
	cancelAll := p.stopAft
	p.stopAft = nil
	p.mu.Unlock()
	for ch := range cancelAll {
		close(ch)
	}
	ch := make(chan struct{})
	p.mu.Lock()
	if p.stopAft == nil {
		p.stopAft = map[chan struct{}]struct{}{}
	}
	p.stopAft[ch] = struct{}{}
	p.mu.Unlock()
	go func() {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
			p.mu.Lock()
			delete(p.stopAft, ch)
			p.mu.Unlock()
			if err := p.Stop(context.Background()); err != nil {
				log.Printf("[stop_after] 定时 %s 到点停止失败: %v", d, err)
			} else {
				log.Printf("[stop_after] 定时 %s 到点, 已自动停止播放", d)
			}
		case <-ch: // 被新一轮设置作废
		}
	}()
}

func (p *Player) IsPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.playing
}

// M12.2: 后台「清空播放列表」 — Stop(掐播+清恢复点) + 队列清零。
// Stop 原语义只停播不动 p.q, 页面上队列残留不符合"清空"直觉, 故包一层。
func (p *Player) Clear(ctx context.Context) error {
	if err := p.Stop(ctx); err != nil {
		return err
	}
	p.mu.Lock()
	p.q = nil
	p.cur = 0
	p.mu.Unlock()
	return nil
}

// ── B案(2026-11-28): 播放队列断点恢复 ─────────────────────────
// 动机: 队列+timer 纯内存, 服务重启即蒸发 (19:05:12 实测掐播事故)。
// 语义: playCurrent/SetLoop 落盘快照; Stop/自然终局清除; boot Restore 接着放。
// 恢复的歌走 playCurrent 动态 Fetch, 不依赖老直链 (kuwo CDN 链接会过期)。

type persistState struct {
	Cur     int          `json:"cur"`
	Loop    string       `json:"loop"`
	Queue   []music.Song `json:"queue"`
	SavedAt time.Time    `json:"saved_at"`
}

func (p *Player) saveSnap() {
	if p.snapPath == "" {
		return
	}
	p.mu.Lock()
	st := persistState{Cur: p.cur, Loop: p.loop, SavedAt: time.Now()}
	if len(p.q) > 0 {
		st.Queue = append([]music.Song(nil), p.q...)
	}
	p.mu.Unlock()
	if st.Queue == nil {
		return // 空队不落盘
	}
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p.snapPath), 0o755)
	_ = os.WriteFile(p.snapPath, b, 0o600)
}

func (p *Player) clearSnap() {
	if p.snapPath == "" {
		return
	}
	_ = os.Remove(p.snapPath)
}

// Restore: boot 时读快照重建会话接着放。
// 任何不完整(无文件/坏 json/空队列)都静默冷启动, 绝不拖垮开机。
func (p *Player) Restore(ctx context.Context) error {
	if p.snapPath == "" {
		return nil
	}
	b, err := os.ReadFile(p.snapPath)
	if err != nil || len(b) == 0 {
		return nil
	}
	var st persistState
	if json.Unmarshal(b, &st) != nil || len(st.Queue) == 0 {
		log.Printf("B案 恢复: 快照损坏, 冷启动")
		return nil
	}
	if st.Cur < 0 || st.Cur >= len(st.Queue) {
		st.Cur = 0
	}
	p.mu.Lock()
	p.q = st.Queue
	p.cur = st.Cur
	if st.Loop != "" {
		p.loop = st.Loop
	}
	p.mu.Unlock()
	head := st.Queue[st.Cur]
	log.Printf("B案 恢复: 队列 %d 首 (#%d %s - %s), loop=%s", len(st.Queue), st.Cur+1, head.Name, head.Artist, st.Loop)
	if err := p.playCurrent(ctx, "restore", 0); err != nil {
		log.Printf("B案 恢复播放失败(设备离线?): 清队列冷置: %v", err)
		p.mu.Lock()
		p.q = nil
		p.playing = false
		p.mu.Unlock()
		p.clearSnap()
		return err
	}
	return nil
}

// ── M9 BrainLink Phase B: 播放状态快照 (供 /api/v1/status 与 agent 查询) ──

type SnapEntry struct {
	Name   string `json:"name"`
	Artist string `json:"artist"`
	Source string `json:"source"`
}

type Snapshot struct {
	Playing bool        `json:"playing"`
	Current *SnapEntry  `json:"current,omitempty"`
	Loop    string      `json:"loop"`
	Queue   []SnapEntry `json:"queue"`
}

func (p *Player) Snapshot() Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := Snapshot{Playing: p.playing, Loop: p.loop, Queue: []SnapEntry{}}
	if p.cur >= 0 && p.cur < len(p.q) {
		sg := p.q[p.cur]
		s.Current = &SnapEntry{Name: sg.Name, Artist: sg.Artist, Source: sg.Source}
	}
	for i, sg := range p.q {
		if i > 200 { // 护栏: 类目词整单也就 20
			break
		}
		s.Queue = append(s.Queue, SnapEntry{Name: sg.Name, Artist: sg.Artist, Source: sg.Source})
	}
	return s
}

// PlayOnlineKeyword: M3 核心 —— online_play 口令实现
// 行为对齐旧栈 search_top_one_play:
//
//	类目词(A3): 排序后 top20 整单循环; 具体歌名: top1 单曲
func (p *Player) PlayOnlineKeyword(ctx context.Context, kw string) error {
	srcs := []string(nil)
	if p.SourcesFn != nil { // M13: 白名单热生效 (music.sources 含 soda 联动)
		srcs = p.SourcesFn()
	}
	songs := music.Search(ctx, kw, music.ActiveSources(srcs)...)
	if len(songs) == 0 {
		return fmt.Errorf("未搜到: %s", kw)
	}
	// [patch 2026-11-28 用户拍板] 评分器退役: 具体歌由 AI 从候选里挑 (类目词整单不走 AI)
	// qualityGate 只做数据卫生清洗 (试听碎片/翻唱标签), 不参与排名。
	clean := qualityGate(songs)
	if len(clean) == 0 {
		clean = songs // 清洗全灭时退回原始列表, 不让白名单逻辑饿死播放
	}
	log.Printf("  [选歌] %q 搜到 %d 条, 清洗后 %d 条", kw, len(songs), len(clean))
	for i, s := range clean {
		if i >= 5 && !router.IsCategoryKeyword(kw) {
			break
		}
		if i < 5 || (router.IsCategoryKeyword(kw) && i == 19) {
			log.Printf("  #%d %s - %s (%s, dur=%d)", i+1, s.Name, s.Artist, s.Source, s.Duration)
		}
	}
	if router.IsCategoryKeyword(kw) {
		// 类目词: 清洗后 top20 原序整单循环 (A3)
		top := clean
		if len(top) > 20 {
			top = top[:20]
		}
		return p.PlayList(ctx, top, "category:"+kw)
	}
	// 具体歌: M14 双路线 — AI 选歌开 = LLM 从候选挑 (M10 现状, 失败兜底平台原始序);
	// AI 选歌关 = 默认代码评分器 router.Rank 选 top1 (评分表见管理页「AI 选歌」卡)。
	if !p.aipickEnabled() {
		songKw, artist := splitArtistKw(kw, clean)
		ranked := router.Rank(clean, songKw, artist)
		if len(ranked) == 0 {
			ranked = []router.RankedSong{{Song: clean[0]}} // 理论不可达: Rank 保序返回
		}
		picked := ranked[0].Song
		log.Printf("  [选歌][代码评分] top1: %s - %s (%s, %d分) | kw=%q ar=%q | 候选 %d 条",
			picked.Name, picked.Artist, picked.Source, ranked[0].Score, songKw, artist, len(clean))
		return p.PlayList(ctx, []music.Song{picked}, "top1:"+kw)
	}
	picked := clean[0]
	t0 := time.Now()
	if p.llm != nil {
		var b strings.Builder
		for i, s := range clean {
			if i >= 20 {
				break
			}
			fmt.Fprintf(&b, "[%d] %s|%s|%s|%ds\n", i+1, s.Name, s.Artist, s.Source, s.Duration)
		}
		// 选歌预算 8s: 超时/网关挂/解析不出 → 平台原始序, 放歌永远比选得准优先
		actx, cancel := context.WithTimeout(ctx, 8*time.Second)
		raw, err := p.llm.Pick(actx, kw, b.String())
		cancel()
		if idx := parsePickIndex(raw, len(clean)); err == nil && idx >= 0 {
			picked = clean[idx]
			log.Printf("  [选歌] AI(%.1fs) 挑了 #%d: %s - %s (%s, dur=%d) | 平台原始序#1=%s",
				time.Since(t0).Seconds(), idx+1, picked.Name, picked.Artist, picked.Source, picked.Duration, clean[0].Name)
		} else {
			log.Printf("  [选歌] AI 失败(%v, %.1fs) → 平台原始序 #1: %s - %s",
				err, time.Since(t0).Seconds(), clean[0].Name, clean[0].Artist)
		}
	} else {
		log.Printf("  [选歌] 无 LLM 客户端 → 平台原始序 #1: %s - %s", clean[0].Name, clean[0].Artist)
	}
	return p.PlayList(ctx, []music.Song{picked}, "top1:"+kw)
}

// splitArtistKw: "周杰伦的晴天"/"周杰伦 晴天" → (歌名, 歌手)。歌手串必须真的出现在
// 搜索结果歌手列才认 (防误拆); 拆不出 → (原串, "")。3e1d5fd 引入, M10 曾退役,
// M14 复活: 供「AI 选歌关 = 代码评分」路线喂 (kw, ar) 双参。
func splitArtistKw(kw string, songs []music.Song) (string, string) {
	sep, sepLen := "", 0
	if i := strings.Index(kw, "的"); i > 0 {
		sep, sepLen = "的", len("的")
	} else if i := strings.Index(kw, " "); i > 0 {
		sep, sepLen = " ", 1
	}
	if sep == "" {
		return kw, ""
	}
	i := strings.Index(kw, sep)
	left := strings.TrimSpace(kw[:i])
	right := strings.TrimSpace(kw[i+sepLen:])
	lr, rr := []rune(left), []rune(right)
	// 歌手 2~6 字, 歌名侧 2~12 字
	if len(lr) < 2 || len(lr) > 6 || len(rr) < 2 || len(rr) > 12 {
		return kw, ""
	}
	for _, s := range songs {
		if strings.Contains(s.Artist, left) {
			return right, left
		}
	}
	return kw, ""
}

// qualityGate: 数据卫生清洗 —— 2026-11-29 M12.2 提升到 music 包公共层
// (语音主链与 admin 后台搜索共用, 候选质量口径一致); 此处仅留薄名, 避免 4 处调用点大改。
func qualityGate(songs []music.Song) []music.Song {
	return music.QualityGate(songs)
}

// parsePickIndex: LLM 回复 → 候选序号 (0-based)。捡不到 → -1
// 容错: "[3]" / "3。" / "第3首" / "3、七里香" 一律取第一个数字; 越界视为失败。
func parsePickIndex(raw string, n int) int {
	raw = strings.TrimSpace(raw)
	var num int
	var numFound bool
	for _, c := range raw {
		if c >= '0' && c <= '9' {
			num = num*10 + int(c-'0')
			numFound = true
		} else if numFound {
			break
		}
	}
	if !numFound || num < 1 || num > n {
		return -1
	}
	return num - 1
}
