// config.go：home 插件配置（OCT_PLUGIN_DATA/home.json，缺失走默认值）。
//
// 凭据不在配置文件里：考勤令牌只存在于内核密钥库（§13.3），插件经
// gate.net_request 的 useSecret 由内核代签。
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	sdk "superware/sdk/go"
)

type homeConfig struct {
	Checkin struct {
		Enabled       bool   `json:"enabled"`
		Base          string `json:"base"`
		TimeoutSec    int    `json:"timeout"`
		RefreshGapSec int    `json:"refreshGap"`
	} `json:"checkin"`
	Workmode struct {
		Script string `json:"script"`
	} `json:"workmode"`
	Blackout struct {
		At     string `json:"at"`
		Script string `json:"script"`
	} `json:"blackout"`
	Net struct {
		Script   string `json:"script"`
		StaticIP string `json:"staticIp"`
	} `json:"net"`
}

func defaultConfig() *homeConfig {
	c := &homeConfig{}
	c.Checkin.Enabled = true
	c.Checkin.TimeoutSec = 4
	c.Checkin.RefreshGapSec = 65
	c.Blackout.At = "12:00"
	c.Net.StaticIP = "172.17.174.5"
	return c
}

func loadConfig(ch *sdk.Channel) *homeConfig {
	c := defaultConfig()
	b, err := os.ReadFile(filepath.Join(dataDir(ch), "home.json"))
	if err != nil {
		return c
	}
	_ = json.Unmarshal(b, c)
	if c.Checkin.TimeoutSec <= 0 {
		c.Checkin.TimeoutSec = 4
	}
	if c.Checkin.RefreshGapSec <= 0 {
		c.Checkin.RefreshGapSec = 65
	}
	if c.Blackout.At == "" {
		c.Blackout.At = "12:00"
	}
	if c.Net.StaticIP == "" {
		c.Net.StaticIP = "172.17.174.5"
	}
	return c
}

// resolveScript 把配置里的脚本路径解析为绝对路径：
// 空串返回空；相对路径相对插件目录（OCT_PLUGIN_HOME）；文件不存在返回空。
func resolveScript(ch *sdk.Channel, raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		home := ch.HomeDir()
		if home == "" || home == "." {
			home, _ = os.Getwd()
		}
		p = filepath.Join(home, p)
	}
	p = filepath.Clean(p)
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return ""
	}
	return p
}

func workmodeScript(ch *sdk.Channel) string {
	return resolveScript(ch, loadConfig(ch).Workmode.Script)
}

func blackoutScript(ch *sdk.Channel) string {
	c := loadConfig(ch)
	if s := resolveScript(ch, c.Blackout.Script); s != "" {
		return s
	}
	return resolveScript(ch, "blackout.ps1")
}

func netScript(ch *sdk.Channel) string {
	return resolveScript(ch, loadConfig(ch).Net.Script)
}

// checkinConfigured 考勤接口是否具备「可尝试调用」的配置（地址 + 启用）。
// 凭据是否就绪由内核密钥库在调用时判定（缺失回明确错误，不在此伪造）。
func checkinConfigured(ch *sdk.Channel) (string, bool) {
	c := loadConfig(ch)
	if !c.Checkin.Enabled {
		return "", false
	}
	base := strings.TrimRight(strings.TrimSpace(c.Checkin.Base), "/")
	if base == "" {
		return "", false
	}
	return base, true
}
