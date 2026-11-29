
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

## M10.1: passToken 自愈链（2026-11-29 20:05–20:13, ab24d3a..8f93051）

- **事故**：用户报"对话在线播放、AI 对话都没触发"→ 诊断 `~/.mi.token` serviceToken 自然过期（401 持续 34h+，776 次退避）。用户质问"配置过登录密码为什么不自己登录"。
- **两条真相**：① 账密自动登录是死路——小米异地风控 70016（3 月实测），且密码明文落盘是隐患；② 但 passToken（长效凭据）一直在盘上没人用它续期——**设计盲区，用户直觉是对的**。
- **手工救活验证通路**（20:05，未扫码）：serviceLogin(sid=micoapi) 携 passToken → location/nonce/ssecurity → clientSign=base64(sha1("nonce="+nonce+"&"+ssecurity)) → location&clientSign 收新 serviceToken → 写回 micoapi[1]。与 miservice `_securityTokenService` 同款。
- **固化**（8f93051）：`micotoken.go` micoapi 续期;main.go `authSelfHeal` 双源（auth.json 优先/~/.mi.token 兜底）+ **启动自愈**（事故复盘第二层：坏 token 曾在启动 DeviceList 探活就被拦成待绑定模式，自愈根本没机会跑——启动探活改先自愈再判定）;poll.go `OnAuthError` 钩子 + 触发扩展（401 立即/连败 3 次也试，**实测注入坏 token 得 code=999 而非 401**，不能只认 ErrAuth）+ 10 分钟频控；auth/status 加 `alive` 探活字段（事故时面板假报"已绑定"——只查文件不查实效）。
- **真机全绿**（20:12）：注入 INVALID token → 启动自愈 → 续期+热换成功 → 正常链启动轮询，盘上 token 自动写回健康新值（sXE JMj…）。从此 token 过期=服务自己救自己，用户无感。
- 备忘：`~/.mi.token.bak-20261129`（事故前真值）；`/tmp/mi_token_real_st.txt`（实验暂存）。
