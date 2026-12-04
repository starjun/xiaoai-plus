// Package command: 口令匹配引擎 (M3 —— 语义 1:1 移植 xiaomusic command_handler.match_cmd)
// 规格: acceptance-m0.md §A1-A9 + KEY_WORD_ARG_BEFORE_DICT + 裸词空参护栏(A5)
package command

import (
	"regexp"
	"strings"
)

// opvalue 常量 (对齐旧栈 opvalue 语义)
const (
	OpOnlinePlay = "online_play"
	OpStop       = "stop"
	OpNext       = "next"
	OpPrev       = "prev"
	OpLoopOne    = "loop_one"   // 单曲循环
	OpLoopAll    = "loop_all"   // 全部循环
	OpLoopRandom = "loop_random" // 随机播放
	OpLoopSin    = "loop_sin"   // 单曲播放(播完即停)
	OpLoopSeq    = "loop_seq"    // 顺序播放
	OpStopAfter  = "stop_after"  // N分钟后关机 (参数前置, 对标 xiaomusic)
)

// 匹配顺序 = 旧栈 setting.json key_match_order 摘录 (仅 M3a 已实现 op;
// 分钟后关机/歌单/收藏等 M3b 落地后按旧栈原位补入)。
// 关键顺序原则: 控制类在前, online 族动词条在前、裸词「云音乐/在线音乐」殿后 (A2: 防动词粘进歌名)。
// 「分钟后关机」必须排「关机」前: 「30分钟后关机」若先被「关机」模糊命中会被误判成停止 (M15)。
var defaultOrder = []string{
	"分钟后关机",
	"下一首", "上一首", "单曲循环", "全部循环", "随机播放", "单曲播放", "顺序播放",
	"关机", "暂停", "停止", "停止播放", "关闭", "退出", "关掉音乐",
	"音乐关掉", "歌关掉", "别放了", "不要放了", "不听了", "别唱了", // M16: 口语反序/央求词形
	"在线播放", "在线歌单", "搜索歌单", "搜索歌曲", "播放歌单", "播放歌手", "搜索歌手",
	"云音乐播放", "云音乐放首歌", "云音乐放", "云音乐来首", "云音乐点播",
	"在线音乐播放", "在线音乐放首歌", "在线音乐放", "在线音乐来首", "在线音乐点播",
	"云音乐", "在线音乐", // 裸词殿后 (2026-11-28 补丁)
}

var defaultDict = map[string]string{
	"下一首": OpNext, "上一首": OpPrev,
	"单曲循环": OpLoopOne, "全部循环": OpLoopAll, "随机播放": OpLoopRandom,
	"单曲播放": OpLoopSin, "顺序播放": OpLoopSeq,
	"关机": OpStop, "暂停": OpStop, "停止": OpStop, "停止播放": OpStop,
	"关闭": OpStop, "退出": OpStop, "关掉音乐": OpStop,
	"音乐关掉": OpStop, "歌关掉": OpStop, "别放了": OpStop, "不要放了": OpStop,
	"不听了": OpStop, "别唱了": OpStop, // M16: 口语反序/央求词形
	// M15: 对标 xiaomusic 默认指令 — 参数前置族与 stop 变体族
	"分钟后关机": OpStopAfter,
	"在线播放": OpOnlinePlay,
	"在线歌单": OpOnlinePlay, "搜索歌单": OpOnlinePlay, "播放歌单": OpOnlinePlay,
	"搜索歌曲": OpOnlinePlay, "播放歌手": OpOnlinePlay, "搜索歌手": OpOnlinePlay,
	"云音乐播放": OpOnlinePlay, "云音乐放首歌": OpOnlinePlay,
	"云音乐放": OpOnlinePlay, "云音乐来首": OpOnlinePlay, "云音乐点播": OpOnlinePlay,
	"在线音乐播放": OpOnlinePlay, "在线音乐放首歌": OpOnlinePlay,
	"在线音乐放": OpOnlinePlay, "在线音乐来首": OpOnlinePlay, "在线音乐点播": OpOnlinePlay,
	"云音乐": OpOnlinePlay, "在线音乐": OpOnlinePlay,
}

// 参数取前缀的 opkey (旧栈 KEY_WORD_ARG_BEFORE_DICT; M15 启用「分钟后关机」)
var argBefore = map[string]bool{
	"分钟后关机": true,
}

// stop_after 的合法参数形态: 纯数字 1~3 位 (「30分钟后关机」argBefore 取前缀=「30」; 「分钟」二字已在 opkey 内)
var stopAfterArgRe = regexp.MustCompile(`^\d{1,3}$`)

// Engine: 线程安全只读
type Engine struct {
	order []string
	dict  map[string]string
}

func NewEngine() *Engine {
	return &Engine{order: defaultOrder, dict: defaultDict}
}

// NewEngineFromConfig: config.json 口令表构建 (word_dict/match_order 可覆盖内置默认表)。
// 仅接受已知 opvalue; 未知 op 的词条跳过 (防配置笔误炸运行)。
func NewEngineFromConfig(wordDict map[string]string, matchOrder []string) *Engine {
	if len(wordDict) == 0 || len(matchOrder) == 0 {
		return NewEngine()
	}
	valid := map[string]bool{
		OpOnlinePlay: true, OpStop: true, OpNext: true, OpPrev: true,
		OpLoopOne: true, OpLoopAll: true, OpLoopRandom: true, OpLoopSin: true, OpLoopSeq: true,
		OpStopAfter: true,
	}
	dict := make(map[string]string, len(wordDict))
	var order []string
	added := map[string]bool{}
	for _, k := range matchOrder {
		op, ok := wordDict[k]
		if !ok || !valid[op] {
			continue
		}
		if !added[k] {
			order = append(order, k)
			added[k] = true
		}
		dict[k] = op
	}
	if len(order) == 0 {
		return NewEngine() // 配置全废 → 兜底
	}
	return &Engine{order: order, dict: dict}
}

// Match: 完全匹配 → 模糊匹配; 返回 (opvalue, oparg, ok)
// isPlaying 语义: 停止/暂停类在未播放时降权跳过 (对齐旧栈 active_cmd 的最小面)。
func (e *Engine) Match(query string, isPlaying bool) (string, string, bool) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", "", false
	}
	// 完全匹配
	if op, yes := e.dict[q]; yes {
		// M16: stop 族完全匹配无条件放行 —— "完全关闭"语义:
		// 喊「关机」不依赖我方播放状态 (没播时也要停: 原生电台/蓝牙/状态失同步全该死);
		// Stop 幂等, 误喊无副作用。长句误伤防护由模糊分支的 after 护栏承接。
		// A5 空参护栏同样适用于完全匹配: 「云音乐放首歌」等裸动词族
		// arg 恒空 → 若 online_play 放行会空关键词打三方搜索 (M6 切流日抓的真 bug)
		if op == OpOnlinePlay {
			return "", "", false
		}
		// M15: 「分钟后关机」裸四字无数字参数 → 不触发 (main 层 Atoi 也会拒绝, 双保险)
		if op == OpStopAfter {
			return "", "", false
		}
		return op, "", true
	}
	// 模糊匹配: 按序 (.*)(opkey)(.*)
	for _, opkey := range e.order {
		re := regexp.MustCompile(`^(.*)` + regexp.QuoteMeta(opkey) + `(.*)$`)
		m := re.FindStringSubmatch(q)
		if m == nil {
			continue
		}
		op := e.dict[opkey]
		pre, after := strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
		arg := after
		if argBefore[opkey] {
			arg = pre
		}
		// A5: 裸词空参护栏 —— online 族无歌名不得触发空搜索
		// [patch 2026-11-28 郑少秋案] "歌手的"句式剥尾"的" → "郑少秋的"→"郑少秋"。
		// 小爱 NLU 常把"播放郑少秋的歌"削成"在线音乐郑少秋的", 原样丢给搜索三源全 0 分。
		// 剥后为空(整词只有"的")同样落入空参护栏。
		if op == OpOnlinePlay {
			arg = strings.TrimSuffix(arg, "的")
			if arg == "" {
				continue
			}
		}
		if op == OpStop && !isPlaying && after != "" {
			continue // "XX停止" 在未播放时忽略
		}
		// M15: 分钟后关机 — 参数前置, arg=pre; 无数字参数时跳过
		if op == OpStopAfter {
			if arg == "" || !stopAfterArgRe.MatchString(arg) {
				continue
			}
		}
		return op, arg, true
	}
	return "", "", false
}
