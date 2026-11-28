// Package mina: MiNA (小米云小爱) SDK —— xiaoai-plus M1
// 移植自 xiaomusic-online 0.4.13 现役链路 (miservice Py 参考)。
// 规格: tests/fixtures/acceptance-m0.md §E (token 双格式/E1, token-first/E3)
package mina

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Token: MiNA 云接口凭据 (运行期内存, 绝不写日志/文件)
type Token struct {
	DeviceID     string // mina deviceID (十位大写随机)
	UserID       string
	ServiceToken string // micoapi[1]
	PassToken    string // 用于将来 401 重登 (M1 不实现登录)
	Source       string // 来源文件路径 (排障用, 无敏感值)
}

type miTokenFile struct { // ~/.mi.token (xiaogpt/micli 风格)
	DeviceID  string   `json:"deviceId"`
	UserID    any      `json:"userId"` // 注意: int 或 string
	PassToken string   `json:"passToken"`
	Micoapi   []string `json:"micoapi"` // [0]=ssecurity, [1]=serviceToken
}

type authJSONFile struct { // xiaomusic conf/auth.json 风格
	DeviceID     string `json:"deviceId"`
	UserID       any    `json:"userId"`
	PassToken    string `json:"passToken"`
	ServiceToken string `json:"serviceToken"`
}

// LoadToken 双格式兼容读 (E1): 依序尝试路径, 返回首个含 serviceToken 的结果。
// M1 不做登录流 (E2: 密码登录触发 70016, 禁止), token 失效交由上层提示扫码。
func LoadToken(paths ...string) (*Token, error) {
	for _, p := range paths {
		p = expandHome(p)
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		// 尝试 ~/.mi.token 格式
		var mt miTokenFile
		if json.Unmarshal(raw, &mt) == nil && len(mt.Micoapi) >= 2 && mt.Micoapi[1] != "" {
			return &Token{
				DeviceID:     mt.DeviceID,
				UserID:       anyToStr(mt.UserID),
				ServiceToken: mt.Micoapi[1],
				PassToken:    mt.PassToken,
				Source:       p,
			}, nil
		}
		// 尝试 conf/auth.json 格式
		var aj authJSONFile
		if json.Unmarshal(raw, &aj) == nil && aj.ServiceToken != "" {
			return &Token{
				DeviceID:     aj.DeviceID,
				UserID:       anyToStr(aj.UserID),
				ServiceToken: aj.ServiceToken,
				PassToken:    aj.PassToken,
				Source:       p,
			}, nil
		}
	}
	return nil, fmt.Errorf("no valid token in %v (need serviceToken from micoapi[1] or auth.json)", paths)
}

// TokenPaths: 登录凭据搜索路径 (M10: QR 产物位最优先, 其后兼容旧生态双位)。
// state/auth.json  = 本项目 QR 扫码绑定产物 (见 qrauth.go)
// ~/.mi.token      = xiaogpt/micli 账密产物 (micoapi[1] 为 serviceToken)
// xiaomusic conf/auth.json = hanxi 扫码生态共享位
func TokenPaths() []string {
	return []string{
		"~/xiaoai_stack/xiaoai-plus/state/auth.json",
		"~/.mi.token",
		"~/xiaoai_stack/xiaomusic/conf/auth.json",
	}
}

func expandHome(p string) string {
	if len(p) >= 2 && p[:2] == "~/" {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[2:])
	}
	return p
}

func anyToStr(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64: // json number
		return fmt.Sprintf("%.0f", t)
	case int64:
		return fmt.Sprintf("%d", t)
	default:
		return fmt.Sprint(v)
	}
}
