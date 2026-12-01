# xiaoai-plus

**小米（小爱）音箱一体化 AI 化改造栈** —— Go 单二进制替代 xiaogpt + xiaomusic 双栈：云端轮听语音→口令引擎→（多源音乐搜索推流 | AI 对话 TTS），自带 Web 管理台，全配置热生效。

- 纯云端 MiNA 协议，**无需刷机**，全型号小爱音箱可玩（真机 Soundbox S12 验收）
- 不改音箱、不装 App，拿回对话权：说的每句话由你定义的引擎接管

## 特性

**音乐**
- 多源聚合搜索（酷我/咪咕/QQ/网易云等白名单源，源可增删），跨源去重
- 音质卫生清洗：试听碎片、翻唱/女声版/DJ 版标签重罚
- **AI 选歌 / 代码评分双模式**：GLM 从候选挑最贴切，或用能量化解释的评分器（标题+400/歌手+1000/翻唱−1500，面板一览）
- 类目词整单循环（「粤语歌曲」→ top20 连播），单点歌智能选一首
- 队列快照持久化，重启断点续播；全部循环/单曲/随机
- 防哑静音推流兜底（D2 铁律：先推流再放歌，干掉 8 秒哑窗）

**AI 对话**
- **双模式**：转发本机 QwenPaw agent（带工具/记忆/技能，能反控音箱/查日程/干私活），或直连任意 OpenAI 兼容 API（DeepSeek/GLM/Kimi…）
- 降级铁律：agent 不可达自动回落 API 直调，服务永不哑
- 独立选歌模型（可用轻量 Flash 模型省 token）
- 对话模型支持从网关拉取模型清单下拉选择

**Web 管理台（同进程 :18092/admin，手机可用）**
- 音乐 / AI 服务开关，PUT 即时热生效
- 场景口令表图形化管理（触发词、口令、多场景一键切换）
- AI 配置在线改（base_url / model / prompt / api key 不下发页面）；对话模式当前生效状态 + 最近一轮实际链路（agent 回话 / 降级直调）实时可见
- 白名单源管理、执行提示音 earcon、ntfy 手机推送、实时日志 tail

**工程**
- 单二进制零依赖部署（vendor 全量打包，克隆即 build）
- 配置坏不杀常驻，原子热加载
- 自注入模式 `-query "云音乐晴天"` 本地验收全链，不经语音
- launchd 常驻 + 队列快照，重启自愈

## 架构

```
cmd/xiaoai/            全链入口: 轮询→引擎→播放/AI 分发
internal/mina/         MiNA SDK Go 版: 登录/设备/对话记录/TTS/PlayURL
internal/music/        多源搜索 + 数据卫生清洗 + 拉直链 防 403
internal/router/       口令引擎: 完全/模糊匹配、类目词、评分器
internal/player/       播放状态机 + :18092 流服务 + 队列快照
internal/provider/     OpenAI 兼容网关客户端 + AI 选歌
internal/admin/        Web 管理台 (embed 单文件 admin.html)
assets/silence.mp3     防哑静音
```

## 快速开始

```bash
git clone <本仓库> && cd xiaoai-plus
cp config.example.json config.json   # 填 base_url / api_key / 设备信息
go build ./cmd/xiaoai                 # vendor 全量在库, 无需网络模块

# 一次性自注入验收 (本地全链, 不经语音):
./xiaoai-plus -query "云音乐晴天"
./xiaoai-plus -query "AI 你好"

# 常驻:
./xiaoai-plus                          # 或 launchd / systemd 托管
open http://<本机IP>:18092/admin       # 管理台
```

配置要点见 `config.example.json` 注释；改 `config.json` 后管理台 PUT 或重启生效，**勿把 config.json 提交进任何仓库**（.gitignore 已挡）。

## 工作原理

轮询 `mina.mi.com` 对话记录 API（~1s 一拍，比时间戳），偷听新提问 → 口令/AI 触发词命中 → 掐断小爱原生回答 → 音乐搜索推流 `PlayURL`，或 LLM 生成后 TTS 播报。与 [xiaogpt](https://github.com/yihong0618/xiaogpt) 同思路，差异在一体化（单进程含管理台/播放引擎）与可运维性（自注入验收/队列快照/热配置）。

## 注意

- 非官方工具，依赖小米私有接口，风控/封号/接口变更风险自担；建议专属小账号
- `:18092` 流服务与管理台无鉴权，**只在局域网用，勿暴露公网**
- soda/汽水源因上游落地下线暂不可用，源白名单自行取舍

## 致谢

- [yihong0618/xiaogpt](https://github.com/yihong0618/xiaogpt) —— 云端轮听思路先行者
- [hanxi/xiaomusic](https://github.com/hanxi/xiaomusic) —— 小爱音箱播歌实践
- MiNA 协议逆向社区
