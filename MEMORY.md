
## M11 A+B 落地(76877e7,19:32)

- **A admin 前端零重启**:pageHandler 改运行时读 `internal/admin/web/admin.html`(Missing 时兜底 `//go:embed` 版)。验收:改文案→curl /admin 立即新政(进程 PID 未动)。从此改前端不再重启进程=不再掐歌。
- **B 播放队列断点恢复**:Player 加 `snapPath`,`playCurrent` 尾 saveSnap→`state/player.json`(队列+cur+loop);`Stop`/`sin`(`case "sin"`)/`seq` 到尾会清点。`main.go` boot 在流服务就绪后 `pl.Restore()`——坏文件静默冷启动不拦开机。真机验收:播放中 kickstart→**1.5 秒后音箱自动续唱:**"B案 恢复: 队列 1 首"。
- 快照存 `music.Song` 序列化(Song 本身全额 json tags),恢复走 playCurrent 动态拉新链,不依赖会过期的 kuwo/migu 存盘旧 URL。

- 值得记住:19:05:12→19:15 系列事故全部闭环——缓过来音响已在放 curl 验收曲(粤语歌-迪康 单曲);纪律再重申:重启不再是敏感操作(有 B 兜底)。

## M10: 管理台账绑定 + 音箱探测（2026-11-28 21:35–21:56, f6983ff→7fcd6fd）

- **需求**（用户）：xiaoai-plus web 控制台缺两块——小米账号绑定登录 + 局域网音箱探测。全新装机此前须命令行手动放 token，token 失效即全链瘫痪。
- **QR 扫码绑定（Go 移植）**：`internal/mina/qrauth.go` 移植 hanxi/xiaomusic `qrcode_login.py` 协议（sid=mijia，米家 App 扫码）：serviceLogin → longPolling/loginUrl → lp 长轮询扫码 → location 回调收 serviceToken → 写 `state/auth.json`（600，与 xiaomusic auth.json 字段同构）。**关键先例实锤：mijia sid 的 serviceToken 直接可喂 mina API**（现役 3 月扫码产物即此格式跑通至今）。协议坑：Go 手动设 Accept-Encoding 会禁自动解压（勿设）；"&&&START&&&" 剥头；无 passToken 时须显式传空 cookie 值。
- **六个新端点**（`internal/admin/auth.go`）：`/api/auth/status|qr/start|qr/wait`、`/api/devices`(云端列表+一键设主设备)、`/api/lan/scan`(ping /24 并发48+arp+OUI+主机名全量反查)、`/api/restart`(kill TERM, launchd KeepAlive 自动拉起)。token 自动续期守护 6h 检查、<7 天 passToken 静默刷（+30 天滚动）。
- **token 软失败改造（main.go）**：LoadToken 失败不再 Fatal——待绑定模式：admin/配置/扫码面全活，poller/Restore/mountV1 dev-nil 守卫。端到端故事闭环：**失效→面板扫码→设备表选主设备→一键重启→语音链接管，全程浏览器**。
- **did 悬案收口（M1 遗留"did 字段为空"）**：device_list raw 落日志考据——v2 接口真名字段是 **miotDID**(字符串)，"did" 恒 0。Device.MiotDID+`DID()` 归一化坑已修。
- **真机验收全绿**（21:52–21:55）：devices did="78036127"/current=true；lan/scan 224=miaisoundbox.lan 置顶高亮(小米 OUI 3C:BD:3E)；qr/start 真实出码(login_url+qr_png base64)；旧功能零回归（B案续唱粤语歌+轮询正常）。
- **仓库卫生**：.gitignore 从空白改为显式封堵（config.json/state//*.bak/二进制）；踩坑：顶层遗留 `xiaoai` 二进制与 985B `MEMORY.md`(M11 笔记，非空文件,cat 命令缺失误判后已 rm --cached→restore 双向修复)；"MEMORY.md"项目根名与工作区撞名易混。
- 服务现状：launchd PID 随 kickstart 已切新二进制，`:18092/admin` 即含新卡片。
