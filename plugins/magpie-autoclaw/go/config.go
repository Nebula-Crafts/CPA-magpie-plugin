package main

import (
	"fmt"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// config 对应 CPA 配置里的 plugins.configs.magpie-autoclaw。
type config struct {
	// DefaultSite 是登录入口未指明站点时的默认站点：autoclaw（国际版）或 autoclaw-cn（国内版）。
	DefaultSite string `yaml:"default_site"`
	// MaxConcurrency 限制同一凭据的并发请求数。
	MaxConcurrency int `yaml:"max_concurrency"`
}

var (
	configMu      sync.RWMutex
	currentConfig = defaultConfig()
)

func defaultConfig() config {
	return config{DefaultSite: siteOverseas, MaxConcurrency: 3}
}

func getConfig() config {
	configMu.RLock()
	defer configMu.RUnlock()
	return currentConfig
}

func configure(raw []byte) error {
	c := defaultConfig()
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &c); err != nil {
			return fmt.Errorf("invalid magpie-autoclaw plugin configuration")
		}
	}
	c.DefaultSite = strings.ToLower(strings.TrimSpace(c.DefaultSite))
	if c.DefaultSite == "" {
		c.DefaultSite = siteOverseas
	}
	if c.DefaultSite != siteOverseas && c.DefaultSite != siteCN {
		return fmt.Errorf("invalid magpie-autoclaw plugin configuration: default_site must be autoclaw or autoclaw-cn")
	}
	if c.MaxConcurrency < 1 || c.MaxConcurrency > 100 {
		return fmt.Errorf("invalid magpie-autoclaw plugin configuration: max_concurrency must be 1-100")
	}
	configMu.Lock()
	currentConfig = c
	configMu.Unlock()
	return nil
}
