package main

import (
	"encoding/json"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// pluginVersion 由构建时 -ldflags "-X main.pluginVersion=<version>" 注入。
var pluginVersion = "0.1.0"

type rpcAuthStart struct {
	pluginapi.AuthLoginStartRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcAuthPoll struct {
	pluginapi.AuthLoginPollRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcAuthRefresh struct {
	pluginapi.AuthRefreshRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcModel struct {
	pluginapi.AuthModelRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcQuota struct {
	pluginapi.QuotaFetchRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcManagement struct {
	pluginapi.ManagementRequest
	CallbackID string `json:"host_callback_id"`
}
type rpcExecution struct {
	pluginapi.ExecutorRequest
	CallbackID string `json:"host_callback_id"`
	StreamID   string `json:"stream_id"`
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

func registration() any {
	return map[string]any{
		"schema_version": pluginabi.SchemaVersion,
		"metadata": pluginapi.Metadata{
			Name:             "Magpie AutoClaw",
			Version:          pluginVersion,
			Author:           "Nebula-Crafts",
			GitHubRepository: "https://github.com/Nebula-Crafts/CPA-magpie-plugin",
			Logo:             logoDataURL(),
			ConfigFields: []pluginapi.ConfigField{
				{Name: "default_site", Type: pluginapi.ConfigFieldTypeEnum, Default: defaultConfig().DefaultSite, EnumValues: []string{siteOverseas, siteCN}, Description: "Fallback login entry when a login request names none: autoclaw (overseas, Google/z.ai) or autoclaw-cn (domestic, SMS)."},
				{Name: "max_concurrency", Type: pluginapi.ConfigFieldTypeInteger, Default: defaultConfig().MaxConcurrency, Description: "Maximum simultaneous requests per credential (1-100, default 3)."},
			},
		},
		"capabilities": map[string]any{
			"auth_provider":           true,
			"model_provider":          true,
			"executor":                true,
			"executor_model_scope":    "oauth",
			"executor_input_formats":  []string{"openai"},
			"executor_output_formats": []string{"openai"},
			"quota_provider":          true,
			"management_api":          true,
		},
	}
}

func handleMethod(method string, raw []byte) (any, error) {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		var r struct {
			ConfigYAML []byte `json:"config_yaml"`
		}
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if err := configure(r.ConfigYAML); err != nil {
			return nil, pluginabi.NewError("invalid_config", err.Error(), 400)
		}
		return registration(), nil
	case "plugin.quiesce", "plugin.shutdown":
		return map[string]any{}, nil
	case "auth.identifier":
		return map[string]any{
			"identifier":           credentialProvider,
			"identifiers":          []string{siteOverseas, siteCN},
			"credential_providers": []string{credentialProvider},
			"entries":              authEntries(),
		}, nil
	case "executor.identifier", "quota.identifier":
		return map[string]string{"identifier": credentialProvider}, nil
	case "auth.parse":
		var r pluginapi.AuthParseRequest
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return parseAuth(r), nil
	case "auth.login.start":
		var r rpcAuthStart
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		v, err := startLogin(r.AuthLoginStartRequest, cpaSender{callbackID: r.CallbackID})
		if err != nil {
			return nil, pluginabi.NewError("auth_error", err.Error(), 400)
		}
		return v, nil
	case "auth.login.poll":
		var r rpcAuthPoll
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		v, err := pollLogin(r.AuthLoginPollRequest, cpaSender{callbackID: r.CallbackID})
		if err != nil {
			return nil, pluginabi.NewError("auth_error", err.Error(), 400)
		}
		return v, nil
	case "auth.refresh":
		var r rpcAuthRefresh
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return refreshCredential(r.AuthRefreshRequest, cpaSender{callbackID: r.CallbackID})
	case "management.register":
		return managementRegistration(), nil
	case "management.handle":
		var r rpcManagement
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return handleManagement(r.ManagementRequest, cpaSender{callbackID: r.CallbackID})
	case "model.static":
		return staticModels(), nil
	case "model.for_auth":
		var r rpcModel
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		v, err := modelsForAuth(r.AuthModelRequest, cpaSender{callbackID: r.CallbackID})
		if err != nil {
			return nil, pluginabi.NewError("model_error", err.Error(), 502)
		}
		return v, nil
	case "quota.describe":
		return quotaDescription(), nil
	case "quota.fetch":
		var r rpcQuota
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return quotaFetch(r.QuotaFetchRequest, cpaSender{callbackID: r.CallbackID})
	case "quota.reset":
		return quotaReset(), nil
	case "executor.execute":
		var r rpcExecution
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return execute(r.ExecutorRequest, cpaSender{callbackID: r.CallbackID})
	case "executor.execute_stream":
		var r rpcExecution
		if err := unmarshal(raw, &r); err != nil {
			return nil, err
		}
		return executeStream(r.ExecutorRequest, r.CallbackID, r.StreamID, cpaSender{callbackID: r.CallbackID})
	case "executor.count_tokens":
		return countTokens()
	case "executor.http_request":
		return nil, pluginabi.NewError("not_supported", "unsupported executor HTTP request", http.StatusNotImplemented)
	default:
		return nil, pluginabi.NewError("unknown_method", "unknown plugin method", http.StatusNotImplemented)
	}
}
