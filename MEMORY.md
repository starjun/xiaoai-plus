
## M11 A+B 落地(76877e7,19:32)

- **A admin 前端零重启**:pageHandler 改运行时读 `internal/admin/web/admin.html`(Missing 时兜底 `//go:embed` 版)。验收:改文案→curl /admin 立即新政(进程 PID 未动)。从此改前端不再重启进程=不再掐歌。
- **B 播放队列断点恢复**:Player 加 `snapPath`,`playCurrent` 尾 saveSnap→`state/player.json`(队列+cur+loop);`Stop`/`sin`(`case "sin"`)/`seq` 到尾会清点。`main.go` boot 在流服务就绪后 `pl.Restore()`——坏文件静默冷启动不拦开机。真机验收:播放中 kickstart→**1.5 秒后音箱自动续唱:**"B案 恢复: 队列 1 首"。
- 快照存 `music.Song` 序列化(Song 本身全额 json tags),恢复走 playCurrent 动态拉新链,不依赖会过期的 kuwo/migu 存盘旧 URL。

- 值得记住:19:05:12→19:15 系列事故全部闭环——缓过来音响已在放 curl 验收曲(粤语歌-迪康 单曲);纪律再重申:重启不再是敏感操作(有 B 兜底)。
