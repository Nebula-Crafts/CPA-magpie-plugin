package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const refusedHint = "AutoClaw refused this chat with an empty reply. One known cause is when the system prompt carries another agent's identity line (Claude Code, Claude Agent SDK, Codex, opencode, Cursor, Cline, Qwen Code, ZCode, Grok CLI, pi, DeepSeek Harness, Hermes Agent, Trae), which this plugin rewrites for the ones it knows; the gateway doesn't say whether that was the cause, so another provider in this group should take this chat"

type credentialGate struct {
	cond   *sync.Cond
	active int
}

var (
	gateMu sync.Mutex
	gates  = map[string]*credentialGate{}
)

func acquire(id string) func() {
	if id == "" {
		id = "_"
	}
	limit := getConfig().MaxConcurrency
	gateMu.Lock()
	g := gates[id]
	if g == nil {
		g = &credentialGate{cond: sync.NewCond(&gateMu)}
		gates[id] = g
	}
	for g.active >= limit {
		g.cond.Wait()
	}
	g.active++
	gateMu.Unlock()
	return func() {
		gateMu.Lock()
		g.active--
		g.cond.Broadcast()
		gateMu.Unlock()
	}
}

type requestPlan struct {
	HTTP       pluginapi.HTTPRequest
	Model      string
	Site       string
	Token      string
	SessionID  string
	Credential credential
}

// prepareRequest 把 OpenAI chat 请求重写成 AutoClaw 上游请求。
func prepareRequest(req pluginapi.ExecutorRequest, forceStream bool) (requestPlan, error) {
	var plan requestPlan
	c, err := readCredential(req.StorageJSON)
	if err != nil {
		return plan, pluginabi.NewError("invalid_auth", "invalid AutoClaw credential", http.StatusUnauthorized)
	}
	site := c.site()
	model := trimModelPrefix(strings.TrimSpace(req.Model))
	if model == "" {
		return plan, pluginabi.NewError("invalid_request", "model is required", http.StatusBadRequest)
	}
	stream := forceStream
	payload, body, ok := rewriteBody(req.Payload, &stream, model)
	if !ok {
		return plan, pluginabi.NewError("invalid_request", "invalid chat completion request", http.StatusBadRequest)
	}
	routeModel := modelNameFromPayload(payload, model)
	sessionID := conversationSessionID(payload)

	var target string
	var headers http.Header
	if isCN(site) {
		target = managedHost + cnChatPath
		headers = managedHeaders(c.Access, routeModel)
	} else {
		target = globalHost + chatPath
		headers = officialChatHeaders(c.Access, routeModel, sessionID)
	}
	headers.Set("Content-Type", "application/json")
	headers.Set("Content-Length", fmt.Sprintf("%d", len(body)))

	return requestPlan{
		HTTP:       pluginapi.HTTPRequest{Method: http.MethodPost, URL: target, Headers: headers, Body: body},
		Model:      routeModel,
		Site:       site,
		Token:      c.Access,
		SessionID:  sessionID,
		Credential: c,
	}, nil
}

var modelPrefixPattern = regexp.MustCompile(`^[a-z0-9_-]+/(.+)$`)

func trimModelPrefix(model string) string {
	if m := modelPrefixPattern.FindStringSubmatch(model); m != nil {
		return m[1]
	}
	return model
}

// fallbackPlan 返回海外站点的备用 host 请求（云主机被拒时改问国内 host，同一路径）。
func (p requestPlan) fallbackPlan() (requestPlan, bool) {
	if isCN(p.Site) {
		return requestPlan{}, false
	}
	alt := p
	req := p.HTTP
	req.URL = cnHost + chatPath
	alt.HTTP = req
	return alt, true
}

func snippet(body []byte) string {
	s := strings.TrimSpace(string(body))
	if len(s) > 400 {
		s = s[:400] + "…"
	}
	return s
}

// classifyFailure 把上游非 2xx 响应映射为带 HTTP 状态的插件错误，
// 保留登录（额度/封禁/指纹）与登录失效的语义差别。
func classifyFailure(sender httpSender, plan requestPlan, status int, body []byte) error {
	if msg, ok := isQuotaRefusal(status, body); ok {
		return pluginabi.NewError("rate_limit_error", "AutoClaw: "+msg, http.StatusTooManyRequests)
	}
	if banned := bannedSaid(body); banned != "" {
		return pluginabi.NewError("permission_error", "AutoClaw: "+banned, http.StatusForbidden)
	}
	if status == http.StatusNotAcceptable {
		_, msg := saidOf(body)
		if msg == "" {
			msg = "406 Not Acceptable"
		}
		return pluginabi.NewError("permission_error", msg+" — "+refusedHint, http.StatusNotAcceptable)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		_, words := saidOf(body)
		if words == "" {
			words = snippet(body)
		}
		holds := signInHolds(sender, plan.Token, walletRoutes(plan.Site))
		if holds != nil && *holds {
			errType := "permission_error"
			if status == http.StatusUnauthorized {
				errType = "authentication_error"
			}
			msg := fmt.Sprintf("AutoClaw: the chat gateway answered %d %q, while the credits route takes the same sign-in, so the account is not signed out.", status, words)
			return pluginabi.NewError(errType, msg, status)
		}
		if status == http.StatusForbidden && strings.Contains(strings.ToLower(words), "forbidden") {
			return pluginabi.NewError("permission_error", "AutoClaw: forbidden — 上游拒绝了当前客户端指纹，登录仍然有效", http.StatusForbidden)
		}
		return pluginabi.NewError("authentication_error", "AutoClaw 登录已失效，请重新登录（HTTP "+fmt.Sprintf("%d", status)+"）", http.StatusUnauthorized)
	}
	return pluginabi.NewError("upstream_error", fmt.Sprintf("AutoClaw 上游返回 HTTP %d: %s", status, snippet(body)), status)
}

type chatResult struct {
	Status int
	Header http.Header
	Body   []byte
}

// sendChat 发送请求；海外站点在第一个 host 401/403（且不是额度/封禁）时换备用 host 重试。
func sendChat(sender httpSender, plan requestPlan) (chatResult, error) {
	plans := []requestPlan{plan}
	if alt, ok := plan.fallbackPlan(); ok {
		plans = append(plans, alt)
	}
	var last chatResult
	for i, p := range plans {
		resp, err := sender.Do(p.HTTP)
		if err != nil {
			if i == len(plans)-1 {
				return chatResult{}, pluginabi.NewError("transport_error", "AutoClaw upstream transport failed", http.StatusServiceUnavailable)
			}
			continue
		}
		last = chatResult{Status: resp.StatusCode, Header: resp.Headers, Body: resp.Body}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return last, nil
		}
		if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
			return chatResult{}, classifyFailure(sender, p, resp.StatusCode, resp.Body)
		}
		// 额度/封禁是账号级的，换 host 也一样
		if _, quota := isQuotaRefusal(resp.StatusCode, resp.Body); quota {
			return chatResult{}, classifyFailure(sender, p, resp.StatusCode, resp.Body)
		}
		if bannedSaid(resp.Body) != "" {
			return chatResult{}, classifyFailure(sender, p, resp.StatusCode, resp.Body)
		}
		if i < len(plans)-1 {
			continue
		}
		return chatResult{}, classifyFailure(sender, p, resp.StatusCode, resp.Body)
	}
	return last, nil
}

// execute 处理非流式请求：强制 stream=false；若上游仍返回 SSE 则聚合成完整 completion。
func execute(req pluginapi.ExecutorRequest, sender httpSender) (pluginapi.ExecutorResponse, error) {
	plan, err := prepareRequest(req, false)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	release := acquire(req.AuthID)
	defer release()
	result, err := sendChat(sender, plan)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	body := result.Body
	if bytes.Contains(body, []byte("data:")) && !json.Valid(body) {
		payload, aerr := aggregateSSE(body, plan.Model)
		if aerr != nil {
			return pluginapi.ExecutorResponse{}, pluginabi.NewError("upstream_error", "AutoClaw returned an unreadable stream", http.StatusBadGateway)
		}
		body = payload
	}
	headers := http.Header{"Content-Type": {"application/json"}}
	return pluginapi.ExecutorResponse{
		Payload: body,
		Headers: headers,
		Metadata: map[string]any{
			"upstream_provider": credentialProvider,
			"upstream_site":     plan.Site,
			"upstream_model":    plan.Model,
		},
	}, nil
}

type sseToolCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

type sseDelta struct {
	Role             string        `json:"role,omitempty"`
	Content          string        `json:"content,omitempty"`
	ReasoningContent string        `json:"reasoning_content,omitempty"`
	ToolCalls        []sseToolCall `json:"tool_calls,omitempty"`
}

// aggregateSSE 把上游 OpenAI SSE 流合并成非流式 chat.completion。
func aggregateSSE(body []byte, fallbackModel string) ([]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	var (
		id, model, finish string
		created           int64
		content           strings.Builder
		reasoning         strings.Builder
		toolCalls         = map[int]*sseToolCall{}
		order             []int
		usage             json.RawMessage
		saw               bool
	)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk struct {
			ID      string `json:"id"`
			Model   string `json:"model"`
			Created int64  `json:"created"`
			Choices []struct {
				Delta        sseDelta `json:"delta"`
				FinishReason string   `json:"finish_reason"`
			} `json:"choices"`
			Usage json.RawMessage `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		saw = true
		if id == "" {
			id = chunk.ID
		}
		if model == "" {
			model = chunk.Model
		}
		if created == 0 {
			created = chunk.Created
		}
		if len(chunk.Usage) > 0 && string(chunk.Usage) != "null" {
			usage = chunk.Usage
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" {
				content.WriteString(choice.Delta.Content)
			}
			if choice.Delta.ReasoningContent != "" {
				reasoning.WriteString(choice.Delta.ReasoningContent)
			}
			for _, tc := range choice.Delta.ToolCalls {
				idx := tc.Index
				cur := toolCalls[idx]
				if cur == nil {
					cur = &sseToolCall{Index: idx, Type: "function"}
					toolCalls[idx] = cur
					order = append(order, idx)
				}
				if tc.ID != "" {
					cur.ID = tc.ID
				}
				if tc.Type != "" {
					cur.Type = tc.Type
				}
				if tc.Function.Name != "" {
					cur.Function.Name += tc.Function.Name
				}
				cur.Function.Arguments += tc.Function.Arguments
			}
			if choice.FinishReason != "" {
				finish = choice.FinishReason
			}
		}
	}
	if !saw {
		return nil, errors.New("no SSE frames")
	}
	if id == "" {
		id = "chatcmpl-" + randomHex(12)
	}
	if model == "" {
		model = fallbackModel
	}
	if created == 0 {
		created = time.Now().Unix()
	}
	if finish == "" {
		finish = "stop"
	}
	msg := map[string]any{"role": "assistant", "content": content.String()}
	if reasoning.Len() > 0 {
		msg["reasoning_content"] = reasoning.String()
	}
	if len(order) > 0 {
		calls := make([]map[string]any, 0, len(order))
		for _, idx := range order {
			tc := toolCalls[idx]
			name := tc.Function.Name
			idv := tc.ID
			// 某些网关把整段工具调用放在单一 delta 里；逐分片拼接已覆盖常见形态。
			calls = append(calls, map[string]any{
				"id":   idv,
				"type": "function",
				"function": map[string]any{
					"name":      name,
					"arguments": tc.Function.Arguments,
				},
			})
		}
		msg["tool_calls"] = calls
	}
	out := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       msg,
			"finish_reason": finish,
		}},
	}
	if len(usage) > 0 {
		out["usage"] = usage
	}
	return json.Marshal(out)
}

// ---- 流式 ----

type hostStreamResponse struct {
	StatusCode int         `json:"status_code"`
	Headers    http.Header `json:"headers"`
	StreamID   string      `json:"stream_id"`
}

type hostReadResponse struct {
	Payload []byte `json:"payload"`
	Error   string `json:"error"`
	Done    bool   `json:"done"`
}

func openUpstreamStream(callbackID string, req pluginapi.HTTPRequest) (hostStreamResponse, error) {
	var out hostStreamResponse
	err := hostRPC("host.http.do_stream", map[string]any{"host_callback_id": callbackID, "request": req}, &out)
	return out, err
}

func readHostStream(id string) (hostReadResponse, error) {
	var r hostReadResponse
	if err := hostRPC("host.http.stream_read", map[string]any{"stream_id": id}, &r); err != nil {
		return r, errors.New("upstream stream read failed")
	}
	if r.Error != "" {
		return r, errors.New("upstream stream failed")
	}
	return r, nil
}

func closeHostStream(id string) {
	_ = hostRPC("host.http.stream_close", map[string]any{"stream_id": id}, nil)
}

func emitStreamChunk(id string, payload []byte) error {
	return hostRPC("host.stream.emit", map[string]any{"stream_id": id, "payload": payload}, nil)
}

func closeStream(id, message string) {
	_ = hostRPC("host.stream.close", map[string]any{"stream_id": id, "error": message}, nil)
}

func closeStreamWithError(id, message string, err error) {
	var detail *pluginabi.Error
	_ = errors.As(err, &detail)
	if detail == nil {
		closeStream(id, message)
		return
	}
	_ = hostRPC("host.stream.close", map[string]any{"stream_id": id, "error": message, "error_detail": detail}, nil)
}

func readWholeStream(id string) ([]byte, error) {
	defer closeHostStream(id)
	var out []byte
	for {
		r, err := readHostStream(id)
		if err != nil {
			return nil, err
		}
		out = append(out, r.Payload...)
		if len(out) > 1<<20 {
			return nil, errors.New("upstream error body too large")
		}
		if r.Done {
			return out, nil
		}
	}
}

// executeStream 打开上游流：先确认状态码/内容类型（非 2xx 不向客户端发任何帧），再把原始 SSE 透传给宿主流。
func executeStream(req pluginapi.ExecutorRequest, callbackID, streamID string, sender httpSender) (map[string]any, error) {
	if streamID == "" {
		return nil, pluginabi.NewError("invalid_request", "stream ID required", http.StatusBadRequest)
	}
	plan, err := prepareRequest(req, true)
	if err != nil {
		return nil, err
	}
	release := acquire(req.AuthID)
	plans := []requestPlan{plan}
	if alt, ok := plan.fallbackPlan(); ok {
		plans = append(plans, alt)
	}
	for i, p := range plans {
		last := i == len(plans)-1
		resp, err := openUpstreamStream(callbackID, p.HTTP)
		if err != nil {
			release()
			return nil, pluginabi.NewError("transport_error", "AutoClaw upstream stream failed", http.StatusServiceUnavailable)
		}
		if resp.StreamID == "" {
			release()
			return nil, pluginabi.NewError("transport_error", "AutoClaw upstream stream unavailable", http.StatusServiceUnavailable)
		}
		contentType := strings.ToLower(resp.Headers.Get("Content-Type"))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 || strings.Contains(contentType, "application/json") {
			raw, readErr := readWholeStream(resp.StreamID)
			if readErr != nil {
				release()
				return nil, pluginabi.NewError("transport_error", "AutoClaw upstream stream failed", http.StatusServiceUnavailable)
			}
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				// 200 但回的是 JSON：原样作为错误体上报
				release()
				return nil, pluginabi.NewError("upstream_error", "AutoClaw 上游返回了非流式响应: "+snippet(raw), http.StatusBadGateway)
			}
			if !last && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
				if _, quota := isQuotaRefusal(resp.StatusCode, raw); !quota && bannedSaid(raw) == "" {
					continue
				}
			}
			release()
			return nil, classifyFailure(sender, p, resp.StatusCode, raw)
		}
		sourceID := resp.StreamID
		targetID := streamID
		go func() {
			defer release()
			defer closeHostStream(sourceID)
			for {
				r, readErr := readHostStream(sourceID)
				if readErr != nil {
					closeStream(targetID, "AutoClaw stream failed")
					return
				}
				if len(r.Payload) > 0 {
					if emitErr := emitStreamChunk(targetID, r.Payload); emitErr != nil {
						closeStream(targetID, "client stream closed")
						return
					}
				}
				if r.Done {
					closeStream(targetID, "")
					return
				}
			}
		}()
		headers := resp.Headers.Clone()
		if headers == nil {
			headers = http.Header{}
		}
		if headers.Get("Content-Type") == "" {
			headers.Set("Content-Type", "text/event-stream")
		}
		return map[string]any{"headers": headers}, nil
	}
	release()
	return nil, pluginabi.NewError("transport_error", "AutoClaw upstream stream unavailable", http.StatusServiceUnavailable)
}

func countTokens() (pluginapi.ExecutorResponse, error) {
	return pluginapi.ExecutorResponse{}, pluginabi.NewError("not_supported", "AutoClaw does not provide a verified token-count endpoint", http.StatusNotImplemented)
}
