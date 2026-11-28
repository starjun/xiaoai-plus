// ttsplay: 自定义音色播报 POC (2026-11-28 「用小爱播别人的声音」研究)
//
// 用法: ttsplay <mp3文件路径> [端口, 默认18093]
// 链路: 本地静态服务 mp3 → mina.PlayURL(音箱原生拉流) → S12 出声
// 量产化时: 本工具会被 admin「用云希说…」口令+edge-tts 合成管道替代。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/mac/xiaoai-plus/internal/mina"
)

func main() {
	flag.Parse()
	file := flag.Arg(0)
	if file == "" {
		log.Fatalf("用法: ttsplay <mp3路径> [端口]")
	}
	port := flag.Arg(1)
	if port == "" {
		port = "18093"
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		log.Fatal(err)
	}
	cfgB, _ := os.ReadFile(os.ExpandEnv("$HOME/xiaoai_stack/xiaoai-plus/config.json"))
	var cfg struct {
		Device struct {
			Did string `json:"did"`
		} `json:"device"`
	}
	if err := json.Unmarshal(cfgB, &cfg); err != nil || cfg.Device.Did == "" {
		log.Fatalf("config.json device.did 读取失败: %v", err)
	}

	// 1. 临时静态服务 (IPv4 显式绑定, 和产线 18092 同型)
	u := fmt.Sprintf("http://192.168.6.140:%s/v.mp3", port)
	go func() {
		m := http.NewServeMux()
		m.HandleFunc("/v.mp3", func(w http.ResponseWriter, r *http.Request) {
			log.Printf("»» PoC 的 v.mp3 被拉取: UA=%s from=%s", r.UserAgent(), r.RemoteAddr)
			http.ServeFile(w, r, abs)
		})
		srv := &http.Server{Addr: "192.168.6.140:" + port, Handler: m}
		log.Printf("静态 POC 服务: %s ← %s", u, abs)
		if err := srv.ListenAndServe(); err != nil {
			log.Printf("poc serve: %v", err)
		}
	}()

	// 2. mina client (token 走产线同源)
	tok, err := mina.LoadToken("~/.mi.token", os.Getenv("HOME")+"/xiaoai_stack/xiaomusic/conf/auth.json")
	if err != nil {
		log.Fatalf("token: %v", err)
	}
	cl := mina.NewClient(tok, "")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	devices, err := cl.DeviceList(ctx)
	if err != nil {
		log.Fatalf("device_list: %v", err)
	}
	for i := range devices {
		log.Printf("  设备[%d] did=%s hw=%s name=%s (要找 %s)", i, devices[i].MiDID.String(), devices[i].Hardware, devices[i].Name, cfg.Device.Did)
		if devices[i].MiDID.String() != cfg.Device.Did && devices[i].Hardware != "S12" {
			continue
		}
		dev := devices[i]
		// 3. 产线 playCurrent 像素级复刻: silence 和真音源连发无 sleep (D2 两段式)
		silence := "http://192.168.6.140:18092/silence.mp3"
		_ = cl.PlayURL(ctx, dev.DeviceID, silence, 2)
		if err := cl.PlayURL(ctx, dev.DeviceID, u, 2); err != nil {
			log.Fatalf("play_url: %v", err)
		}
		log.Printf("✓ 已推 %s 到音箱 (两段式), 12s 观察窗", u)
		time.Sleep(12 * time.Second)
		return
	}
	log.Fatalf("设备 %s 不在线?", cfg.Device.Did)
}
