// config.go：proxy 插件非敏感配置（OCT_PLUGIN_DATA/proxy.json）。
//
// 凭据纪律（§13.3 / 判据 2）：源码与配置零明文——配置只存密钥库**键名**
// （controllerSecretKey / nodeSecretKey）与非敏感地址；明文只存在于内核
// 密钥库，经 gate.net_request.useSecret 由内核代签，插件进程始终接触不到。
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	sdk "superware/sdk/go"
)

const (
	defaultController = "http://127.0.0.1:9090"
	defaultPort       = 7890
	defaultSecretKey  = "CONTROLLER_SECRET"
	defaultNodeKey    = "NODE_TOKEN"
)

var secretKeyRe = regexp.MustCompile(`^[A-Z0-9_]{1,64}$`)

type proxyConfig struct {
	Controller          string `json:"controller"`
	Port                int    `json:"port"`
	SubscriptionURL     string `json:"subscriptionUrl,omitempty"`
	ControllerSecretKey string `json:"controllerSecretKey"`
	NodeSecretKey       string `json:"nodeSecretKey"`
	MihomoURL           string `json:"mihomoUrl,omitempty"`
	MihomoSha256        string `json:"mihomoSha256,omitempty"`
	// SysproxyTool 系统代理开关命令（默认 reg.exe；显式配置唯一候选，
	// 测试/受限环境可指向替身，与 seat-query 的显式工具候选同口径）。
	SysproxyTool string `json:"sysproxyTool,omitempty"`
}

func defaultConfig() *proxyConfig {
	return &proxyConfig{
		Controller:          defaultController,
		Port:                defaultPort,
		ControllerSecretKey: defaultSecretKey,
		NodeSecretKey:       defaultNodeKey,
		SysproxyTool:        "reg.exe",
	}
}

func dataDir(ch *sdk.Channel) string {
	d := ch.DataDir()
	if d == "" || d == "." {
		d = "data"
	}
	_ = os.MkdirAll(d, 0o755)
	return d
}

func configPath(ch *sdk.Channel) string { return filepath.Join(dataDir(ch), "proxy.json") }

func mihomoPath(ch *sdk.Channel) string { return filepath.Join(dataDir(ch), "mihomo.exe") }

// loadConfig 读 OCT_PLUGIN_DATA/proxy.json（缺失/非法字段回落默认值）。
func loadConfig(ch *sdk.Channel) *proxyConfig {
	c := defaultConfig()
	b, err := os.ReadFile(configPath(ch))
	if err != nil {
		return c
	}
	_ = json.Unmarshal(b, c)
	if c.Controller == "" {
		c.Controller = defaultController
	}
	if c.Port < 1 || c.Port > 65535 {
		c.Port = defaultPort
	}
	if !secretKeyRe.MatchString(c.ControllerSecretKey) {
		c.ControllerSecretKey = defaultSecretKey
	}
	if !secretKeyRe.MatchString(c.NodeSecretKey) {
		c.NodeSecretKey = defaultNodeKey
	}
	if c.SysproxyTool == "" {
		c.SysproxyTool = "reg.exe"
	}
	return c
}

func saveConfig(ch *sdk.Channel, c *proxyConfig) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	p := configPath(ch)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func configView(c *proxyConfig) map[string]any {
	return map[string]any{
		"controller":          c.Controller,
		"port":                c.Port,
		"subscriptionUrl":     c.SubscriptionURL,
		"controllerSecretKey": c.ControllerSecretKey,
		"nodeSecretKey":       c.NodeSecretKey,
		"mihomoUrl":           c.MihomoURL,
		"mihomoSha256":        c.MihomoSha256,
		"sysproxyTool":        c.SysproxyTool,
	}
}

// isHTTPURL 判 http(s) URL。
func isHTTPURL(u string) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}
