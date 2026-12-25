package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestRegisterReturnsOMCStyleMetadata(t *testing.T) {
	out, err := handleMethod("plugin.register", []byte(`{"config_yaml":"Z3JlZXRpbmc6IEhpCg=="}`)) // "greeting: Hi\n"
	if err != nil {
		t.Fatalf("plugin.register: %v", err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var reg struct {
		SchemaVersion uint32 `json:"schema_version"`
		Metadata      struct {
			Name             string `json:"Name"`
			GitHubRepository string `json:"GitHubRepository"`
			Logo             string `json:"Logo"`
		} `json:"metadata"`
		Capabilities map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &reg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if reg.SchemaVersion != pluginabi.SchemaVersion {
		t.Fatalf("schema_version = %d, want %d", reg.SchemaVersion, pluginabi.SchemaVersion)
	}
	if reg.Metadata.Name == "" || reg.Metadata.GitHubRepository != pluginRepository {
		t.Fatalf("metadata = %+v", reg.Metadata)
	}
	if !strings.HasPrefix(reg.Metadata.Logo, "data:image/svg+xml;base64,") {
		t.Fatalf("logo must be an inline SVG data URL, got %q", reg.Metadata.Logo)
	}
	if reg.Capabilities["management_api"] != true {
		t.Fatalf("capabilities = %v", reg.Capabilities)
	}
	if got := getConfig().Greeting; got != "Hi" {
		t.Fatalf("greeting = %q, want Hi", got)
	}
	// 复位默认值，避免影响其它测试。
	_ = configure(nil)
}

func TestConfigureRejectsInvalidValues(t *testing.T) {
	for _, raw := range []string{
		`{"config_yaml":"bWF4X2NvbmN1cnJlbmN5OiAwCg=="}`,   // max_concurrency: 0
		`{"config_yaml":"Z3JlZXRpbmc6ICIiCg=="}`,          // greeting: ""
		`{"config_yaml":"bm90OiB2YWxpZDogWQo="}`,          // 非法 YAML
	} {
		if _, err := handleMethod("plugin.reconfigure", []byte(raw)); err == nil {
			t.Fatalf("expected error for %s", raw)
		}
	}
	_ = configure(nil)
}

func TestManagementRegistrationExposesPageAndPingRoute(t *testing.T) {
	out, err := handleMethod("management.register", nil)
	if err != nil {
		t.Fatalf("management.register: %v", err)
	}
	raw, _ := json.Marshal(out)
	var reg struct {
		Resources []struct {
			Path string `json:"path"`
			Menu string `json:"menu"`
		} `json:"resources"`
		Routes []struct {
			Method string `json:"method"`
			Path   string `json:"path"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(raw, &reg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	foundPage, foundPing := false, false
	for _, r := range reg.Resources {
		if r.Path == "/index.html" && r.Menu != "" {
			foundPage = true
		}
	}
	for _, r := range reg.Routes {
		if strings.EqualFold(r.Method, http.MethodGet) && r.Path == "/plugins/"+pluginStoreID+"/ping" {
			foundPing = true
		}
	}
	if !foundPage || !foundPing {
		t.Fatalf("management.register = %s", raw)
	}
}

func TestResourcesAndPing(t *testing.T) {
	resource := func(path, method string) pluginapi.ManagementResponse {
		resp, err := handleResource(pluginapi.ManagementRequest{Path: path, Method: method})
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp
	}

	page := resource(resourcePrefix+"/index.html", http.MethodGet)
	if page.StatusCode != http.StatusOK || !strings.Contains(string(page.Body), "Magpie") {
		t.Fatalf("index.html status=%d", page.StatusCode)
	}
	if !strings.Contains(page.Headers.Get("Content-Security-Policy"), "frame-ancestors 'self'") {
		t.Fatalf("page CSP must allow same-origin framing: %q", page.Headers.Get("Content-Security-Policy"))
	}
	if got := resource(resourcePrefix+"/index.html", http.MethodPost); got.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST index.html status=%d", got.StatusCode)
	}
	if got := resource(resourcePrefix+"/missing", http.MethodGet); got.StatusCode != http.StatusNotFound {
		t.Fatalf("missing resource status=%d", got.StatusCode)
	}

	ping := resource(pingRoutePath, http.MethodGet)
	if ping.StatusCode != http.StatusOK {
		t.Fatalf("ping status=%d body=%s", ping.StatusCode, ping.Body)
	}
	var payload struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
		Config  struct {
			Greeting string `json:"greeting"`
		} `json:"config"`
	}
	if err := json.Unmarshal(ping.Body, &payload); err != nil || !payload.OK || payload.Version == "" {
		t.Fatalf("ping body = %s err=%v", ping.Body, err)
	}
	if got := resource(pingRoutePath, http.MethodPost); got.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST ping status=%d", got.StatusCode)
	}
}

func TestUnknownMethodIsReported(t *testing.T) {
	_, err := handleMethod("does.not.exist", nil)
	if err == nil {
		t.Fatal("expected error for unknown method")
	}
	var abiErr *pluginabi.Error
	if e, ok := err.(*pluginabi.Error); ok {
		abiErr = e
	}
	if abiErr == nil || abiErr.Code != "unknown_method" {
		t.Fatalf("err = %v", err)
	}
}
