// Package music: xiaoai-plus 音乐内核 (M2 —— 吞并 gomusic)
// 复用 ~/xiaoai_stack/gomusic/{src,music-lib} (module replace), 白名单三源进程内并行搜索。
// 规格: acceptance-m0.md §B1(0.5s)/B6(白名单)/D3(防盗链)
package music

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/guohuiyuan/go-music-api/service"
	"github.com/guohuiyuan/music-lib/model"
)

// 白名单: kuwo 128k 稳定 / migu 无损原版权
// soda 代码链已完工(internal/music/soda.go) 但上游匿名态双风控:
//
//	① /luna/search 200+空body   ② PlayAuth len=0(密钥绑账号, QR 登录拿 cookie 后归队)
//
// 实测证据: tests/fixtures/acceptance-m0.md M3 尾款记录
var DefaultSources = []string{"kuwo", "migu"}

// ActiveSources: M13 —— 配置白名单生效化 (music.sources 非空则按它, 否则回落默认)
// 由调用方注入 State 快照 (player.SourcesFn / admin API), 热换配置即刻生效。
func ActiveSources(cfgSources []string) []string {
	if len(cfgSources) > 0 {
		return cfgSources
	}
	return DefaultSources
}

type Song = model.Song

// Search: 白名单三源并行搜索 (行为 1:1 平移 go-music-api UnifiedSearch: 每源独立 goroutine, 失败源静默丢弃)
// M3 将在返回值上叠加评分排序 (fixtures §B4-B5)。
func Search(ctx context.Context, keyword string, sources ...string) []Song {
	if len(sources) == 0 {
		sources = DefaultSources
	}
	var (
		mu   sync.Mutex
		all  []Song
		wg   sync.WaitGroup
		once sync.Once
	)
	for _, src := range sources {
		wg.Add(1)
		go func(s string) {
			defer wg.Done()
			fn := service.GetSearchFunc(s)
			if fn == nil {
				return
			}
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			_ = cctx // music-lib 搜索为同步 HTTP, 超时以 http.Client 默认为准; 5s 护栏见 TODO(M3 换可中断搜索)
			res, err := fn(keyword)
			if err != nil {
				once.Do(func() { /* 首个失败源仅记录, 不中断 */ })
				return
			}
			for i := range res {
				res[i].Source = s
			}
			mu.Lock()
			all = append(all, res...)
			mu.Unlock()
		}(src)
	}
	wg.Wait()
	return all
}

// Resolved: 可播直链
type Resolved struct {
	URL     string
	Quality string
	Ext     string
}

// ResolveURL: 曲目 → 可播直链 (平移 StreamMusic 的 ResolveDownloadURL 调用)
func ResolveURL(song Song, quality string) (Resolved, error) {
	src := song.Source
	if src == "" || song.ID == "" {
		return Resolved{}, fmt.Errorf("music: song missing source/id")
	}
	r, err := service.ResolveDownloadURL(src, &song, quality)
	if err != nil {
		return Resolved{}, err
	}
	if r.URL == "" {
		return Resolved{}, fmt.Errorf("music: empty url for %s/%s", src, song.ID)
	}
	return Resolved{URL: r.URL, Quality: r.Quality, Ext: song.Ext}, nil
}

// 防盗链头 (1:1 平移 handler.buildReq; fixtures D3)
const (
	uaCommon    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/134.0.0.0 Safari/537.36"
	uaMobile    = "Mozilla/5.0 (iPhone; CPU iPhone OS 9_1 like Mac OS X) AppleWebKit/601.1.46 (KHTML, like Gecko) Version/9.0 Mobile/13B143 Safari/601.1"
	refNetease  = "http://music.163.com/"
	refBilibili = "https://www.bilibili.com/"
	refMigu     = "http://music.migu.cn/"
)

// Fetch: 拉流 (防盗链头 1:1)。返回上游 http.Response, 调用方负责 Close。
// TODO(M5): soda 加密流解密(service.ResolveSodaDownloadInfo + soda.DecryptAudio)——
// 晴天/华语金曲主走 kuwo/migu, soda 播放链在 M3 shadow 期用真实流量验。
func Fetch(ctx context.Context, song Song, quality string) (*http.Response, error) {
	r, err := ResolveURL(song, quality)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", uaCommon)
	switch song.Source {
	case "bilibili":
		req.Header.Set("Referer", refBilibili)
	case "netease":
		req.Header.Set("Referer", refNetease)
	case "migu":
		req.Header.Set("User-Agent", uaMobile)
		req.Header.Set("Referer", refMigu)
	case "qq":
		req.Header.Set("Referer", "http://y.qq.com")
	}
	hc := &http.Client{Timeout: 15 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		return nil, fmt.Errorf("music: upstream %d %s %s", resp.StatusCode, song.Source, song.ID)
	}
	return resp, nil
}
