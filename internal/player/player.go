// Package player: 播放状态机 + 本地流服务 (M3)
// 规格: D2(silence 先推)/D4(跳拍护栏)/队列推进(全部循环)
package player

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mac/xiaoai-plus/internal/mina"
	"github.com/mac/xiaoai-plus/internal/music"
	"github.com/mac/xiaoai-plus/internal/router"
)

// StreamConfig: 音箱从本机拉流的 HTTP 服务
type StreamConfig struct {
	Host    string // LAN IP (http://192.168.x.x); 空则自动探测
	Port    int    // 18092 (避开旧栈 18091)
	Silence string // assets/silence.mp3 绝对路径
}

type Player struct {
	mu      sync.Mutex
	dev     *mina.Device
	minaCl  *mina.Client
	cfg     StreamConfig
	q       []music.Song
	cur     int
	loop    string // one/all/seq/sin/random
	playing bool
	stopCh  chan struct{}
	stopped func() // 播放停止回调(触发台)
}

func New(dev *mina.Device, c *mina.Client, cfg StreamConfig) *Player {
	return &Player{dev: dev, minaCl: c, cfg: cfg, loop: "all", stopCh: make(chan struct{})}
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
	return p.playCurrent(ctx, listName)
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
func (p *Player) playCurrent(ctx context.Context, listName string) error {
	p.mu.Lock()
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
	return nil
}

// scheduleNext: 按时长调度下一首 (D4 跳拍护栏: duration<5s 视为坏流, 直接推下一首即跳过)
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
		if !p.playing || p.stopped == nil {
			p.mu.Unlock()
			return
		}
		switch p.loop {
		case "one":
			p.mu.Unlock()
			_ = p.playCurrent(context.Background(), "loop_one")
			return
		case "sin": // 单曲播放: 播完即停
			p.playing = false
			p.mu.Unlock()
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
					return
				}
			}
		}
		p.mu.Unlock()
		_ = p.playCurrent(context.Background(), "queue")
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
	return p.playCurrent(ctx, "next")
}

func (p *Player) Prev(ctx context.Context) error {
	p.mu.Lock()
	if !p.playing || len(p.q) == 0 {
		p.mu.Unlock()
		return fmt.Errorf("无我方播放会话(playing=%v 队列=%d), 放行给原生", p.playing, len(p.q))
	}
	p.cur = (p.cur - 1 + len(p.q)) % len(p.q)
	p.mu.Unlock()
	return p.playCurrent(ctx, "prev")
}

func (p *Player) SetLoop(mode string) {
	p.mu.Lock()
	p.loop = mode
	p.mu.Unlock()
}

func (p *Player) Stop(ctx context.Context) error {
	p.mu.Lock()
	p.playing = false
	if p.stopped != nil {
		p.stopped()
		p.stopped = nil
	}
	p.mu.Unlock()
	return p.minaCl.Stop(ctx, p.dev.DeviceID)
}

func (p *Player) IsPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.playing
}

// ── M9 BrainLink Phase B: 播放状态快照 (供 /api/v1/status 与 agent 查询) ──

type SnapEntry struct {
	Name   string `json:"name"`
	Artist string `json:"artist"`
	Source string `json:"source"`
}

type Snapshot struct {
	Playing bool       `json:"playing"`
	Current *SnapEntry `json:"current,omitempty"`
	Loop    string     `json:"loop"`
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
	songs := music.Search(ctx, kw)
	if len(songs) == 0 {
		return fmt.Errorf("未搜到: %s", kw)
	}
	// [patch 2026-11-28 七里香案] "X的Y" / "X Y" 结构拆歌手, 喂给评分器 ar 参数:
	// kw="周杰伦的七里香" → 名=七里香 歌手=周杰伦 (artist 命中 1000 分, 干净胜出)
	kwFor, arFor := splitArtistKw(kw, songs)
	ranked := router.Rank(songs, kwFor, arFor)
	// 打印 top 决策过程 (排障锚点, 对齐旧站"排序后列表信息")
	for i, rs := range ranked {
		if i >= 3 && !router.IsCategoryKeyword(kw) {
			break
		}
		if i < 3 || i == 19 {
			log.Printf("  #%d %d分 %s - %s (%s, dur=%d)", i+1, rs.Score, rs.Song.Name, rs.Song.Artist, rs.Song.Source, rs.Song.Duration)
		}
	}
	if router.IsCategoryKeyword(kw) {
		// 类目词: top20 整单循环 (A3)
		var top []music.Song
		for i, rs := range ranked {
			if i >= 20 {
				break
			}
			if rs.Score >= 0 { // B4: 负分=翻唱渣歌, 整单也不收
				top = append(top, rs.Song)
			}
		}
		if len(top) == 0 {
			return fmt.Errorf("类目词全负分: %s", kw)
		}
		return p.PlayList(ctx, top, "category:"+kw)
	}
	// 具体歌名: top1 单曲开全部循环队(只在队列含 top1, 后续由类目别的方式推进)
	return p.PlayList(ctx, []music.Song{ranked[0].Song}, "top1:"+kw)
}

// splitArtistKw: "X的Y" / "X Y" 结构且 X 真是结果集歌手时, 拆 kw 成 (歌名, 歌手)
// 保障: "你的样子" 这类歌名自带"的"——先验证 X 出现在结果的 artist 字段里才敢拆,
// 验证不过就整串当歌名 (评分器 Contains 方向还有一道弱命中兜底)。
func splitArtistKw(kw string, songs []music.Song) (string, string) {
	// 优先 "的" 分隔, 其次空格 (api/v1 "周杰伦 晴天" 拼接格式)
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
