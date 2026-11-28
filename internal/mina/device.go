package mina

import (
	"context"
	"encoding/json"
	"fmt"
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
	MiDID    json.Number `json:"did"`
	Presence string      `json:"presence"`
}

// DeviceList: GET /admin/v2/device_list?master=0
func (c *Client) DeviceList(ctx context.Context) ([]Device, error) {
	raw, err := c.do(ctx, apiBase+"/admin/v2/device_list?master=0", nil, c.deviceID)
	if err != nil {
		return nil, err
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
		if ds[i].MiDID.String() == did {
			return &ds[i]
		}
	}
	return nil
}
