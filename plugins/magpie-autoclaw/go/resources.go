package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	managementBase     = "/v0/management"
	managementRouteBase = managementBase + "/plugins/" + pluginStoreID
	resourcePrefix     = "/v0/resource/plugins/" + pluginStoreID
	omcResourcePath    = resourcePrefix + "/omc.json"
	logoAssetName      = "logo.svg"
)

// 页面与资源内嵌进动态库，不依赖外部文件。
//
//go:embed assets/index.html
var indexHTML []byte

//go:embed assets/logo.svg
var logoSVG []byte

//go:embed assets/omc.json
var omcDescriptorJSON string

func logoDataURL() string {
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(logoSVG)
}

// resourceAssetURL 返回内嵌资源图稿的 data URL（仅限已知资源名）。
func resourceAssetURL(name string) string {
	if name == logoAssetName {
		return logoDataURL()
	}
	return ""
}

func managementRegistration() any {
	return map[string]any{
		"resources": []map[string]any{
			{"path": "/index.html", "menu": "AutoClaw", "description": "AutoClaw 账号、积分与签到管理页（Magpie 移植）"},
			{"path": "/" + logoAssetName, "menu": "", "description": "插件标识"},
			{"path": "/omc.json", "menu": "", "description": "OMC 插件声明"},
		},
		"routes": []map[string]any{
			{"method": http.MethodGet, "path": "/plugins/" + pluginStoreID + "/overview", "menu": "", "description": "AutoClaw 账号总览"},
			{"method": http.MethodGet, "path": "/plugins/" + pluginStoreID + "/usage", "menu": "", "description": "读取账号积分与签到状态"},
			{"method": http.MethodPost, "path": "/plugins/" + pluginStoreID + "/checkin", "menu": "", "description": "领取每日签到奖励"},
			{"method": http.MethodPost, "path": "/plugins/" + pluginStoreID + "/login/token", "menu": "", "description": "粘贴 accessToken 登录"},
			{"method": http.MethodPost, "path": "/plugins/" + pluginStoreID + "/login/sms/send", "menu": "", "description": "国内手机号发送验证码"},
			{"method": http.MethodPost, "path": "/plugins/" + pluginStoreID + "/login/sms/verify", "menu": "", "description": "国内手机验证码登录"},
		},
	}
}

func handleManagement(req pluginapi.ManagementRequest, sender cpaSender) (pluginapi.ManagementResponse, error) {
	path := strings.TrimSpace(req.Path)
	switch {
	case path == resourcePrefix+"/index.html":
		return serveStatic(req.Method, indexHTML, "text/html; charset=utf-8", "no-cache",
			"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
	case path == resourcePrefix+"/"+logoAssetName:
		return serveStatic(req.Method, logoSVG, "image/svg+xml", "public, max-age=86400",
			"default-src 'none'; style-src 'unsafe-inline'")
	case path == omcResourcePath:
		return serveStatic(req.Method, []byte(omcDescriptorJSON), "application/json; charset=utf-8", "no-cache",
			"default-src 'none'")
	case strings.HasPrefix(path, managementRouteBase):
		return handlePluginAPI(req, sender)
	default:
		return jsonResponse(http.StatusNotFound, map[string]any{"error": "not_found"}), nil
	}
}

func methodNotAllowed(allowed string) pluginapi.ManagementResponse {
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusMethodNotAllowed,
		Headers:    withJSONContentType(http.Header{"Allow": {allowed}}),
		Body:       []byte(`{"error":"method_not_allowed"}`),
	}
}

func serveStatic(method string, body []byte, contentType, cacheControl, csp string) (pluginapi.ManagementResponse, error) {
	if m := strings.ToUpper(strings.TrimSpace(method)); m != http.MethodGet && m != http.MethodHead {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusMethodNotAllowed,
			Headers:    http.Header{"Allow": {http.MethodGet, http.MethodHead}},
			Body:       []byte("method not allowed"),
		}, nil
	}
	headers := http.Header{
		"Content-Type":           {contentType},
		"Cache-Control":          {cacheControl},
		"X-Content-Type-Options": {"nosniff"},
	}
	if csp != "" {
		headers.Set("Content-Security-Policy", csp)
	}
	resp := pluginapi.ManagementResponse{
		StatusCode: http.StatusOK,
		Headers:    headers,
		Body:       append([]byte(nil), body...),
	}
	if strings.EqualFold(strings.TrimSpace(method), http.MethodHead) {
		resp.Body = nil
	}
	return resp, nil
}

func jsonResponse(status int, payload any) pluginapi.ManagementResponse {
	body, err := json.Marshal(payload)
	if err != nil {
		body = []byte(`{"error":"serialization_error"}`)
		status = http.StatusInternalServerError
	}
	return pluginapi.ManagementResponse{
		StatusCode: status,
		Headers:    withJSONContentType(http.Header{"Cache-Control": {"no-store"}}),
		Body:       body,
	}
}

func withJSONContentType(headers http.Header) http.Header {
	if headers == nil {
		headers = http.Header{}
	}
	headers.Set("Content-Type", "application/json; charset=utf-8")
	return headers
}
