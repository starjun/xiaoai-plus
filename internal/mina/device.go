package mina

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
)

// Device: mina device_list 条目 (字段名按 miservice Py device2hardware 映射;
// 实测见 M1 验收日志, 未知字段原样保留供扩展)
type Device struct {
	DeviceID         string `json:"deviceID"`
	DeviceRomVersion string `json:"deviceRomVersion"`
	Hardware         string `json:"hardware"`
	Name             string `json:"name"`
	Nickname         string `json:"nickname"`
	// did: miot 数字 ID (如 config.device.did 所填值), 跨接口用
	// M10 实测 (2026-11-28 device_list raw 考据): v2 接口实际字段名是 miotDID
	// (字符串), "did" 字段恒为 0 —— M1 验收 "did 为空" 悬案在此收口。
	MiDID    json.Number `json:"did"`
	MiotDID  json.Number `json:"miotDID"`
	Presence string      `json:"presence"`
}

// DID: 归一化 did (miotDID 优先, 旧 did 字段兜底; "0"/空按无值处理)
func (d Device) DID() string {
	if s := d.MiotDID.String(); s != "" && s != "0" {
		return s
	}
	if s := d.MiDID.String(); s != "" && s != "0" {
		return s
	}
	return ""
}

// DeviceList: GET /admin/v2/device_list?master=0
// M10: raw 落日志一行 (非敏感: 仅设备字段; 用于 did 字段名考据 —— M1 验收
// 实锤响应 did 为空, 真名是 miotDID 变体, 按日志再适配)
// M10.1: raw 只在进程生命周期打第一次 (管理页 status 探活会频繁调, 刷屏禁)
var deviceRawLogged bool

func (c *Client) DeviceList(ctx context.Context) ([]Device, error) {
	raw, err := c.do(ctx, apiBase+"/admin/v2/device_list?master=0", nil, c.deviceID)
	if err != nil {
		return nil, err
	}
	if !deviceRawLogged && len(raw) > 0 {
		deviceRawLogged = true
		log.Printf("[mina] device_list raw: %s", truncate(raw, 800))
	}
	var env struct {
		Code int      `json:"code"`
		Data []Device `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("device_list decode: %w (raw=%s)", err, truncate(raw, 300))
	}
	return env.Data, nil
}

// DeviceListQuiet: 探活用 device_list (不打 raw 日志; status 探活每页刷新会调)
func (c *Client) DeviceListQuiet(ctx context.Context) ([]Device, error) {
	raw, err := c.do(ctx, apiBase+"/admin/v2/device_list?master=0", nil, c.deviceID)
	if err != nil {
		return nil, err
	}
	var env struct {
		Code int      `json:"code"`
		Data []Device `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("device_list decode: %w", err)
	}
	return env.Data, nil
}

// FindByHardware / FindByDID: 便捷选择器
func FindByHardware(ds []Device, hw string) *Device {
	for i := range ds {
		if ds[i].Hardware == hw {
			return &ds[i]
		}
	}
	return nil
}

func FindByDID(ds []Device, did string) *Device {
	for i := range ds {
		if ds[i].DID() == did {
			return &ds[i]
		}
	}
	return nil
}
