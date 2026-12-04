// xiaoai-plus: 小爱音箱一体化服务
// M3 全链: 轮询 → 口令引擎 → (搜索→评分→推流|控制)
// 模式:
//
//	./xiaoai-plus -query "云音乐晴天"   自注入验收(不经语音, 不与旧栈冲突)
//	./xiaoai-plus -runtime-sec 90       语音真机窗口(需临时停旧栈口令)
package main

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mac/xiaoai-plus/internal/admin"
	"github.com/mac/xiaoai-plus/internal/config"
	"github.com/mac/xiaoai-plus/internal/mina"
	"github.com/mac/xiaoai-plus/internal/music"
	"github.com/mac/xiaoai-plus/internal/player"
	"github.com/mac/xiaoai-plus/internal/provider"
	"github.com/mac/xiaoai-plus/internal/router/command"
)

func main() {
	runtimeSec := flag.Int("runtime-sec", 0, "语音窗口秒数(0=常驻/自注入模式)")
	query := flag.String("query", "", "自注入口令(如「云音乐晴天」), 走真实全链")
	shadow := flag.Bool("shadow", false, "影子模式: 轮询只记录不执行")
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Print("== xiaoai-plus M3 全链 ==")

	// 配置加载: config.json 覆盖默认 (口令表/AI/流参数/目标设备) — internal/config
	cfg, cfgErr := config.Load()
	if cfgErr != nil {
		log.Printf("config: %v", cfgErr) // 解析错已回退默认, 只警告不杀
	}
	log.Printf("config: %s (ai.key=%s model=%s keyword=%v 口令表=%s配置/默认 device=%s/%s)",
		config.Path(), keyState(cfg), cfg.AI.Model, cfg.ActiveScenario().AIKeywords,
		tableFrom(cfg), cfg.Device.Hardware, cfg.Device.Did)

	// M7: 热状态容器 —— 管理页改配置/开关即时生效, 无需重启
	state := admin.NewState(cfg)
	// M10: 扫码登录器 —— auth.json 固定住 xiaoai-plus/state/ (TokenPaths[0] 同源)
	passport := mina.NewPassport(filepath.Join(filepath.Dir(config.Path()), "state", "auth.json"))
	log.Printf("admin: 状态容器就绪 (场景数=%d active=%q music=%v ai=%v)",
		len(cfg.Scenarios), cfg.ActiveScn, cfg.Services.Music, cfg.Services.AI)

	// M10: token 软失败 —— 过期/缺失不再杀进程 (launchd 崩溃循环空窗的根因之一),
	// 转待绑定模式: 配置/管理/扫码面全活着, 轮询与播放挂起, 绑定+重启后接管。
	tok, tokErr := mina.LoadToken(mina.TokenPaths()...)
	if tokErr != nil {
		tok = &mina.Token{DeviceID: mina.RandDeviceID16()}
	}
	ctx0, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	cl := mina.NewClient(tok, "")
	if tokErr != nil {
		log.Printf("token: %v — 待绑定模式: 打开 http://<本机IP>:%d/admin 扫码绑定 (米家App)",
			tokErr, cfg.Stream.Port)
	}

	var devices []mina.Device
	var dev *mina.Device
	// authSelfHeal: 双源 passToken 静默续期 (M10.1)。
	// auth.json(扫码产物)优先, ~/.mi.token(micoapi/micli 生态共享位)兜底;
	// 任一成功即热换 client 凭据, 返回 nil。
	authSelfHeal := func(ctx context.Context) error {
		if af, err := passport.LoadAuth(); err == nil && af.PassToken != "" {
			if err := passport.Refresh(ctx); err != nil {
				log.Printf("[auth自愈] auth.json passToken 续期失败: %v", err)
			} else if af2, e2 := passport.LoadAuth(); e2 == nil {
				cl.SetToken(af2.ToToken())
				return nil
			}
		}
		if t, err := mina.RefreshMiToken(ctx, "~/.mi.token"); err == nil {
			cl.SetToken(t)
			return nil
		} else {
			log.Printf("[auth自愈] ~/.mi.token passToken 续期失败: %v", err)
		}
		return fmt.Errorf("双源续期均失败 (passToken 全失效, 需面板扫码)")
	}
	if tokErr == nil {
		list, err := cl.DeviceList(ctx0)
		if err != nil {
			// M10.1: 启动自愈 —— token 文件在而小米云拒识 (自然过期/坏值) 时,
			// 先静默续期再重试; 自愈失败才冻成待绑定模式。
			log.Printf("device_list: %v — 尝试启动自愈 (passToken 静默续期)...", err)
			if healErr := authSelfHeal(ctx0); healErr == nil {
				if l2, e2 := cl.DeviceList(ctx0); e2 == nil {
					devices = l2
					log.Print("[auth自愈] 开机续期+热换成功, 按正常链启动")
				} else {
					log.Printf("[auth自愈] 续期成功但 device_list 仍失败: %v — 转待绑定", e2)
					tokErr = e2
				}
			} else {
				log.Printf("[auth自愈] 失败: %v — 待绑定模式 (管理页扫码)", healErr)
				tokErr = err
			}
		} else {
			devices = list // M11 修复: 健康路径赋值曾被自愈改造误删 (真机 20:19 暴露)
		}
	}
	if dev == nil && devices != nil {
		// 目标设备从私有 config.json 读 (did/hardware) — 源码零个人信息
		if cfg.Device.Did == "" && cfg.Device.Hardware == "" {
			log.Fatalf("config.device 未配置: 请在 config.json 填 device.did / device.hardware (admin /api/devices 可查)")
		}
		for i := range devices {
			if (cfg.Device.Hardware != "" && devices[i].Hardware == cfg.Device.Hardware) ||
				(cfg.Device.Did != "" && devices[i].DID() == cfg.Device.Did) {
				dev = &devices[i]
			}
		}
		if dev == nil {
			log.Fatalf("未找到目标设备 (hardware=%q did=%q) — 请核对 config.device", cfg.Device.Hardware, cfg.Device.Did)
		}
		log.Printf("目标设备: %s (%s online=%s)", dev.Name, dev.Hardware, dev.Presence)
	}

	abs, _ := filepath.Abs("assets/silence.mp3")
	streamHost := cfg.Stream.Host
	if streamHost == "" { // 开箱即用: 自动探测本机局域网 IP (免手填)
		if ip := localIP(); ip != "" {
			streamHost = "http://" + ip
			log.Printf("stream: 探测本机 IP → %s", streamHost)
		} else {
			log.Fatalf("无法探测本机局域网 IP, 请在 config.json 填 stream.host")
		}
	}
	streamPort := cfg.Stream.Port
	pl := player.New(dev, cl, player.StreamConfig{Host: streamHost, Port: streamPort, Silence: abs}, state.AIClient(),
		filepath.Join(filepath.Dir(config.Path()), "state", "player.json")) // B案: 快照路径
	// M13: 搜索白名单热生效 — music.sources (含 music-api 启停 soda 联动) 即改即用, 无需重启
	pl.SourcesFn = func() []string { return state.Cfg().Music.Sources }
	// M14: AI 选歌开关热生效 — music.ai_pick=false 时点歌走代码评分器 (面板可切)
	pl.SetAIPickFn(func() bool { return state.Cfg().Music.AIPickOn() })
	go func() {
		mux := pl.Mux()
		// M7: 管理后台与流服务同进程同端口 (单入口: :18092 /admin /api/* /stream)
		logFile := filepath.Join(homeDir(), "Library/Logs/xiaoai-plus.log")
		if !fileExists(logFile) {
			logFile = "" // 尚无日志文件时 /api/logs 自报缺位
		}
		admin.Mount(mux, state, admin.Deps{
			LogFile:  logFile,
			Online:   func() bool { return dev != nil && dev.Presence == "online" }, // 启动时快照
			Passport: passport,
			MinaCl:   cl,
			Heal:     authSelfHeal,                        // M11: watchdog L1 双源续期钩子
			Now:      func() any { return pl.Snapshot() }, // M12: 播放态只读导出
			QueueAppend: func(ctx context.Context, songs []music.Song) error { // M12.2: 后台加歌
				return pl.Append(ctx, songs, "admin-add")
			},
			QueueClear: pl.Clear,   // M12.2: 后台清空播放列表 (掐播+清快照+清队列)
			QueueLoop:  pl.SetLoop, // M12.2: 循环模式热切
		})
		// M9 BrainLink Phase B: coco 回调音乐控制 (api_token 门禁, 空 token=拒服务)
		// M10: 待绑定模式不挂 v1 (dev nil 会炸播放链; 扫码+重启后自动恢复)
		if dev != nil {
			mountV1(mux, pl, state.Cfg().APIToken)
		}
		srv := &http.Server{Addr: fmt.Sprintf(":%d", streamPort), Handler: mux}
		log.Printf("stream+admin server :%d (silence=%s exists=%v) → 管理页 http://<本机IP>:%d/admin",
			streamPort, abs, fileExists(abs), streamPort)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("stream server: %v", err)
		}
	}()
	time.Sleep(300 * time.Millisecond) // 端口就绪

	// B案(2026-11-28): 队列断点恢复 — 上次进程若在播, boot 自动接着放。
	// M10: 待绑定 (dev nil) 时跳过 —— Restore 需要音箱侧交互。
	if cfg.Services.Music && dev != nil {
		time.Sleep(700 * time.Millisecond) // 给流服务/登录态稍留余量
		if err := pl.Restore(ctx0); err == nil {
			// Restore 内部静默处理"无快照" (正常冷启动), 这里只在恢复失败时补日志
		} else {
			log.Printf("B案 恢复: %v (已回落冷启动)", err)
		}
	}

	handle := func(ctx context.Context, q string) {
		// M7: 全链从热状态容器读配置 (管理页改动即时生效)
		eng := state.Engine()
		op, arg, ok := eng.Match(q, pl.IsPlaying())
		// M16.2: stop 族永不拦 — 音乐服务开关(面板误关/场景切换)不能封死「关机/停止」逃生门
		if ok && op != command.OpStop && op != command.OpStopAfter && !state.EnabledMusic() {
			state.HitReject()
			log.Printf("服务开关拦截(音乐): %q", q)
			return
		}
		if !ok {
			// M4: AI 对话位 (触发词族读激活场景, 剥前缀取问句; M7 服务开关拦截)
			kws := state.ActiveKeywords()
			if kw, rest, hit := hitAIKeyword(q, kws); hit {
				if !state.EnabledAI() {
					state.HitReject()
					log.Printf("服务开关拦截(AI): %q", q)
					return
				}
				state.HitAI()
				go aiChat(ctx, state, state.AIClient(), cl, dev, kw, rest, state.Cfg().Confirm, state.Cfg().AI)
				return
			}
			// [patch 2026-11-28 笑看风云案-三案] 裸词兜底: 小爱 NLU 有时吞掉口令词、
			// 对话记录只上报歌名("笑看风云"), 过门槛的未匹配文本视作歌名试播;
			// 搜索无结果静默放行(小爱原生兜底), 零副作用自限。
			// [patch 2026-11-28 七里香案] 动式剥头兜底: ASR 吞 "AI" 前缀后
			// "播放周杰伦的七里香" 类自然句型落到这; 剥动词把余料整串交搜索链
			// (类目词自动整单, 具体歌 top1; 管理词/空料全拒, 保护生僻口令不误伤)
			if kw := command.StripPlayVerbs(q); kw != "" {
				op, arg = command.OpOnlinePlay, kw
				log.Printf("[动式兜底] %q → op=online_play arg=%q", q, arg)
			} else if command.LooksLikeSongName(q) {
				op, arg = command.OpOnlinePlay, q
				log.Printf("[裸词兜底] %q → op=online_play arg=%q", q, arg)
			} else {
				state.HitMiss()
				log.Printf("口令未匹配: %q", q)
				return
			}
		}
		state.HitMusic()
		log.Printf("口令命中: %q → op=%s arg=%q", q, op, arg)
		// M8 earcon: 开播/切歌前置报幕 (TTS, 取代音效流 —— 播放态下不打断歌);
		// loop_*/stop 无声: 歌继续/静默即是结果
		if c := state.Cfg(); c.Confirm.Enabled && (op == command.OpOnlinePlay || op == command.OpNext || op == command.OpPrev) {
			_ = cl.TTS(ctx, dev.DeviceID, c.Confirm.Music)
			log.Printf("[earcon] 报幕: %q", c.Confirm.Music)
			time.Sleep(1200 * time.Millisecond) // 让 TTS 出声再推歌, 防报幕被歌顶掉
		}
		switch op {
		case command.OpOnlinePlay:
			appCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			if err := pl.PlayOnlineKeyword(appCtx, arg); err != nil {
				log.Printf("online_play 失败: %v", err)
			}
			cancel()
		case command.OpStopAfter: // M15: 「30分钟后关机」 argBefore → arg=分钟数 (已过 Go 正则校验)
			mins, err := strconv.Atoi(strings.TrimSuffix(arg, "分钟"))
			if err != nil || mins < 1 || mins > 16*60 {
				log.Printf("[stop_after] 拒绝非法参数 %q", arg)
				break
			}
			_ = cl.TTS(ctx, dev.DeviceID, fmt.Sprintf("好的，%d分钟后停止播放", mins))
			log.Printf("[stop_after] %d 分钟后停止 (arg=%q)", mins, arg)
			pl.StopAfter(time.Duration(mins) * time.Minute)
		case command.OpStop: // M16: "完全关闭"语义 — stop 失败必重试一次 (mina 云端抖动不让堵)
			if err := pl.Stop(ctx); err != nil {
				log.Printf("停止失败(重试前): %v", err)
				time.Sleep(1500 * time.Millisecond)
				if err2 := pl.Stop(ctx); err2 != nil {
					log.Printf("停止重试仍失败: %v (声音可能还在响!)", err2)
				} else {
					log.Print("已停止 (重试成功)")
				}
			} else {
				log.Print("已停止")
			}
		case command.OpNext:
			if err := pl.Next(ctx); err != nil {
				log.Printf("[next] %v", err) // 2026-11-28 教训: 吞错=静默死
			}
		case command.OpPrev:
			if err := pl.Prev(ctx); err != nil {
				log.Printf("[prev] %v", err)
			}
		case command.OpLoopOne, command.OpLoopAll, command.OpLoopRandom, command.OpLoopSin, command.OpLoopSeq:
			pl.SetLoop(op[len("loop_"):])
			log.Printf("循环模式: %s", op)
		}
	}

	if *query != "" {
		if dev == nil {
			log.Fatalf("待绑定模式不支持自注入: 请先管理页扫码 + 设备后重启服务")
		}
		// 多指令依序: "云音乐晴天;下一首;单曲循环" (进程内状态贯穿, 验证控制链)
		for _, q := range strings.Split(*query, ";") {
			q = strings.TrimSpace(q)
			if q == "" {
				continue
			}
			handle(ctx0, q)
			time.Sleep(2 * time.Second)
		}
		// 保活窗口: 音箱回连拉流需要 server 存活; 短命杀流会假失败 (M3 案)
		log.Print("自注入保活 10s (期间音箱持续拉流)…")
		time.Sleep(10 * time.Second)
		log.Print("自注入验收完成 (exit 0)")
		return
	}

	// 常驻模式: 无参数 = 正式执行 (launchd 切流后默认形态);
	// -runtime-sec N 限窗口调试; -shadow 只记录不执行 (迫降判据源)
	// M10: 待绑定时轮询不跑 (dev nil 防炸), admin 面板活着等扫码。
	if dev == nil {
		log.Printf("待绑定模式: 管理页 http://<本机IP>:%d/admin 完成扫码 → 设主设备 → 重启服务后语音链接管",
			cfg.Stream.Port)
		<-ctx0.Done() // 挂住等服务终止 (launchd 常驻)
		log.Print("退出")
		return
	}
	poller := mina.NewPoller(cl, dev.Hardware, dev.DeviceID)
	// M10.1: 运行期 401/连败自愈 —— 同一 authSelfHeal (poll.go 频控 10 分钟)
	poller.OnAuthError = authSelfHeal
	if *shadow {
		poller.OnQuery = func(r mina.Record) error {
			// M6 影子: 只留痕, 不执行 (新栈迫降期的判据源)
			log.Printf("[shadow] 捕获 %q @%d", r.Query, r.Time)
			return nil
		}
	} else {
		poller.OnQuery = func(r mina.Record) error {
			go handle(ctx0, r.Query) // 回调立即返回, 不饿轮询
			return nil
		}
	}
	// shadow 常驻: runtimeSec 仅作 cap; launchd 不传该参=无限畅跑
	var ctx1 context.Context
	if *runtimeSec > 0 {
		var cancel1 context.CancelFunc
		ctx1, cancel1 = context.WithTimeout(ctx0, time.Duration(*runtimeSec)*time.Second)
		defer cancel1()
	} else {
		ctx1 = ctx0
	}
	mode := "语音执行"
	if *shadow {
		mode = "shadow(只记录)"
	}
	log.Printf("轮询启动 [%s] 模式: 对音箱说话…", mode)
	if err := poller.Run(ctx1, time.Second); err != nil {
		log.Printf("窗口结束: %v", err)
	}
	log.Printf("收尾 (当前播放态=%v)", pl.IsPlaying())
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

// localIP: 探测本机局域网 IPv4 (UDP dial 技巧, 不实际发包)
func localIP() string {
	conn, err := net.Dial("udp", "223.5.5.5:80")
	if err != nil {
		return ""
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

// hitAIKeyword: 触发词族前缀匹配 (大小写不敏感), 返回 (命中的词, 剥离后问句).
// 语义对齐旧栈 xiaogpt keyword=("AI"): "AI 今天的日期" → ("AI", "今天的日期")
func hitAIKeyword(q string, keywords []string) (string, string, bool) {
	for _, kw := range keywords {
		if kw == "" {
			continue
		}
		if len(q) < len(kw) {
			continue
		}
		if strings.EqualFold(q[:len(kw)], kw) {
			rest := strings.TrimSpace(q[len(kw):])
			return kw, rest, true
		}
	}
	return "", "", false
}

// keyState: 日志脱敏——key 只报状态不报内容
func keyState(c config.Config) string {
	n := len(c.AI.APIKey)
	if n == 0 {
		return "未配置(在 config.json ai.api_key 填)"
	}
	return fmt.Sprintf("已配置(len=%d)", n)
}

// tableFrom: 口令表来源标识
func tableFrom(c config.Config) string {
	if len(c.Music.WordDict) > 0 && len(c.Music.MatchOrder) > 0 {
		return "读自"
	}
	return "引擎内置"
}

// aiChat: M4 AI 链 (M9 起 qwenpaw 模式走 BrainLink) —— 掐原生回答 → (earcon 报幕) → agent/LLM → TTS 播报
func aiChat(ctx context.Context, st *admin.State, aiCl *provider.Client, cl *mina.Client, dev *mina.Device, kw, userQ string, cf config.Confirm, ai config.AI) {
	if userQ == "" {
		return
	}
	// 掐原生回答 (play/stop now; xiaogpt mute 方案的免 mute 替代: 音乐链不受扰)
	_ = cl.Stop(ctx, dev.DeviceID)
	if cf.Enabled && cf.AI != "" { // M8: 报幕后接 GLM 网络往返, 天然错峰无需 sleep
		_ = cl.TTS(ctx, dev.DeviceID, cf.AI)
		log.Printf("[earcon] AI 报幕: %q", cf.AI)
	}
	log.Printf("[AI] 问: %q (触发词=%q mode=%s)", userQ, kw, ai.Mode)
	t0 := time.Now()
	var answer string
	var err error
	if ai.Mode == "qwenpaw" {
		// M9 BrainLink: 音箱语音进 coco speaker 会话, 带完整工具集与多轮记忆
		answer, err = askQwenpaw(ctx, ai, userQ, func(el time.Duration) {
			log.Printf("[AI] brainlink %.0fs 仍在跑, 进度播报", el.Seconds())
			_ = cl.TTS(ctx, dev.DeviceID, "AI 还在思考，再等等")
		})
		if err != nil { // 降级铁律: console 不可达/超时 → 直调 LLM 兜底, 服务永不哑
			log.Printf("[AI] brainlink 失败(%0.1fs): %v — 降级直调 LLM", time.Since(t0).Seconds(), err)
			answer, err = aiCl.Chat(ctx, userQ)
			st.SetAIRoute("direct", "降级: brainlink 失败") // M14.3 面板状态打点
		} else {
			st.SetAIRoute("qwenpaw", "")
		}
	} else {
		answer, err = aiCl.Chat(ctx, userQ)
		st.SetAIRoute("direct", "") // M14.3 面板状态打点
	}
	if err != nil {
		log.Printf("[AI] LLM 失败(%.1fs): %v", time.Since(t0).Seconds(), err)
		return
	}
	log.Printf("[AI] 答(%0.1fs): %s", time.Since(t0).Seconds(), answer)
	answer = stripMarkdown(answer) // M9: coco 回复常带 markdown, TTS 会把 ** 读出星号
	if len(answer) > 500 {         // MiNA TTS 长文护栏, 尾部截断标记
		answer = answer[:500] + "。想继续听再说一声"
	}
	if err := cl.TTS(ctx, dev.DeviceID, answer); err != nil {
		log.Printf("[AI] TTS 失败: %v", err)
		return
	}
	log.Printf("[AI] TTS 已播报 (%d 字)", len([]rune(answer)))
}
