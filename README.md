# xiaoai-plus

**把小爱音箱变成自己的 AI 助手** —— Go 单二进制，无需刷机：小爱轮听你的语音 → 口令引擎接管 → 放歌（多源搜索）或 AI 对话（接你自己的模型），自带网页管理台。

对音箱说——

> 「**小爱同学，云音乐晴天**」 → 酷我/咪咕等跨源搜索、AI 挑最贴切的版本播放
> 「**小爱同学，云音乐粤语歌曲**」 → 20 首粤语歌整单循环
> 「**小爱同学，AI 今天几号**」 → 你自己的大模型（DeepSeek/GLM…）来答，TTS 播回音箱
> 「下一首 / 单曲循环 / 关机」 → 队列控制
> 绑定 agent 模式后还能反控家电、查日程、干私活（懂行的进阶玩法）

---

## 一 · 它是怎么工作的

```
你说话 → 小爱云端对话记录 ← 本程序每秒轮询比对时间戳（偷听新提问）
       → 命中口令/AI 触发词
       → 音乐: 多源搜索 → 清洗(去试听/翻唱) → AI 选歌或代码评分 → 推流 :18092 → 音箱拉流播
       → AI: LLM 回答 → 小爱 TTS 播报
```

全程走小米官方云端接口，音箱零改动。

## 二 · 准备清单

| 需要 | 说明 |
|---|---|
| 小爱音箱一台 | 任意型号（Soundbox S12 真机验证过），和电脑**同一 WiFi** |
| 常开电脑一台 | macOS / Linux 均可（Windows 用 WSL2）；建议树莓派/NAS/旧本 |
| Go ≥ 1.22 | [go.dev/dl](https://go.dev/dl/) 下载安装 |
| 小米账号 | 建议用**小号**（详见文末风险说明） |
| AI 的 API Key | 可选；推荐 DeepSeek/智谱 GLM，官网注册即送额度 |

## 三 · 构建项目

```bash
git clone https://github.com/starjun/xiaoai-plus.git
cd xiaoai-plus
go build ./cmd/xiaoai
```

- 依赖已在 `vendor/` 全量打包，**无需任何网络模块源**，克隆即可离线构建
- 构建产物：当前目录的 `xiaoai` 可执行文件
- 验证：`./xiaoai-plus -h` 能打印参数即成功

## 四 · 写配置文件

```bash
cp config.example.json config.json
```

用任意编辑器打开 `config.json`，逐段填写：

### 1. `ai` 段 —— AI 对话
```jsonc
"ai": {
  "api_key":  "sk-xxxx",              // 你的模型 API Key (面板里也可以后填)
  "base_url": "https://api.deepseek.com/v1",  // DeepSeek 官方；智谱填 https://open.bigmodel.cn/api/paas/v4
  "model":    "deepseek-chat",         // 模型名，进入管理台后可下拉选择
  "keyword":  ["AI"],                  // 语音触发词，说「AI …」后才由你的模型接管
  "prompt":   "你是运行在小爱音箱上的语音助手，回答简洁…"  // 模型人设
}
```
> Key 申请：DeepSeek 官网 [platform.deepseek.com](https://platform.deepseek.com)；智谱 [open.bigmodel.cn](https://open.bigmodel.cn)。都是注册即送。

### 2. `stream` 段 —— 音箱拉流地址（关键！）
```jsonc
"stream": {
  "host": "192.168.x.x",   // ← 你这台电脑的内网 IP，音箱要能访问到【必填】
  "port": 18092
}
```
内网 IP 查法：
- macOS：`ipconfig getifaddr en0`
- Linux：`hostname -I | awk '{print $1}'`

### 3. `account` 段 —— 先留空
```jsonc
"account": {
  "username": "",   // 可空。密码登录容易触发异地验证码(70016)，推荐下一步面板扫码
  "password": "",
  ...               // 钉钉/ntfy 通知先都留空
}
```

### 4. `device` 段 —— 先占位，第 5 步拿到真实值再回来填
```jsonc
"device": {
  "did":      "<第 5 步查到后填这里>",
  "hardware": "<同上>"
}
```

### 5. `music` 段 —— 默认即可
口令表（`word_dict`）已内置 24 条常用口令，想加口令以后在管理台图形化改。

## 五 · 启动并扫码绑定

```bash
./xiaoai-plus
```

首次启动 **没有小米凭据，不会崩**，会进入「待绑定」模式。这时：

1. 浏览器打开管理台：`http://<电脑IP>:18092/admin`
2. **「小米账号」卡 → 点击扫码登录** → 出二维码 → 手机**米家 App 的扫一扫**扫它
3. 扫码成功后：
   - 凭据自动落盘（`state/auth.json`），**29 天自动续期**，失效再扫
   - 管理台设备列表里能看到你的音箱——**记下 `did` 和 `hardware`（型号）两个值**
4. 把 did / hardware 填回 `config.json` 的 `device` 段 → 重启程序

重启后日志出现「找到目标设备」即绑定完成。

## 六 · 试用

```bash
# 终端自注入（不经语音，本地验证全链路）:
./xiaoai-plus -query "云音乐晴天"
./xiaoai-plus -query "AI 今天几号"
```

- 音箱放歌 = 全链路通了 🎉
- 再试语音：对音箱说「**小爱同学，云音乐晴天**」「**小爱同学，AI 你好**」
- 全部命令见管理台或下表：

| 说什么 | 效果 |
|---|---|
| 云音乐 + 歌名 | 搜歌并智能选最贴切版本播放 |
| 云音乐 + 歌手 + 歌名 | 例「云音乐陈奕迅富士山下」 |
| 云音乐 + 类目词 | 「粤语歌曲」「经典老歌」→ 20 首整单循环 |
| 下一首 / 上一首 | 队列切换 |
| 单曲循环 / 全部循环 / 随机播放 | 循环模式 |
| 关机 / 暂停 / 停止 | 停止播放 |
| AI + 任何话 | 转给你的大模型回答 |

## 七 · 设为常驻

<details>
<summary><b>macOS（launchd）</b></summary>

```bash
cat > ~/Library/LaunchAgents/com.xiaoai.plus.plist << 'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.xiaoai.plus</string>
  <key>ProgramArguments</key><array>
    <string>/Users/你的用户名/xiaoai-plus/xiaoai</string>
  </array>
  <key>WorkingDirectory</key><string>/Users/你的用户名/xiaoai-plus</string>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>/Users/你的用户名/Library/Logs/xiaoai-plus.log</string>
  <key>StandardErrorPath</key><string>/Users/你的用户名/Library/Logs/xiaoai-plus.log</string>
</dict></plist>
EOF
launchctl load ~/Library/LaunchAgents/com.xiaoai.plus.plist
```
</details>

<details>
<summary><b>Linux（systemd）</b></summary>

```bash
sudo tee /etc/systemd/system/xiaoai-plus.service << 'EOF'
[Unit]
Description=xiaoai-plus
After=network-online.target

[Service]
WorkingDirectory=/opt/xiaoai-plus
ExecStart=/opt/xiaoai-plus/xiaoai
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
sudo systemctl daemon-reload && sudo systemctl enable --now xiaoai-plus
```
</details>

## 八 · 管理台（http://电脑IP:18092/admin）

| 卡片 | 能干嘛 |
|---|---|
| 服务开关 | 音乐 / AI 总闸，改完即时生效 |
| 场景口令 | 口令表图形化增删改，多场景一键切换（不同人设不同触发词） |
| AI 配置 | base_url / 模型（**下拉拉取网关模型清单**）/ prompt 在线改；对话模式选「QwenPaw agent 回话」可转发给本机 agent |
| 对话模式状态 | 当前生效模式 + 最近一轮实际链路（agent 降级直调一眼识破） |
| AI 选歌 | 开 = 模型挑 / 关 = 代码评分器整分对比（评分表全公开透明） |
| 小米账号 | 扫码、密码兜底、token 剩余天数 |
| 通知 | ntfy / 钉钉 webhook 推送到手机 |
| 日志 | 实时 tail，谁触发了什么一目了然 |

## 九 · 常见问题

**Q1：启动报 `config.device 未配置`**
按第五步：先跑起来 → 管理台扫码 → 设备列表拿 did/hardware → 填 `config.json` → 重启。

**Q2：点了歌音箱没声音 / 日志出现 403**
`stream.host` 必须是**音箱能访问到的电脑内网 IP**（不能填 127.0.0.1！）；检查电脑防火墙放行 18092 端口。

**Q3：说「AI」没反应**
① 确认管理台「服务开关」里 AI 是开的；② `ai.keyword` 触发词里加过你实际喊的词（默认是 `AI`）；③ 小爱对话记录里有你的话（管理台日志可见捕获行）才证明轮询正常。

**Q4：扫码成功过两天又失效**
凭据 29 天自动续期，偶发风控会掉线 → 管理台「小米账号」卡再扫一次即可。**不要频繁换 IP 登录**，容易触发风控。

**Q5：密码登录报 70016**
异地登录触发验证码，换扫码方式（第五步），或用常驻机器所在网络登录。

**Q6：支持 Windows 吗？**
程序本身纯 Go 跨平台，但建议跑在 WSL2 / 家里的 Mac / Linux 服务器/NAS——它需要**7×24 开机**才有意义。

## 十 · 风险与注意事项（务必读）

1. **非小米官方工具**，走私有云端接口——有风控/封号/接口变更的可能，所以建议**注册小号**专门给它用
2. 管理台和流服务 (`:18092`) **无鉴权**，只在局域网使用，**绝对不要端口映射到公网**
3. `config.json` 内含你的 API Key 与小米凭据，`.gitignore` 已自动排除，**永远不要提交到任何仓库**
4. 频繁口令请求（每秒 1 次轮询）目前实测正常，但请知悉这是非常规用法

## 致谢

- [yihong0618/xiaogpt](https://github.com/yihong0618/xiaogpt) —— 云端轮听思路的先行者
- [hanxi/xiaomusic](https://github.com/hanxi/xiaomusic) —— 小爱音箱播歌实践参考
- MiNA 协议相关社区的逆向工作
