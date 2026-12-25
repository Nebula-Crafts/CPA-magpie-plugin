package main

import (
	"fmt"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// pluginConfig 对应 CPA 配置里的 plugins.configs.magpie-template。
// 字段名与 Metadata.ConfigFields 里声明的名字保持一致。
type pluginConfig struct {
	Greeting       string `yaml:"greeting" json:"greeting"`
	MaxConcurrency int    `yaml:"max_concurrency" json:"max_concurrency"`
}

var (
	configMu      sync.RWMutex
	currentConfig = defaultConfig()
)

func defaultConfig() pluginConfig {
	return pluginConfig{Greeting: "Hello from Magpie", MaxConcurrency: 3}
}

func getConfig() pluginConfig {
	configMu.RLock()
	defer configMu.RUnlock()
	return currentConfig
}

// configure 解析宿主的 config_yaml（即 plugins.configs.<id> 下的键值）。
func configure(raw []byte) error {
	c := defaultConfig()
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &c); err != nil {
			return fmt.Errorf("invalid magpie-template plugin configuration")
		}
	}
	c.Greeting = strings.TrimSpace(c.Greeting)
	if c.Greeting == "" || len(c.Greeting) > 200 {
		return fmt.Errorf("invalid magpie-template plugin configuration: greeting must be 1-200 bytes")
	}
	if c.MaxConcurrency < 1 || c.MaxConcurrency > 100 {
		return fmt.Errorf("invalid magpie-template plugin configuration: max_concurrency must be 1-100")
	}
	configMu.Lock()
	currentConfig = c
	configMu.Unlock()
	return nil
}
