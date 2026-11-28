# xiaoai-plus

小爱音箱一体化服务（Go 单二进制, 替代 xiaomusic+xiaogpt 双栈）: 轮询 → 口令/路由 → (音乐搜索评分推流 | AI 对话 TTS) → launchd 常驻。

## 状态: M0-M5 完成 · M6 shadow 双跑计时中 (2026-11-28 14:53 起算)

**验收基准: tests/fixtures/acceptance-m0.md（M1 真机验收 + M2-M6 验收记录都在里面）**

## 架构（与 milestones M0-M6 对应）

```
cmd/xiaoai/main.go          全链入口 (M3)
internal/mina/              MiNA SDK Go 版: client/token/device/player/poll (M1)
internal/music/             音乐内核: 白名单搜索+ResolveURL+Fetch 防盗链 (M2, 复用 ../gomusic)
internal/router/command/    口令引擎: 完全+模糊匹配+空参护栏 (M3)
internal/router/scoring.go  评分器: title/artist/FAMOUS/dur0/翻唱罚 (M3)
internal/player/            播放状态机+队列+循环+stream server(:18092) (M3)
internal/provider/llm.go    GLM-5.3 网关客户端(原位读 key) (M4)
assets/silence.mp3          防哑静音 (D2)
```

## 运行

```bash
# 构建
GOPROXY=off go build -o xiaoai-plus ./cmd/xiaoai

# 自注入验收 (不经语音, 不与旧栈冲突)
./xiaoai-plus -query "云音乐晴天"
./xiaoai-plus -query "云音乐晴天;下一首;全部循环;关机"
./xiaoai-plus -query "AI 今天的日期"

# 语音执行窗口 (需临时停旧栈口令轮询, 防双执行)
./xiaoai-plus -runtime-sec 90

# M6 shadow 常驻 (launchd: com.xiaoai.plus) —— 已上线, 只记录不执行
launchctl list | grep com.xiaoai.plus
tail -f ~/Library/Logs/xiaoai-plus.log   # [shadow] 捕获行
```

## 关键约定
- **配置文件 `config.json`（600 权限）**——三合一切流后的正式配置中心：
  - `ai.api_key / base_url / model / keyword[] / prompt`——AI 网关与触发词（原借道旧栈 xiaogpt json 的 key 已原子迁出）
  - `music.word_dict / match_order`——**口令触发表全量显式化**（24 条与引擎内置 1:1，加词改词直接编辑 json）
  - `music.sources`——白名单源；`stream.host/port`——音箱回连地址
  - 改完生效：`launchctl unload+load ~/Library/LaunchAgents/com.xiaoai.plus.plist`；字段空缺自动回默认，配置坏了不杀常驻
- 流端口 **18092**；播放队列 URL 全部 percent-encode（net/url）。
- **常驻进程不可短命**: 音箱回连拉流依赖 server 存活; `-query` 模式已内置 12s 保活。
- GLM-5.3 是 reasoning 模型: max_tokens<100 会全耗在思考段, 语音答案要留 800。
- soda 代码链已完工（internal/music/soda.go, stream server 分支就位）但上游匿名态双风控（搜索 200+空body / PlayAuth 空不吐密钥），**QR 登录拿 cookie 后归队**。
- go.mod 用 `replace` 指向 `../gomusic/{src,music-lib}`, 构建需 GOPROXY=off 本地缓存或网络。

## M6 切流判据（7 天 shadow）
1. [shadow] 捕获 vs 旧栈执行 diff=0 · 口令一致率≥99%
2. 全 A-F 条目绿灯
3. 达标后: launchd 参数 `-shadow` 去除 → 新栈接管 → 旧栈脚本保留 30 天冷备

## M7 web 管理后台 (2026-11-28)

同进程同端口 (stream 18092): **http://<本机IP>:18092/admin**

- 服务开关: 音乐 / AI 两大开关, PUT 即时热生效 (无需重启)
- 触发词·多场景: 场景=口令表+AI触发词的档案包; 新建/切换/增删词全图形化, 保存即热换引擎
- 高级: AI base_url/model/prompt 在线改 (api_key 不下发页面, 空=保留)
- 实时日志: /api/logs tail 200 行, 前端可自动刷新
- API: GET/PUT /api/{status,config,services,scenarios}, GET /api/logs

```bash
curl http://<本机IP>:18092/api/status  # 状态巡检一步到位
curl -X PUT http://<本机IP>:18092/api/services -d '{"music":false,"ai":true}'
```

## M8 执行提示音 earcon (2026-11-28 15:42)

命中我方指令先 TTS 报幕, 耳朵可分辨是谁在处理 (管理页「执行提示音」卡可关/改文案):
- 开播/切歌: 「在线音乐」→ 1.2s → 推歌 (sleep 防 TTS 被歌顶掉)
- AI: 「AI 对话」→ (GLM 2~4s) → 答案播报; loop_*/stop 无声 (歌继续/静默即结果)
- 存量 config 无 confirm 键 → 默认开; 写过 → 尊重原值, 空文案兜默认文案
