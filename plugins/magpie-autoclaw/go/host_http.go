package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type httpSender interface {
	Do(pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error)
}

type cpaSender struct{ callbackID string }

func (s cpaSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	var out pluginapi.HTTPResponse
	err := hostRPC("host.http.do", map[string]any{"host_callback_id": s.callbackID, "request": req}, &out)
	if err != nil {
		return out, errors.New("upstream transport failed")
	}
	return out, nil
}

func pluginabiError(code, message string, status int) error {
	return pluginabi.NewError(code, message, status)
}

// expiredError 表示登录本身已被上游拒绝，宿主应要求用户重新登录而不是重试刷新。
type expiredError struct{ message string }

func (e *expiredError) Error() string { return e.message }

type keptError struct {
	message string
	status  int
}

func (e *keptError) Error() string { return e.message }

func signInExpired(site string) error {
	return &expiredError{message: displayName(site) + " sign-in has expired; sign in again"}
}

// envelope 是 AutoClaw 业务接口的统一回包：{code, msg/message, data}。
type envelope struct {
	Status int
	Code   string
	Msg    string
	Data   json.RawMessage
	Banned string
	Raw    []byte
}

func (e envelope) ok() bool {
	return e.Status >= 200 && e.Status < 300 && (e.Code == "" || e.Code == "0")
}

var codePattern = regexp.MustCompile(`(?i)"code"\s*:\s*"?([0-9]+)"?`)

// saidOf 只读回包的 code 与 message/msg/error.message 字段。
func saidOf(body []byte) (code, message string) {
	var d map[string]any
	if json.Unmarshal(body, &d) != nil {
		if m := codePattern.FindSubmatch(body); len(m) == 2 {
			code = string(m[1])
		}
		return code, ""
	}
	switch v := d["code"].(type) {
	case string:
		code = v
	case float64:
		code = fmt.Sprintf("%.0f", v)
	}
	if s, ok := d["message"].(string); ok && strings.TrimSpace(s) != "" {
		message = strings.TrimSpace(s)
	} else if s, ok := d["msg"].(string); ok && strings.TrimSpace(s) != "" {
		message = strings.TrimSpace(s)
	}
	if errObj, ok := d["error"].(map[string]any); ok {
		if message == "" {
			if s, ok := errObj["message"].(string); ok {
				message = strings.TrimSpace(s)
			}
		}
		if code == "" {
			switch v := errObj["code"].(type) {
			case string:
				code = v
			case float64:
				code = fmt.Sprintf("%.0f", v)
			}
		}
	}
	return code, message
}

var (
	quotaWords  = regexp.MustCompile(`(?i)额度|余额不足|用完|用尽|quota|insufficient[_ ]?(balance|credit)|exhausted`)
	bannedWords = regexp.MustCompile(`(?i)\bbanned\b|封禁|封号|账号异常|账户异常|account (has been |is |was )?(suspended|frozen|disabled|blocked|restricted)|账[号户](已|已被|被)?(冻结|停用|禁用)`)
)

func bannedSaid(body []byte) string {
	code, msg := saidOf(body)
	if code == "410004" {
		if msg != "" {
			return msg
		}
		return "account refused (code 410004)"
	}
	if msg != "" && bannedWords.MatchString(msg) {
		return msg
	}
	return ""
}

// isQuotaRefusal 判断 403 回包是否其实是额度用尽（code 810000 或文案含额度字样）。
func isQuotaRefusal(status int, body []byte) (string, bool) {
	if status != http.StatusForbidden {
		return "", false
	}
	var d map[string]any
	if json.Unmarshal(body, &d) != nil {
		return "", false
	}
	code, msg := saidOf(body)
	if code == "810000" || (msg != "" && quotaWords.MatchString(msg)) {
		if msg == "" {
			msg = "quota exhausted"
		}
		return msg, true
	}
	return "", false
}

// callEnvelope 调用 AutoClaw 业务接口。status==401/403 时按登录失效返回错误（封禁除外，带 banned 标记）。
func callEnvelope(sender httpSender, method, target, token string, body []byte, headers http.Header) (envelope, error) {
	out := envelope{}
	if headers == nil {
		headers = bizHeaders(token)
	}
	req := pluginapi.HTTPRequest{Method: method, URL: target, Headers: headers}
	if body != nil {
		req.Body = body
	}
	resp, err := sender.Do(req)
	if err != nil {
		return out, fmt.Errorf("AutoClaw request failed: %v", err)
	}
	out.Status = resp.StatusCode
	out.Raw = resp.Body
	if banned := bannedSaid(resp.Body); banned != "" {
		out.Banned = banned
	}
	code, msg := saidOf(resp.Body)
	out.Code = code
	out.Msg = msg
	var parsed struct {
		Code json.RawMessage `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(resp.Body, &parsed) == nil {
		out.Msg = parsed.Msg
		if out.Msg == "" {
			out.Msg = msg
		}
		out.Data = parsed.Data
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if out.Banned != "" {
			return out, &keptError{message: "AutoClaw: " + out.Banned, status: http.StatusForbidden}
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return out, signInExpired(siteOverseas)
		}
	}
	return out, nil
}

// profile 是 /userapi/v1/user-profile 解析出的账号信息。
type profile struct {
	UserID string
	Name   string
	Phone  string
}

// fetchUserProfile 读取账号昵称/手机号；失败返回空（不致命）。
func fetchUserProfile(sender httpSender, access, base, deviceID, refresh string) profile {
	dev := accountDeviceID(deviceID, refresh, access)
	body, _ := json.Marshal(map[string]any{"source_id": product, "device_id": dev})
	resp, err := sender.Do(pluginapi.HTTPRequest{Method: "POST", URL: base + "/userapi/v1/user-profile", Headers: bizHeaders(access), Body: body})
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return profile{}
	}
	var env struct {
		Code json.RawMessage `json:"code"`
		Data struct {
			UserID string `json:"user_id"`
			Name   string `json:"user_name"`
			Phone  string `json:"user_phone"`
		} `json:"data"`
	}
	if json.Unmarshal(resp.Body, &env) != nil {
		return profile{}
	}
	if code, _ := saidOf(resp.Body); code != "" && code != "0" {
		return profile{}
	}
	p := profile{UserID: strings.TrimSpace(env.Data.UserID), Name: strings.TrimSpace(env.Data.Name), Phone: strings.TrimSpace(env.Data.Phone)}
	if p.UserID == "" && p.Name == "" && p.Phone == "" {
		return profile{}
	}
	return p
}

func accountDeviceID(deviceID string, tokens ...string) string {
	if d := strings.TrimSpace(deviceID); d != "" {
		return d
	}
	for _, t := range tokens {
		if c := strings.TrimSpace(jwtClaim(t, "device_id")); c != "" {
			return c
		}
	}
	return ""
}
