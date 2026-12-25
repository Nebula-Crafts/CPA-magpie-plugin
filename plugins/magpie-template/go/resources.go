package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	pluginStoreID  = "magpie-template"
	resourcePrefix = "/v0/resource/plugins/" + pluginStoreID
	managementBase = "/v0/management"
	pingRoutePath  = managementBase + "/plugins/" + pluginStoreID + "/ping"
)

// 页面与资源都内嵌进动态库：CPA 从同一个 .dll / .so / .dylib 提供资源，不依赖外部文件。
//
//go:embed assets/index.html
var indexHTML []byte

//go:embed assets/logo.svg
var logoSVG []byte

//go:embed assets/omc.json
var omcDescriptorJSON string

// logoDataURL 把内嵌图稿交给宿主展示（OMC 接受 data:image/... 内联图稿）。
func logoDataURL() string {
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(logoSVG)
}

// managementRegistration 声明插件拥有的资源与管理路由。
//   - resources 里 menu 非空的条目会被 CPA 当作插件页面（/v0/resource/plugins/<id>/...），
//     OMC 会把它们投影为插件导航页，经同源宿主 /api/v1/plugin-host/... 打开。
//   - routes 是插件自有的 management 路由，完整路径为 /v0/management/<path>；
//     OMC 会优先通过作用域路由 /v8/management/plugin-routes/<id>/<path> 调用它。
func managementRegistration() any {
	return map[string]any{
		"resources": []map[string]any{
			{"path": "/index.html", "menu": "Magpie 模板", "description": "Magpie 模板插件的管理页"},
			{"path": "/logo.svg", "menu": "", "description": "插件标识"},
			{"path": "/omc.json", "menu": "", "description": "OMC 插件声明（公开、可选）"},
		},
		"routes": []map[string]any{
			{"method": http.MethodGet, "path": "/plugins/" + pluginStoreID + "/ping", "menu": "", "description": "插件自有管理路由示例"},
		},
	}
}

// handleResource 处理宿主转发来的资源请求与插件自有管理路由请求。
// 资源请求不要求管理鉴权；管理路由请求由 CPA / OMC 先鉴权后再转发。
func handleResource(req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	path := strings.TrimSpace(req.Path)
	switch path {
	case resourcePrefix + "/index.html":
		return serveStatic(req.Method, indexHTML, "text/html; charset=utf-8", "no-cache",
			"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
	case resourcePrefix + "/logo.svg":
		return serveStatic(req.Method, logoSVG, "image/svg+xml", "public, max-age=86400",
			"default-src 'none'; style-src 'unsafe-inline'")
	case resourcePrefix + "/omc.json":
		return serveStatic(req.Method, []byte(omcDescriptorJSON), "application/json; charset=utf-8", "no-cache",
			"default-src 'none'")
	case pingRoutePath:
		return servePing(req.Method)
	default:
		return jsonResponse(http.StatusNotFound, map[string]any{"error": "not_found"}), nil
	}
}

func servePing(method string) (pluginapi.ManagementResponse, error) {
	if !strings.EqualFold(strings.TrimSpace(method), http.MethodGet) {
		headers := http.Header{"Allow": {http.MethodGet}}
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusMethodNotAllowed,
			Headers:    withJSONContentType(headers),
			Body:       []byte(`{"error":"method_not_allowed"}`),
		}, nil
	}
	body, err := json.Marshal(map[string]any{
		"ok":          true,
		"plugin_id":   pluginStoreID,
		"name":        pluginDisplayName,
		"version":     pluginVersion,
		"config":      getConfig(),
		"server_time": time.Now().Format(time.RFC3339),
	})
	if err != nil {
		return pluginapi.ManagementResponse{}, err
	}
	return jsonResponse(http.StatusOK, json.RawMessage(body)), nil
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
