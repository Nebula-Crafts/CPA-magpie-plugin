package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type modelSeed struct {
	ID       string
	Name     string
	Context  int64
	Output   int64
	Reason   bool
	Images   bool
	Levels   []string
	Factor   float64
}

var overseasModels = []modelSeed{
	{ID: "zai_auto", Name: "GLM Auto (路由)", Context: 200000, Output: 32000, Reason: true},
	{ID: "zai_auto-fast", Name: "GLM Auto Fast", Context: 200000, Output: 32000, Reason: true},
	{ID: "zaicoding_glm-5.3", Name: "GLM-5.3 Coding", Context: 1000000, Output: 131072, Reason: true},
	{ID: "zai_glm-5.3-flash", Name: "GLM-5.3 Flash", Context: 1000000, Output: 32000, Reason: true},
}

var cnModels = []modelSeed{
	{ID: "zai_auto", Name: "Auto", Context: 1048576, Output: 393216, Reason: true, Images: true, Levels: []string{"low", "high", "max"}},
	{ID: "zai_auto-fast", Name: "Auto-Fast", Context: 1048576, Output: 131072, Reason: true, Images: true, Levels: []string{"low", "high", "max"}},
	{ID: "zaicoding_glm-5.3", Name: "GLM-5.3", Context: 1048576, Output: 307200, Reason: true, Levels: []string{"low", "high", "max"}},
	{ID: "zai_glm-5.3-flash", Name: "GLM-5.3-Flash", Context: 1048576, Output: 131072, Reason: true, Images: true, Levels: []string{"low", "high", "max"}},
}

func seedFor(site, id string) (modelSeed, bool) {
	list := overseasModels
	if isCN(site) {
		list = cnModels
	}
	for _, m := range list {
		if m.ID == id {
			return m, true
		}
	}
	return modelSeed{}, false
}

func seedModelInfo(s modelSeed, site string) pluginapi.ModelInfo {
	info := pluginapi.ModelInfo{
		ID:                         s.ID,
		Name:                       s.Name,
		DisplayName:                s.Name,
		Object:                     "model",
		OwnedBy:                    credentialProvider,
		Type:                       credentialProvider,
		ContextLength:              s.Context,
		InputTokenLimit:            s.Context,
		OutputTokenLimit:           s.Output,
		MaxCompletionTokens:        s.Output,
		SupportedGenerationMethods: []string{"chat.completions"},
		SupportedInputModalities:   []string{"text"},
		SupportedOutputModalities:  []string{"text"},
	}
	if s.Images {
		info.SupportedInputModalities = []string{"text", "image"}
	}
	if s.Reason {
		levels := s.Levels
		if len(levels) == 0 {
			levels = []string{"low", "high", "max"}
		}
		info.Thinking = &pluginapi.ThinkingSupport{Levels: levels}
	}
	return info
}

// modelResponseForSite 发布站点静态模型（目录读不到时的回退）。
func modelResponseForSite(site string) pluginapi.ModelResponse {
	list := overseasModels
	if isCN(site) {
		list = cnModels
	}
	out := pluginapi.ModelResponse{Provider: credentialProvider}
	for _, s := range list {
		out.Models = append(out.Models, seedModelInfo(s, site))
	}
	return out
}

func staticModels() pluginapi.ModelResponse {
	// 两个站点的模型 id 相同，合并为一份（以国内版更宽的上下文/推理档位为准）。
	out := pluginapi.ModelResponse{Provider: credentialProvider}
	seen := map[string]bool{}
	for _, s := range cnModels {
		out.Models = append(out.Models, seedModelInfo(s, siteCN))
		seen[s.ID] = true
	}
	for _, s := range overseasModels {
		if !seen[s.ID] {
			out.Models = append(out.Models, seedModelInfo(s, siteOverseas))
		}
	}
	return out
}

// ---- 官方模型目录 ----

type catalogEntry struct {
	ID           string
	Name         string
	API          string
	Bare         bool
	Reasoning    bool
	Image        bool
	Context      int64
	MaxTokens    int64
	Levels       []string
	Gates        any
	CreditFactor float64
}

func catalogEntryFrom(raw any) (catalogEntry, bool) {
	switch v := raw.(type) {
	case string:
		id := strings.TrimSpace(v)
		if id == "" || len(id) > 256 {
			return catalogEntry{}, false
		}
		return catalogEntry{ID: id, Name: id, Bare: true}, true
	case map[string]any:
		id, _ := v["id"].(string)
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 256 {
			return catalogEntry{}, false
		}
		e := catalogEntry{ID: id, Name: id}
		if api, ok := v["api"].(string); ok {
			if api != "openai-completions" && api != "anthropic-messages" {
				return catalogEntry{}, false
			}
			e.API = api
		}
		if n, ok := v["name"].(string); ok {
			if t := strings.TrimSpace(n); t != "" && len(t) <= 2048 {
				e.Name = t
			}
		}
		e.Reasoning = v["reasoning"] == true
		if input, ok := v["input"].([]any); ok {
			for _, item := range input {
				if s, ok := item.(string); ok && s == "image" {
					e.Image = true
				}
			}
		}
		if n, ok := numberAsInt(v["contextWindow"]); ok && n >= 1000 && n <= 10000000 {
			e.Context = n
		}
		if n, ok := numberAsInt(v["maxTokens"]); ok && n > 0 && n <= 1000000 {
			if e.Context == 0 || n < e.Context {
				e.MaxTokens = n
			}
		}
		levelsRaw, ok := v["reasoningLevels"]
		if !ok {
			levelsRaw = v["reasoningLevel"]
		}
		if list, ok := levelsRaw.([]any); ok {
			allowed := map[string]bool{"minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true}
			seen := map[string]bool{}
			for _, item := range list {
				if s, ok := item.(string); ok {
					s = strings.ToLower(strings.TrimSpace(s))
					if allowed[s] && !seen[s] {
						seen[s] = true
						e.Levels = append(e.Levels, s)
					}
				}
			}
		}
		if md, ok := v["metadata"].(map[string]any); ok {
			e.Gates = md["gates"]
		}
		if f, ok := v["creditCostFactor"].(float64); ok && f > 0 {
			e.CreditFactor = f
		}
		return e, true
	}
	return catalogEntry{}, false
}

func numberAsInt(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		if n != float64(int64(n)) || n <= 0 {
			return 0, false
		}
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil || i <= 0 {
			return 0, false
		}
		return i, true
	}
	return 0, false
}

func versionCmp(a, b string) int {
	partA := strings.Split(strings.Split(a, "-")[0], ".")
	partB := strings.Split(strings.Split(b, "-")[0], ".")
	n := len(partA)
	if len(partB) > n {
		n = len(partB)
	}
	for i := 0; i < n; i++ {
		va, vb := 0, 0
		if i < len(partA) {
			va, _ = strconv.Atoi(partA[i])
		}
		if i < len(partB) {
			vb, _ = strconv.Atoi(partB[i])
		}
		if va != vb {
			if va < vb {
				return -1
			}
			return 1
		}
	}
	return 0
}

type gateContext struct {
	version string
	channel string
}

func gateHolds(cond map[string]any, ctx gateContext) bool {
	if cond == nil {
		return true
	}
	dim, _ := cond["dimension"].(string)
	switch dim {
	case "clientVersion":
		gte, hasGte := cond["gte"].(string)
		lt, hasLt := cond["lt"].(string)
		if !hasGte && !hasLt {
			return true
		}
		if hasGte && versionCmp(ctx.version, gte) < 0 {
			return false
		}
		if hasLt && versionCmp(ctx.version, lt) >= 0 {
			return false
		}
		return true
	case "channel":
		if in, ok := cond["in"].([]any); ok {
			return containsString(in, ctx.channel)
		}
		if notIn, ok := cond["notIn"].([]any); ok {
			return !containsString(notIn, ctx.channel)
		}
		return true
	case "entitlement":
		return false
	case "experiment", "surface":
		if _, ok := cond["in"].([]any); ok {
			return false
		}
		if _, ok := cond["bucket"].([]any); ok {
			return false
		}
		return true
	default:
		return true
	}
}

func containsString(list []any, target string) bool {
	for _, item := range list {
		if s, ok := item.(string); ok && s == target {
			return true
		}
	}
	return false
}

func gatedOut(gates any, ctx gateContext) bool {
	list, ok := gates.([]any)
	if !ok {
		return false
	}
	for _, raw := range list {
		g, ok := raw.(map[string]any)
		if !ok {
			return false
		}
		effect, _ := g["effect"].(string)
		if effect != "hidden" && effect != "disabled" {
			return false
		}
		if when, exists := g["when"]; exists {
			if w, ok := when.(map[string]any); ok {
				if all, ok := w["all"].([]any); ok && len(all) > 0 {
					hold := true
					for _, c := range all {
						cm, ok := c.(map[string]any)
						if !ok || !gateHolds(cm, ctx) {
							hold = false
							break
						}
					}
					if hold {
						return true
					}
					continue
				}
			}
			if gateHolds(g, ctx) {
				return true
			}
			continue
		}
		if gateHolds(g, ctx) {
			return true
		}
	}
	return false
}

func catalogURL(site string) string {
	if isCN(site) {
		return managedHost + catalogPath
	}
	return globalHost + catalogPath
}

// catalogModels 读取并按官方客户端规则过滤模型目录；失败返回 nil（调用方回退静态表）。
func catalogModels(sender httpSender, site, access string) []modelSeed {
	token := bareToken(access)
	if token == "" {
		return nil
	}
	resp, err := sender.Do(pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     catalogURL(site),
		Headers: catalogHeaders(token, site),
		Body:    nil,
	})
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	if len(resp.Body) == 0 || len(resp.Body) > 512*1024 {
		return nil
	}
	var body struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(resp.Body, &body) != nil || len(body.Models) == 0 || len(body.Models) > 128 {
		return nil
	}
	ctx := gateContext{version: officialClientV, channel: "overseas"}
	if isCN(site) {
		ctx = gateContext{version: cnClientVer, channel: "domestic"}
	}
	seen := map[string]bool{}
	var out []modelSeed
	for _, raw := range body.Models {
		var anyVal any
		if json.Unmarshal(raw, &anyVal) != nil {
			return nil
		}
		entry, ok := catalogEntryFrom(anyVal)
		if !ok {
			// 官方客户端对任一畸形条目会丢弃整份目录
			return nil
		}
		if seen[entry.ID] {
			continue
		}
		if entry.API == "anthropic-messages" {
			continue
		}
		if gatedOut(entry.Gates, ctx) {
			continue
		}
		seed := modelSeed{ID: entry.ID, Name: entry.Name, Context: entry.Context, Output: entry.MaxTokens, Factor: entry.CreditFactor}
		if entry.Bare {
			if known, ok := seedFor(site, entry.ID); ok {
				seed.Name = known.Name
				seed.Reason = known.Reason
				seed.Images = known.Images
				seed.Context = known.Context
				seed.Output = known.Output
				seed.Levels = known.Levels
			}
		} else {
			seed.Reason = entry.Reasoning
			seed.Images = entry.Image
			seed.Levels = entry.Levels
			if known, ok := seedFor(site, entry.ID); ok {
				if seed.Context == 0 {
					seed.Context = known.Context
				}
				if seed.Output == 0 {
					seed.Output = known.Output
				}
				if len(seed.Levels) == 0 {
					seed.Levels = known.Levels
				}
			}
		}
		if len(seed.Levels) == 0 && seed.Reason {
			seed.Levels = []string{"low", "high", "max"}
		}
		seen[entry.ID] = true
		out = append(out, seed)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// modelsForAuth 为单个账号读实时模型目录，失败回退站点静态表；绝不因 401 判定登录失效。
func modelsForAuth(req pluginapi.AuthModelRequest, sender httpSender) (pluginapi.ModelResponse, error) {
	c, err := readCredential(req.StorageJSON)
	if err != nil {
		return pluginapi.ModelResponse{}, err
	}
	site := c.site()
	seeds := catalogModels(sender, site, c.Access)
	if seeds == nil {
		return modelResponseForSite(site), nil
	}
	out := pluginapi.ModelResponse{Provider: credentialProvider}
	for _, s := range seeds {
		out.Models = append(out.Models, seedModelInfo(s, site))
	}
	return out, nil
}
