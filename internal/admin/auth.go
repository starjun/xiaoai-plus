// Package admin: M10 账号绑定 + 音箱探测 (2026-11-28)
//
//	GET  /api/auth/status   绑定状态 (盘上 QR 态 × 进程内 token 态)
//	POST /api/auth/qr/start 出二维码 {login_url, qr_png(dataURL)}  (米家 App 扫)
//	GET  /api/auth/qr/wait  阻塞等扫码 (长轮询代持; 成功=token 已热换)
//	GET  /api/devices       云端小爱设备列表 (扫码后即可用)
//	POST /api/device/set    {did, hardware} 设为主设备 (改后需重启服务)
//	GET  /api/lan/scan      局域网 ping/arp/OUI 扫描 (音箱定位佐证)
//	POST /api/restart       优雅自重启 (launchd KeepAlive 秒拉起)
//
// 安全注: 管理台与 M7 同信任模型 (局域网免密, 勿暴露公网); token 键值响应里
// 永不下发, 只给状态/掩码。
package admin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/mac/xiaoai-plus/internal/config"
	"github.com/mac/xiaoai-plus/internal/mina"
)

// AuthCtx: Mount 注入 (nil 即整组端点隐藏)
type authCtx struct {
	st *State
	pp *mina.Passport
	cl *mina.Client
}

func mountAuth(mux *http.ServeMux, ax authCtx) {
	if ax.pp == nil || ax.cl == nil {
		return // 未注入 (例如未绑定分支前的极端形态) —— 不挂
	}
	mux.HandleFunc("/api/auth/status", ax.apiAuthStatus)
	mux.HandleFunc("/api/auth/qr/start", ax.apiQRStart)
	mux.HandleFunc("/api/auth/qr/wait", ax.apiQRWait)
	mux.HandleFunc("/api/devices", ax.apiDevices)
	mux.HandleFunc("/api/device/set", ax.apiDeviceSet)
	mux.HandleFunc("/api/lan/scan", ax.apiLanScan)
	mux.HandleFunc("/api/restart", apiRestart)
	// token 自动续期守护: 每 6h 看一次, expire<7天 静默刷
	go ax.autoRefreshDaemon()
	log.Printf("admin: /api/auth /api/devices /api/lan/* /api/restart 已挂载")
}

// ---- GET /api/auth/status ----
type authStatusResp struct {
	ProcessBound bool   `json:"process_bound"` // 进程持有效 token (文件层)
	Alive        *bool  `json:"alive,omitempty"` // 实探 device_list (M10.1; 401 事故后防"假绑定")
	Source       string `json:"source"`        // token 来源文件 (路径明文, 无敏感值)
	QR           mina.AuthStatus
	Device       config.Device `json:"device"` // 当前目标音箱 cfg
}

func (ax authCtx) apiAuthStatus(w http.ResponseWriter, r *http.Request) {
	resp := authStatusResp{QR: ax.pp.Status()}
	if t := ax.cl.Token(); t != nil && t.ServiceToken != "" {
		resp.ProcessBound = true
		resp.Source = t.Source
		// M10.1 探活: 一次真调 (6s 预算); 401 → alive=false ("token 已死")
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		_, err := ax.cl.DeviceListQuiet(ctx)
		alive := err == nil
		resp.Alive = &alive
		cancel()
	}
	c := ax.st.Cfg()
	resp.Device = c.Device
	writeJSON(w, resp)
}

// ---- POST /api/auth/qr/start ----
type qrStartResp struct {
	LoginURL  string `json:"login_url"`
	QRPng     string `json:"qr_png"`      // dataURL, 前端 <img> 直显
	Official  string `json:"official_qr"` // 小米官方二维码图 (加载失败备胎)
	Refreshed bool   `json:"refreshed"`   // true=passToken 还活着, 直接续期成功
}

func (ax authCtx) apiQRStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", 405)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	sess, err := ax.pp.StartQR(ctx)
	if err != nil {
		if mina.IsRefreshed(err) {
			ax.applyQRAuth() // 刷出来的新 token 落进程
			writeJSON(w, qrStartResp{Refreshed: true})
			return
		}
		http.Error(w, "start: "+err.Error(), 502)
		return
	}
	png, err := qrcode.Encode(sess.LoginURL, qrcode.Medium, 256)
	if err != nil {
		// 出码失败不算登录失败: 前端可用 official_qr 兜底
		writeJSON(w, qrStartResp{LoginURL: sess.LoginURL, Official: sess.QR})
		return
	}
	writeJSON(w, qrStartResp{
		LoginURL: sess.LoginURL,
		QRPng:    "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
		Official: sess.QR,
	})
}

// ---- GET /api/auth/qr/wait: 挂住等扫码 ----
// 浏览器 fetch 挂 ~120s (小米 lp 长轮询时限), 未扫=err 408 前端可再来一次 start。
func (ax authCtx) apiQRWait(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 125*time.Second)
	defer cancel()
	af, err := ax.pp.WaitQR(ctx)
	if err != nil {
		http.Error(w, "wait: "+err.Error(), 408)
		return
	}
	ax.applyQRAuth()
	log.Printf("admin: QR 绑定成功 (user=%s 掩码已省) — token 已热换, 该账号下音箱可即查",
		maskLen(af.UserID))
	writeJSON(w, map[string]any{"ok": true, "user_id": maskUserID(af.UserID)})
}

// applyQRAuth: auth.json 最新 → 进程热换 (client 即刻可用新凭据)
func (ax authCtx) applyQRAuth() {
	if af, err := ax.pp.LoadAuth(); err == nil && af.ServiceToken != "" {
		ax.cl.SetToken(af.ToToken())
	}
}

func maskUserID(s string) string {
	if len(s) <= 4 {
		return "****"
	}
	return s[:2] + "****" + s[len(s)-2:]
}

func maskLen(s string) string {
	return fmt.Sprintf("(%d 位)", len(s))
}

// ---- GET /api/devices: 云端设备列表 ----
type deviceItem struct {
	mina.Device
	Did     string `json:"did"` // = DID() 归一化 (嵌入 Device 的 did 字段恒 0, 由此遮蔽)
	Current bool   `json:"current"`
}

func (ax authCtx) apiDevices(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	devices, err := ax.cl.DeviceList(ctx)
	if err != nil {
		http.Error(w, "device_list: "+err.Error(), 502)
		return
	}
	cfg := ax.st.Cfg()
	out := make([]deviceItem, 0, len(devices))
	for _, d := range devices {
		did := d.DID()
		cur := d.Hardware == cfg.Device.Hardware ||
			(len(cfg.Device.Did) > 0 && did == cfg.Device.Did)
		out = append(out, deviceItem{Device: d, Did: did, Current: cur})
	}
	writeJSON(w, map[string]any{"devices": out})
}

// ---- POST /api/device/set {did, hardware} ----
// 只动 cfg.Device 两字段; 主链 (poller/player) 依旧持启动时的 dev 指针 → 提示重启生效。
func (ax authCtx) apiDeviceSet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", 405)
		return
	}
	var req struct {
		Did      string `json:"did"`
		Hardware string `json:"hardware"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", 400)
		return
	}
	req.Hardware = strings.TrimSpace(req.Hardware)
	if req.Hardware == "" && req.Did == "" {
		http.Error(w, "did 与 hardware 至少一项", 400)
		return
	}
	c := ax.st.Cfg()
	// 空串/0 = "不变更该字段" (device_list 的 did 字段曾返回 0, 防呆:
	// 前端没拿到有效 did 时不许把已配的 did 抹掉)
	if req.Did != "" && req.Did != "0" {
		c.Device.Did = req.Did
	}
	if req.Hardware != "" {
		c.Device.Hardware = req.Hardware
	}
	if err := saveAndSwap(ax.st, c); err != nil {
		http.Error(w, err.Error(), errStatus(err))
		return
	}
	log.Printf("admin: 主设备已设为 hardware=%s did=%s (重启服务后语音链生效)",
		req.Hardware, req.Did)
	writeJSON(w, map[string]any{"ok": true, "restart_required": true})
}

// ---- POST /api/restart: launchd KeepAlive 拉起模型 ----
func apiRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", 405)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "delay_ms": 800})
	log.Print("admin: 收到重启指令, 800ms 后退出 (launchd 自动拉起)")
	go func() {
		time.Sleep(800 * time.Millisecond)
		log.Print("admin: 进程退出中...")
		_ = exec.Command("/bin/kill", "-TERM", fmt.Sprint(os.Getpid())).Run()
	}()
}

// ---- GET /api/lan/scan: 局域网扫描 ----
// ping sweep /24 (并发 64) → arp 表 → OUI 标注 → 主机名反查 (仅对存活者)。
// 小爱音箱端口全关、miIO 无应答 (云端受控生态), 定位=MAC+主机名; 云端 device_list
// 才是 did/hardware 的权威源, 此端点用于"耳朵确认这是那台"。
type lanHost struct {
	IP       string `json:"ip"`
	MAC      string `json:"mac"`
	Vendor   string `json:"vendor"`    // OUI 命中 / "未知"
	Host     string `json:"host"`      // dscacheutil 反查 (可能空)
	LikelyAI bool   `json:"likely_ai"` // 疑似小爱音箱
	Alive    bool   `json:"alive"`
}

// 小米生态链 OUI 常见段 (家用普查足够; 未知不误标)
var xiaomiOUI = map[string]string{
	"3C:BD:3E": "小米", // 小爱音箱/路由 (北京小米)
	"64:09:80": "小米",
	"8C:BE:BE": "小米",
	"50:64:2B": "小米",
	"78:8B:2A": "创米/臻识", // 摄像头生态
}

func (ax authCtx) apiLanScan(w http.ResponseWriter, r *http.Request) {
	ipStr := ax.localIP()
	if strings.Contains(ipStr, ":") {
		http.Error(w, "no IPv4 LAN ip", 500)
		return
	}
	ip := net.ParseIP(ipStr).To4()
	if ip == nil {
		http.Error(w, "bad lan ip: "+ipStr, 500)
		return
	}
	base := fmt.Sprintf("%d.%d.%d", ip[0], ip[1], ip[2])
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	// 1) ping sweep (不等单结果, 只求 ARP 表填满)
	var wg sync.WaitGroup
	sem := make(chan struct{}, 48)
	for i := 1; i <= 254; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c2, c := context.WithTimeout(ctx, 2*time.Second)
			defer c()
			_ = exec.CommandContext(c2, "/sbin/ping", "-c", "1", "-t", "1", fmt.Sprintf("%s.%d", base, i)).Run()
		}(i)
	}
	wg.Wait()
	// 2) arp 表
	out, err := exec.Command("/usr/sbin/arp", "-a").CombinedOutput()
	if err != nil {
		http.Error(w, "arp: "+err.Error(), 500)
		return
	}
	re := regexp.MustCompile(`\(([\d.]+)\) at ([0-9a-fA-F:]+) on \w+`)
	type entry struct{ ip, mac string }
	var hits []entry
	for _, line := range strings.Split(string(out), "\n") {
		m := re.FindStringSubmatch(line)
		if len(m) != 3 || !strings.HasPrefix(m[1], base+".") {
			continue
		}
		if m[2] == "ff:ff:ff:ff:ff:ff" {
			continue // 广播行 (子网末位 .255) 不是设备
		}
		hits = append(hits, entry{m[1], normMAC(m[2])})
	}
	// 3) 汇总 (OUI 标注)
	hosts := make([]lanHost, 0, len(hits))
	for _, h := range hits {
		item := lanHost{IP: h.ip, MAC: h.mac, Alive: true, Vendor: "未知"}
		pref := strings.ToUpper(h.mac[:8]) // normMAC 后恒 17 字符, [:8] 必为 OUI 段
		if v, ok := xiaomiOUI[pref]; ok {
			item.Vendor = v
			if v == "小米" {
				item.LikelyAI = true // 音箱/路由生态段; 摄像头段(78:8B:2A)不标
			}
		}
		hosts = append(hosts, item)
	}
	// 4) 主机名反查: 全部在线设备 (家用十来台 ~0.5s; 名如 miaisoundbox 是认音箱强佐证)
	var wg2 sync.WaitGroup
	for i := range hosts {
		wg2.Add(1)
		go func(it *lanHost) {
			defer wg2.Done()
			o, _ := exec.Command("/usr/bin/dscacheutil", "-q", "host", "-a", "ip_address", it.IP).CombinedOutput()
			for _, line := range strings.Split(string(o), "\n") {
				if strings.HasPrefix(line, "name:") {
					it.Host = strings.TrimSpace(strings.TrimPrefix(line, "name:"))
				}
			}
		}(&hosts[i])
	}
	wg2.Wait()
	sort.Slice(hosts, func(i, j int) bool {
		if hosts[i].LikelyAI != hosts[j].LikelyAI {
			return hosts[i].LikelyAI
		}
		return hosts[i].IP < hosts[j].IP
	})
	writeJSON(w, map[string]any{"subnet": base + ".0/24", "hosts": hosts, "found": len(hosts)})
}

// normMAC: macOS arp 压缩格式 ("3c:bd:3e:63:38:2" 这类缺零形) → 17 字符标准形
func normMAC(s string) string {
	parts := strings.Split(strings.ToLower(s), ":")
	out := make([]string, len(parts))
	for i, p := range parts {
		if len(p) < 2 {
			p = "0" + p
		}
		out[i] = p
	}
	return strings.Join(out, ":")
}

// localIP: 剥 admin 依赖 main 的探测 (UDP dial 不发包, 同实现语义)
func (ax authCtx) localIP() string {
	conn, err := net.Dial("udp", "223.5.5.5:80")
	if err == nil {
		defer conn.Close()
		if v, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			return v.IP.String()
		}
	}
	return ""
}

// ---- 自动续期守护 ----
// auth.json expire<7天时 passToken 静默刷新; 成功则热换进程 token。
// 失败 (passToken 也被服务端 invalidate) 只留日志, 等下次人工扫码。
func (ax authCtx) autoRefreshDaemon() {
	tk := time.NewTicker(6 * time.Hour)
	defer tk.Stop()
	for range tk.C {
		st := ax.pp.Status()
		if !st.Bound || !st.HasPassToken {
			continue
		}
		if st.ExpireDays >= 7 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := ax.pp.Refresh(ctx)
		cancel()
		if err != nil {
			log.Printf("auth: token 剩 %.1f 天, 自动续期失败: %v", st.ExpireDays, err)
			continue
		}
		ax.applyQRAuth()
		log.Printf("auth: token 已自动续期 (+30 天) 并热换")
	}
}
