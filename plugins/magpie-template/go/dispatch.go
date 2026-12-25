package main

import (
	"encoding/json"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// pluginVersion 由构建时的 -ldflags "-X main.pluginVersion=<version>" 注入，
// 与 registry.json 的 version 保持一致。
var pluginVersion = "0.1.0"

const (
	pluginDisplayName = "Magpie 模板插件"
	pluginAuthor      = "Nebula-Crafts"
	pluginRepository  = "https://github.com/Nebula-Crafts/CPA-magpie-plugin"
)

// rpcManagement 对应 ABI 1 里 management.handle 的请求体：宿主在 ManagementRequest 上附带回调 ID。
type rpcManagement struct {
	pluginapi.ManagementRequest
	CallbackID string `json:"host_callback_id"`
}

func unmarshal(raw []byte, out any) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if json.Unmarshal(raw, out) != nil {
		return pluginabi.NewError("invalid_request", "invalid plugin request", 400)
	}
	return nil
}

// registration 是 plugin.register / plugin.reconfigure 的应答：
// metadata 决定商店与面板里的身份展示，capabilities 声明插件真正实现的能力。
// 移植 OAuth / 额度 / 执行器插件时按需追加：auth_provider、model_provider、
// executor、quota_provider 等。
func registration() any {
	return map[string]any{
		"schema_version": pluginabi.SchemaVersion,
		"metadata": pluginapi.Metadata{
			Name:             pluginDisplayName,
			Version:          pluginVersion,
			Author:           pluginAuthor,
			GitHubRepository: pluginRepository,
			// 内嵌图稿的 data URL，OMC 允许且有大小上限（512 KB），不依赖外链。
			Logo: logoDataURL(),
			ConfigFields: []pluginapi.ConfigField{
				{
					Name:        "greeting",
					Type:        pluginapi.ConfigFieldTypeString,
					Default:     defaultConfig().Greeting,
					Description: "示例配置项：页面 ping 路由会原样返回，用来确认配置已下发。",
				},
				{
					Name:        "max_concurrency",
					Type:        pluginapi.ConfigFieldTypeInteger,
					Default:     defaultConfig().MaxConcurrency,
					Description: "示例配置项：每个凭据的最大并发数（1-100）。",
				},
			},
		},
		"capabilities": map[string]any{
			"management_api": true,
		},
	}
}

func handleMethod(method string, raw []byte) (any, error) {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		var req struct {
			ConfigYAML []byte `json:"config_yaml"`
		}
		if err := unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if err := configure(req.ConfigYAML); err != nil {
			return nil, pluginabi.NewError("invalid_config", err.Error(), 400)
		}
		return registration(), nil
	case "plugin.quiesce", "plugin.shutdown":
		return map[string]any{}, nil
	case "management.register":
		return managementRegistration(), nil
	case "management.handle":
		var req rpcManagement
		if err := unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return handleResource(req.ManagementRequest)
	default:
		return nil, pluginabi.NewError("unknown_method", "unknown plugin method", http.StatusNotImplemented)
	}
}
