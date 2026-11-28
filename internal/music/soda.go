package music

// SodaServing: soda 加密流进程内拉取+解密 (M3 尾款, 平移旧栈 handler StreamMusic soda 分支)
// 搜库三源归队: kuwo / migu / soda

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/guohuiyuan/go-music-api/service"
	sodalib "github.com/guohuiyuan/music-lib/soda"
)

// ResolveSoda: 曲目 → soda 下载信息(含 PlayAuth)。stream server 与单测共用此同路径。
func ResolveSoda(song Song) (*sodalib.DownloadInfo, string, error) {
	return service.ResolveSodaDownloadInfo(&song, "")
}

// FetchSoda: 拉加密流并解密, 返回解密音频的 *bytes.Reader (实现 ReadSeeker, 可直接交 http.ServeContent)。
// Preview 曲目(30/60s 试听)同样可播, 由上层调度词去留。
func FetchSoda(ctx context.Context, info *sodalib.DownloadInfo) (*bytes.Reader, error) {
	if info == nil || info.URL == "" {
		return nil, fmt.Errorf("music: soda empty url")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", uaCommon)
	hc := &http.Client{Timeout: 30 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		return nil, fmt.Errorf("music: soda upstream %d", resp.StatusCode)
	}
	encrypted, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	plain, err := sodalib.DecryptAudio(encrypted, info.PlayAuth)
	if err != nil {
		return nil, fmt.Errorf("music: soda decrypt: %w", err)
	}
	return bytes.NewReader(plain), nil
}
