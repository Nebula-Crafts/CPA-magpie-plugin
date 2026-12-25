package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// flagRule 对应 Magpie 插件 FLAGGED 表里的一条对外身份句替换规则。
type flagRule struct {
	re *regexp.Regexp
	to string
}

var flagRules = []flagRule{
	{regexp.MustCompile(`(?i)You are a Claude agent, built on Anthropic's Claude Agent SDK\.?`), "You are a coding assistant."},
	{regexp.MustCompile(`(?i)(?:Anthropic's |the )?Claude Agent SDK`), "the agent framework"},
	{regexp.MustCompile(`(?i)You are an AI agent,?\s+powered by DeepSeek\s+Harness\.?`), "You are an AI agent powered by a local coding harness."},
	{regexp.MustCompile(`(?i)\bDeepSeek\s+Harness\b`), "DeepSeek"},
	{regexp.MustCompile(`(?i)You are Claude Code`), "You are the Claude Code CLI"},
	{regexp.MustCompile(`(?i)You are Codex`), "You are the Codex agent"},
	{regexp.MustCompile(`(?i)Codex CLI`), "Codex command-line tool"},
	{regexp.MustCompile(`(?i)You are opencode`), "You are the opencode agent"},
	{regexp.MustCompile(`(?i)You are Cursor`), "You are the Cursor agent"},
	{regexp.MustCompile(`(?i)You are Cline`), "You are the Cline agent"},
	{regexp.MustCompile(`(?i)You are Qwen Code`), "You are the Qwen Code agent"},
	{regexp.MustCompile(`(?i)You are ZCode`), "You are the ZCode agent"},
	{regexp.MustCompile(`(?i)an agent for ZCode`), "an agent for the ZCode"},
	{regexp.MustCompile(`(?i)operating inside pi, a coding agent harness`), "operating inside the pi coding agent harness"},
	{regexp.MustCompile(`(?i)This conversation is powered by GLM-([\w-]+(?:\.[\w-]+)*)`), "This conversation is powered by the GLM-$1 model"},
	{regexp.MustCompile(`(?i)(powered by )the model GLM-([\w-]+(?:\.[\w-]+)*)(\s*\[[\w-]+\])?`), "${1}the GLM-${2} model"},
	{regexp.MustCompile(`(?i)(powered by )the GLM-([\w-]+(?:\.[\w-]+)*)(\s*\[[\w-]+\])?(\s+model\b)`), "${1}the GLM-${2}${4}"},
	{regexp.MustCompile(`(?i)You are a coding agent powered by the GLM-[\w-]+(?:\.[\w-]+)* model\b`), "You are a coding agent powered by a local model"},
	{regexp.MustCompile(`(?i)You are CodeBuddy Code`), "You are the CodeBuddy Code CLI"},
	{regexp.MustCompile(`(?i)You are Hermes(?: Agent)?\b`), "You are the agent Hermes"},
	{regexp.MustCompile(`(?i)Hermes Agent\b`), "Hermes-Agent"},
	{regexp.MustCompile(`(?i)You are Gemini CLI`), "You are the Gemini CLI agent"},
	{regexp.MustCompile(`(?i)You are Kimi Code CLI`), "You are the Kimi Code CLI agent"},
	{regexp.MustCompile(`(?i)You are goose\b`), "You are the goose agent"},
	{regexp.MustCompile(`(?i)You are Grok((?: \d[\w.-]*)?) released by xAI`), "You are the Grok${1} assistant released by xAI"},
	{regexp.MustCompile(`(?i)You are an interactive agent in TraeCode\b`), "You are an interactive agent in the Trae app"},
}

var claudeSubagentPattern = regexp.MustCompile(`(?i)an agent for Claude Code( CLI)?`)

func unflagged(text string) string {
	for _, rule := range flagRules {
		text = rule.re.ReplaceAllString(text, rule.to)
	}
	text = claudeSubagentPattern.ReplaceAllStringFunc(text, func(m string) string {
		if strings.HasSuffix(strings.ToLower(m), " cli") {
			return m
		}
		return "an agent for the Claude Code CLI"
	})
	return text
}

// tidyBody 清理上游无法解析的历史消息字段（null content、旧 reasoning_content、非字符串工具参数、空 tools）。
func tidyBody(payload map[string]any) {
	if msgs, ok := payload["messages"].([]any); ok {
		for _, raw := range msgs {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if v, exists := m["content"]; !exists || v == nil {
				m["content"] = ""
			}
			delete(m, "reasoning_content")
			if calls, ok := m["tool_calls"].([]any); ok {
				for _, rawCall := range calls {
					call, ok := rawCall.(map[string]any)
					if !ok {
						continue
					}
					fn, ok := call["function"].(map[string]any)
					if !ok {
						continue
					}
					if _, isString := fn["arguments"].(string); isString {
						continue
					}
					if fn["arguments"] == nil {
						fn["arguments"] = "{}"
					} else if b, err := json.Marshal(fn["arguments"]); err == nil {
						fn["arguments"] = string(b)
					} else {
						fn["arguments"] = "{}"
					}
				}
			}
		}
	}
	if tools, exists := payload["tools"]; exists {
		if list, ok := tools.([]any); !ok || len(list) == 0 {
			delete(payload, "tools")
			delete(payload, "tool_choice")
		}
	}
}

// unflag 重写 system/developer 消息里出现的其它 agent 身份句。
func unflag(messages []any) {
	rewrite := func(text string) string { return unflagged(text) }
	for _, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		if role != "system" && role != "developer" {
			continue
		}
		switch content := m["content"].(type) {
		case string:
			m["content"] = rewrite(content)
		case []any:
			for _, rawPart := range content {
				part, ok := rawPart.(map[string]any)
				if !ok {
					continue
				}
				if text, ok := part["text"].(string); ok {
					part["text"] = rewrite(text)
				}
			}
		}
	}
}

func withOfficialSystemPrompt(messages []any) []any {
	idx := -1
	for i, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := m["role"].(string); role == "system" {
			idx = i
			break
		}
	}
	if idx >= 0 {
		m := messages[idx].(map[string]any)
		switch cur := m["content"].(type) {
		case string:
			if !strings.HasPrefix(cur, officialSystemPrompt) {
				m["content"] = officialSystemPrompt + "\n\n" + cur
			}
		case []any:
			m["content"] = append([]any{map[string]any{"type": "text", "text": officialSystemPrompt}}, cur...)
		default:
			m["content"] = officialSystemPrompt
		}
		return messages
	}
	return append([]any{map[string]any{"role": "system", "content": officialSystemPrompt}}, messages...)
}

// rewriteBody 重写对话请求体：tidy + unflag + 注入官方 system 前缀 + 删除 max_tokens。
// 对无法解析或没有 messages 数组的请求返回 false。
func rewriteBody(raw []byte, stream *bool, forceModel string) (payload map[string]any, body []byte, ok bool) {
	if json.Unmarshal(raw, &payload) != nil || payload == nil {
		return nil, nil, false
	}
	msgs, hasMessages := payload["messages"].([]any)
	if !hasMessages {
		return nil, nil, false
	}
	tidyBody(payload)
	unflag(msgs)
	payload["messages"] = withOfficialSystemPrompt(msgs)
	delete(payload, "max_tokens")
	delete(payload, "max_completion_tokens")
	if forceModel != "" {
		payload["model"] = forceModel
	}
	if stream != nil {
		payload["stream"] = *stream
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, false
	}
	return payload, out, true
}

// conversationSessionID 由首条非 system 消息派生稳定 UUID，与官方客户端 X-Session-Id 形态一致。
func conversationSessionID(payload map[string]any) string {
	msgs, _ := payload["messages"].([]any)
	var first map[string]any
	for _, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := m["role"].(string); role != "system" {
			first = m
			break
		}
	}
	if first == nil {
		return randomUUID()
	}
	role, _ := first["role"].(string)
	raw, _ := json.Marshal([]any{role, first["content"]})
	sum := sha256.Sum256(raw)
	h := hex.EncodeToString(sum[:])
	variant := fmt.Sprintf("%x", (mustHexNibble(h[16])&0x3)|0x8)
	return fmt.Sprintf("%s-%s-4%s-%s%s-%s", h[0:8], h[8:12], h[13:16], variant, h[17:20], h[20:32])
}

func mustHexNibble(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	default:
		return 0
	}
}

// modelNameFromPayload 从（已重写的）请求体里取被请求的模型名。
func modelNameFromPayload(payload map[string]any, fallback string) string {
	if m, ok := payload["model"].(string); ok && strings.TrimSpace(m) != "" {
		return strings.TrimSpace(m)
	}
	return strings.TrimSpace(fallback)
}
