# M0 · 验收基准 Fixtures（规格冻结）

> xiaoai-plus Go 版迁移的**及格线**。每条源自旧栈（xiaogpt + xiaomusic-online 0.4.13 + gomusic 白名单版）实际运行并经日志/真机验证的行为。
> Go 版对应功能完成 = 本文档全部条目绿灯。修订须注明日期与日志依据。
> 纪律：账号/凭据脱敏；外部不可控症状（小米云抽风）单独归类。

---

## A. 口令矩阵（command router）

| # | 语音输入（轮询捕获原文） | 期望行为 | 日志锚点 / 备注 |
|---|---|---|---|
| A1 | `云音乐晴天` | 裸词「云音乐」→ online_play("晴天")→ top1 单曲开播 ≤5s | opkey:云音乐 oparg:晴天；2026-11-28 实测 3s |
| A2 | `云音乐播放七里香` | 动词条「云音乐播放」优先于裸词命中（"播放"不得粘进歌名） | 动词族必须在裸词前（key 顺序=逗号序） |
| A3 | `云音乐粤语歌曲` | **类目词**：搜 28 条→评分排序→推 top20 整单循环，非 top1 单曲 | 类目后缀表=歌曲/金曲/情歌/老歌/音乐/舞曲/串烧/粤语歌/国语歌/热歌/歌单 |
| A4 | `在线音乐晴天`（在线音乐族同形态） | 同 A1；动词形态同 A2 | 追加族 2026-11-28 实测 3s 开播原版 |
| A5 | 单喊 `云音乐` / `在线音乐`（无后缀） | **空参护栏**：跳过不响应，不得发起空搜索 | oparg 为空 → continue |
| A6 | `在线音乐播放晴天` | 同 A2 语义（动词不得进歌名） | |
| A7 | `关机` | stop now 生效；xiaogpt 侧 group_force_stop | 旧栈由 xiaogpt 承担，Go 版统一 router |
| A8 | `云音乐电台` | ⚠️ 已知积案：完全匹配 singer_play 空参空转 | 迁移时可顺手修复或保持语义，须与用户确认 |
| A9 | `下一首` / `单曲循环` / `全部循环` / `随机播放` / `音量` / `继续` | 播放控制语义 1:1 | 控制面板=False 分支同样生效 |
| A10 | `AI 今天的日期` | AI 链路触发（keyword 模式＋连续对话模式），见 §C | 播放音乐中语音被盖=对话记录无新条目，非系统故障（排除项） |

完全匹配 > 模糊匹配（按 key_match_order 逗号序）；`分钟后关机` 参数取**前缀**（KEY_WORD_ARG_BEFORE_DICT），其余取后缀。

## B. 音乐搜索质量（music/scoring 移植基准）

- B1 搜索耗时 ≤0.5s（旧栈白名单三源 [kuwo,migu,soda] 后实测 0.34s；无死源超时等待）
- B2 `晴天` → top1 必须是**周杰伦原版**（示例 id `gomusic::kuwo|228908`，album 叶惠美）；排序日志印证
- B3 `真的爱你` → top1 Beyond 原版 ≈275.28s（源自 case：评分大小写永假 bug 已修——**歌手名比较必须 casefold**）
- B4 评分器规格（插件层综合评分，依日志反推）：
  - FAMOUS_ARTISTS（大小写折叠表）命中 +500
  - 时长 0 罚 -100（防 1-2s 跳拍/假流）
  - 标题命中「女声版/DJ版/cover/翻唱/live/feat」罚 **-1500**；专辑含「翻唱/致敬/cover」罚 -800
  - 平台权重：白名单源 kuwo/migu/soda 有效；OpenAPI- 前缀 +20
  - 类目词（§A3）绕过 top1 单曲挑选，直接取排序后 top20 推整单
- B5 外部内部两个评分器**不得混用**：`_search_top_one` 朴素打分器的「标题 startswith 关键词 +70」是 A3 必须绕开的坑（case：字面杂歌《粤语歌曲(宝藏单曲)》曾霸榜）
- B6 死平台必须不可达：netease/qq/kugou/qianqian/apple/bilibili 等不在默认白名单

## C. AI 对话链（provider + tts）

- C1 触发 → TTS 播报完成端到端 ≤10s（旧栈实测 9s：轮询捕获 1s + GLM 流式 + MiNA TTS 分段 0 错误）
- C2 LLM 端点：QwenPaw 网关 `http://106.53.220.204:8080/v1`（OpenAI 兼容，GLM-5.3）
- C3 掐原生回答时序：触发后 stop now（或 mute/等 8s）阻止小爱原生回复，再 TTS 播报 LLM 答案
- C4 GLM 无实时时钟——动态时间须注入 prompt 或话术规避（遗留决策项）
- C5 模型报答不落音箱日记（对话记录 API 读到的 self answer 不回环触发）

## D. 播放流与设备（mina/player）

- D1 did=78036127（hardware S12）；ubus 通道 play_url 推流
- D2 推流前先推 silence「搜索中」防哑（_before_play 语义）
- D3 源站 403（Referer 防盗链）→ 本地 proxy 自拉流必须 200（case：bilibili CDN 403 两连致命——proxy 必须带 Referer/UA 且失败重试）
- D4 单曲循环跳拍：1-2s 短流不得成曲（时长护栏）
- D5 ubus 下行 3012 / 超时 = 瞬时自愈型，须重试而非判死
- D6 停止推流后对话轮询立即恢复监听（stop now 与轮询互不饿死）

## E. 鉴权与运维（daemon）

- E1 token 双源兼容读：`~/.mi.token`（xiaogpt 格式）与 `conf/auth.json`（xiaomusic 格式）
- E2 token 失效 → 扫码重登（密码登录触发 70016 异地验证码，**禁止**密码流）；假登录完成（返回 70016 但显示"登录完成"）必须戳穿
- E3 token-first：有可用 token 跳过 login 调用（减少风控面）
- E4 看门狗语义：僵死自动重启，且 idle 时不误杀
- E5 日志：全链路关键字 grep 可达（收到消息/匹配到指令/排序后列表/推送歌单/已经开始播放/proxy status）

## F. 性能 / 资源基线（迁移成功判据）

| 指标 | 旧栈 | Go 版目标 |
|---|---|---|
| 常驻进程 | 4 个 ≈278MB | 1 个 ≤50MB |
| 口令端到端（捕获→开播） | 3-5s | ≤3s |
| AI 端到端 | ~9s | ≤8s |
| 搜索 | 0.34s | ≤0.34s |

## G. 灰度切换判据（M6）

1. shadow 双跑 7 天：口令识别一致率 ≥99%，指令执行 diff = 0
2. 全部 A-F 条目绿灯，真机语音连测一周无"喊不应"
3. 单进程常驻含内存达标后方可退役旧栈（旧栈 start_*.sh 保留为冷备 30 天）


---

## M1 验收记录（2026-11-28 14:41，真机全绿）

| 验收项 | 结果 | 证据 |
|---|---|---|
| E1 token 双格式读 | ✅ | source=~/.mi.token (micoapi[1] 模式), userId len=8 |
| 设备发现 | ✅ | device_list 1台: deviceID=3e731b26-ae1b-40ca-838e-d73a31fd8f98, hardware=S12, name=小米AI音箱, presence=online (与旧栈日志一致) |
| 单路轮询 | ✅ | 1000ms×20s 零错误; 真实响应结构对拍: {data:"json"}→{records:[{time,query,answers:[{tts:{text}}]}]}, records[1]存在 answers=[] 边界 (Go len 判断天然免疫) |
| D1 ubus TTS | ✅ | text_to_speech "我在线" 202 受理, 音箱实际发声 |

**M1 期间踩坑记录（重要，复用价值高）**：
- MiNA POST 全线是 **x-www-form-urlencoded**（aiohttp data= 语义），JSON body → 400 Missing deviceId。修正在 internal/mina/client.go do()
- requestId: GET 拼URL, POST 进form（"app_ios_"+30位随机）
- device_list 响应里 did 数字 ID **为空**（字段名非 "did"，可能是 miDid）→ FindByDID 当前匹配不到；M1 用 hardware+S12 命中无碍，**M3 撞见再修**
---

## M2-M6 验收记录（2026-11-28 14:45–14:53，真机全绿）

| 里程碑 | 验收项 | 结果 | 证据 |
|---|---|---|---|
| M2 | B1 搜索 0.5s | ✅ | go test: 晴天 23条 263ms (白名单 kuwo/migu 双源并行) |
| M2 | B2/B6 白名单 | ✅ | top1=kuwo 228908 原版晴天; 无死平台混入 |
| M2 | D3 防盗链 | ✅ | ResolveURL+Fetch HTTP 200 (buildReq 头语义 1:1 平移) |
| M3 | A1 完全匹配 | ✅ | "云音乐晴天"→online_play arg=晴天 |
| M3 | A2 裸词/动词排序 | ✅ | "云音乐"/"在线音乐" 殿后; 13 词族表全命中 |
| M3 | A3 类目词整单 | ✅ | "云音乐粤语歌曲"→top20 整单循环, top1=富士山下-陈奕迅(陈奕迅 FAMOUS 500 分) 与旧栈排序一致 |
| M3 | A9 控制链 | ✅ | 下一首/全部循环/关机 同进程窗口全命中执行 (isPlaying 状态机贯穿) |
| M3 | B4 评分公式 | ✅ | 晴天 900 分 = title 400 + FAMOUS 500, 与旧栈公式一一对应 |
| M3 | D1/D2 推流防哑 | ✅ | silence 先推 + play_by_url; **音箱真实回连铁证: "stream 被拉取 ... UA=xiaoai from=192.168.6.224:49315"** |
| M4 | C1-C3 AI 链 | ✅ | "AI 今天的日期"→掐原生→GLM-5.3 答(2.3s)→TTS 播报受理 |
| M5 | E 运维 | ✅ | launchd com.xiaoai.plus: KeepAlive+RunAtLoad+ThrottleInterval 10, 崩溃自动重拉, 日志 ~/Library/Logs/xiaoai-plus.log |
| M6 | G1 shadow 双跑 | 🕐 **计时中** | launchctl load 2026-11-28 14:53, shadow PID=51169, [shadow] 捕获模式只记录不执行; 7 天判据起算 |

**M2-M6 踩坑记录（比 M1 更值钱）**：
1. **`-query` 自注入短命窗口杀流假失败案**: 自注入模式 handle 后 2s 退进程 → 音箱回连 :18092 时 server 已死 → curl 000 + ubus 101 invalid。修正: 自注入保活 12s + 常驻进程永不退。(M3 最大坑)
2. **URL 中文 percent-encode**: 手写 Replacer 漏中文 → 换 `net/url.Values.Encode()`。ubus 受理 202 ≠ 设备开播成功, 回连日志才是铁证。
3. **xiaogpt 原进程已死(13:27)**: AI 对话位空缺, 新栈 M4 顺势接盘无抢占冲突; 旧 xiaomusic(49258, :18091)仍活, M6 期音乐口令仍由旧栈执行, 双栈各管一面直至 shadow 判据达标切流。
4. GLM-5.3 是 reasoning 模型: max_tokens<100 会全耗在思考段, 语音答案要留 800。
5. key 不复制: runtime 原位读 xiao_config.json(600) openai_key 字段, 不落地第二份。

## 遗留与后续
- soda 加密流(stream server 解密) shadow 期补全后归队三源
- GLM 实时时间注入方案(prompt 动态注入 vs 话术规避)沿旧案待用户拍板
- M6-G1 7 天一致率判据: log.aggregation 由 xiaoai.stackhealth 每日跑 diff 报告(tasks.json 已有 crontab 骨架)
- 旧栈 xiaogpt 尸体待 shadow 达标后一并退役, start_*.sh 保留 30 天冷备


---

## soda 尾款验收记录（2026-11-28 15:10，诚实收官）

**工程面**：soda 解密链代码完工（`internal/music/soda.go`: ResolveSoda+FetchSoda; player stream server soda 分支; http.ServeContent 直接吃 bytes.Reader）+ 编译全绿 + 真实流量逐段执行验证。

**上游边界（关键新认知，纠正历史档）**：
1. `/luna/search` 匿名搜索 → **HTTP 200 + 空 body**（字节系静默风控，对齐 M0 记忆里 QQ 风控同型手法；curl 原始复现实锤）——旧栈所谓"soda 三源白名单"的搜索通道**从未真正匿名可用过**，晴天播放一直靠 kuwo。
2. TopList 通道匿名可用（热歌榜 30 榜×50 曲，DownloadInfo 出 m4a 6.1MB 完整曲 URL）——但 **PlayAuth len=0**：解密密钥绑账号，匿名态 `DecryptAudio` 必败 "auth data too short"。
3. `TestSodaTopListToDecryptBoundary` 验收口径 = 代码链全程真实执行 + 错误正确传播 + 边界断言（匿名预期拒授权）。soda QR 登录拿到 cookie 后白名单归队，该测试自动转全绿口径。

**白名单修正**：`DefaultSources = [kuwo, migu]`（soda 匿名搜索空转只增加并发空往返，回退双源——行为与"晴天 369ms/23 条"的原基准一致）。

**回归**：新二进制全链复验晴天 900 分 top1 开播 ✓；launchd shadow 热换复位 PID=51772 ✓。


---

## 切流决策记录（2026-11-28 15:14，用户拍板，M6 提前）

**用户指令**：「python 老版的都停了，用我们 3合1 的 go 版本开始」——废弃 shadow 7 天判据，直接退役旧栈+新栈转执行模式（用户主权拍板）。

**退役清单（全部执行）**：
- xiaomusic 主进程(49258, :18091) + node js_plugin(49262) → kill 清零
- go-music-api-bin(48869, launchd com.gomusic.api) → unload（新栈进程内 replace 复用其源码，服务无消费者）
- stackhealth 巡检(launchd, 有 restart_xgpt/restart_xm 拉活逻辑) → **先卸**防拉活
- xiaogpt 尸体(13:27 已死) → 无需处理
- 未动：bm_share(18080 StudyOnTV) 学习服务与新栈无关，**确认无恙**
- 冷备：start_online.sh / start_xiaogpt.sh / gomusic-api-bin 按 M6 判据保留 30 天

**切流终态**：xiaoai-plus 常驻 **PID=51972，「轮询启动 [语音执行] 模式」**，stream :18092，launchd KeepAlive 自愈。

**切流日抓的真 bug（完全匹配分支空参护栏缺失）**：「云音乐放首歌」等裸动词族完全匹配后 arg="" 直通 PlayOnlineKeyword 会空关键词打三方搜索——engine.go 完全匹配分支补 A5 护栏 + `TestGuardNakedVerb` 单测 PASS。

**语音冒烟**：轮询解析(M1)+执行链(M3 自注入)均有独立验收,拼合即全链。真正自然语音由用户喊话确认。


---

## 事故记录：code=999 崩溃循环（2026-11-28 15:19–15:21）

- **根因**：`userprofile.mina.mi.com /conversation** 间歇**返回 code=999**（风控型，无消息体，20-30s 一拨）。poll.go Run 旧逻辑"PollOnce 一错即 return err"→进程终→launchd 10s 重拉→**62 次进程重启循环**；用户喊话落在死亡空窗即无响应（"不行啊"的用户体感来源）。
- **音乐链无辜**：15:20:21 循环间隙成功捕获「云音乐晴天」→900 分→开播→音箱 :49394-96 三连回连拉流——链路本身全绿，被空窗摧毁的是**可用性**。
- **修复**：Run 重写——瞬时错误指数退避（1s→封顶 32s）循环内消化+失败计数日志（首错+每 5 次一行）；恢复清零；**进程永不因 API 单点错误退出**。
- **验证**：PID 52168 连续存活 77s+（旧逻辑 20~30s 必死）、修复后 0 重启。
- **铁律**：常驻轮询服务的 API 瞬时错误（999/3012/网络抖动）一律在轮询层退避消化，不外泄为进程退出。

---

## M7: web 管理后台 (2026-11-28 15:33 完成) — 原型即成品

**需求**: ①音乐/GPT 开关管理 ②触发关键字可配置+多场景。

**架构 (单进程单端口)**: 与流服务同端口 18092 复用 ServeMux
- `/admin` = ▸嵌入式单页 (go:embed, 零前端依赖, 手机优先响应式)
- `/api/status|config|services|scenarios|logs` = REST 面
- Mux() 签名 http.Handler → *http.ServeMux 仅为挂载

**核心机制: State 热状态容器** (internal/admin/state.go)
- handle 闭包每次从 State 读: Engine()/EnabledMusic/EnabledAI/ActiveKeywords/AIClient()
- PUT 配置 → config.Save(600) 落盘 + Swap() 锁内重建 Engine/provider → **无需重启进程**
- 关开关 → handle 打「服务开关拦截」log + stats.rejected 计数
- services 是 config v2 新字段; v1 存量首次启动自动视为双开

**场景数据模型**: config.Scenario{name, ai_keywords, word_dict, match_order}
= 一套触发词档案包。切换场景=整套词表热切换 (不做多对多)。MigrateScenarios() 把 v1 的
music.word_dict(24词)+ai.keyword 自动打包为「默认」场景, 幂等。SanitizeScenarios 消解重名。

**前端** (internal/admin/web/admin.html, ~470 行单文件):
iOS 风格开关/场景 chips(增删切换)/口令行编辑(↕排序=匹配优先级)/AI 触发词 tag/高级折叠
(baseurl/model/prompt, api_key 永不下发, PUT 空=保留旧值)/日志 tail 自动刷新。

**验收** (15:33 全绿): build+7 单测过; kickstart 重启 → 日志「场景数=1 active=默认,
admin 已挂载」; curl: status/admin 页/scenarios(24词迁移) 全通; PUT services music=false
→热换生效 log+status 变化; 新建「儿童模式」场景+激活 → active 切换+落盘 v2 keys 确认;
全部还原(双开+默认场景激活)。备份 config.json.bak-admin-20261128。儿童模式场景留作示例。

**入口**: http://192.168.6.140:18092/admin (手机电脑均可; 需与音箱同 WiFi)
**已知取舍**: 内网无鉴权(对齐旧栈 8090); Online=启动时 presence 快照; 统计进程内易失。
