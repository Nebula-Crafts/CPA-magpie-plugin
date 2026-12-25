package main

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// refreshLead 是提前续期的余量。
const refreshLead = 10 * time.Minute

// credential 是持久化的 AutoClaw 凭据。两个站点（国际版/国内版）共用同一 provider 键
// "autoclaw"，由 oauth_provider 字段记录登录来源站点。
type credential struct {
	Type          string `json:"type,omitempty"`
	OAuthProvider string `json:"oauth_provider,omitempty"`
	Site          string `json:"site,omitempty"`
	Access        string `json:"access,omitempty"`
	Refresh       string `json:"refresh,omitempty"`
	Expires       int64  `json:"expires,omitempty"`
	DeviceID      string `json:"device_id,omitempty"`
	UID           string `json:"uid,omitempty"`
	Name          string `json:"name,omitempty"`
	Phone         string `json:"phone,omitempty"`
	Email         string `json:"email,omitempty"`
	AccountID     string `json:"account_id,omitempty"`
	Source        string `json:"source,omitempty"`
}

func (c credential) site() string {
	if strings.TrimSpace(c.OAuthProvider) != "" {
		return normSite(c.OAuthProvider)
	}
	return normSite(c.Site)
}

func readCredential(b []byte) (credential, error) {
	var c credential
	if json.Unmarshal(b, &c) != nil {
		return c, errors.New("invalid autoclaw credential")
	}
	c.OAuthProvider = c.site()
	c.Site = ""
	c.Access = bareToken(c.Access)
	c.Refresh = bareToken(c.Refresh)
	if c.Access == "" {
		return c, errors.New("invalid autoclaw credential")
	}
	if c.UID == "" {
		c.UID = firstNonEmpty(c.AccountID, c.Email, c.Name, c.Phone)
	}
	if c.UID == "" {
		c.UID = sha256Hex(c.OAuthProvider + "\x00" + c.Access)[:24]
	}
	return c, nil
}

func marshalCredential(c credential) []byte {
	c.Type = credentialProvider
	c.OAuthProvider = c.site()
	c.Site = ""
	raw, _ := json.Marshal(c)
	return raw
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// maskPhone 把手机号中间四位隐藏。
func maskPhone(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	digits := b.String()
	if strings.HasPrefix(digits, "0086") && len(digits)-4 >= 7 {
		digits = digits[4:]
	} else if strings.HasPrefix(digits, "86") && len(digits)-2 >= 7 {
		digits = digits[2:]
	}
	if len(digits) < 11 {
		return ""
	}
	return digits[:3] + "****" + digits[len(digits)-4:]
}

// label 是面板显示名：昵称 > 邮箱 > 隐藏后的手机号 > uid。
func (c credential) label() string {
	if n := strings.TrimSpace(c.Name); n != "" {
		return n
	}
	if e := strings.TrimSpace(c.Email); e != "" {
		return e
	}
	if p := maskPhone(c.Phone); p != "" {
		return p
	}
	if a := strings.TrimSpace(c.AccountID); a != "" {
		return a
	}
	if u := strings.TrimSpace(c.UID); u != "" {
		return u
	}
	return displayName(c.site())
}

func nextRefresh(c credential) time.Time {
	now := time.Now()
	if c.Expires <= 0 {
		return now.Add(refreshLead)
	}
	next := time.UnixMilli(c.Expires).Add(-refreshLead)
	if !next.After(now.Add(time.Minute)) {
		return now.Add(time.Minute)
	}
	return next
}

func authIDFor(c credential) string {
	sum := sha256Hex(c.site() + "\x00" + c.UID)
	return "autoclaw-" + sum[:12] + ".json"
}

func authFor(c credential) pluginapi.AuthData {
	raw := marshalCredential(c)
	label := c.label()
	return pluginapi.AuthData{
		Provider:         credentialProvider,
		ID:               authIDFor(c),
		FileName:         authIDFor(c),
		Label:            label,
		StorageJSON:      raw,
		Metadata:         map[string]any{"type": credentialProvider, "oauth_provider": c.site(), "email": label},
		NextRefreshAfter: nextRefresh(c),
	}
}

// credentialJSONKeys 返回凭据结构体自身的 JSON 键名，用于保留宿主管理字段。
func credentialJSONKeys() []string {
	return []string{"type", "oauth_provider", "site", "access", "refresh", "expires", "device_id", "uid", "name", "phone", "email", "account_id", "source"}
}

// persistedMetadata 提取 auth 文件里由宿主管理的字段（note、prefix、priority 等）。
func persistedMetadata(raw []byte) map[string]any {
	var metadata map[string]any
	if json.Unmarshal(raw, &metadata) != nil || metadata == nil {
		return map[string]any{}
	}
	for _, key := range credentialJSONKeys() {
		delete(metadata, key)
	}
	return metadata
}

// refreshMetadata 在刷新后保留宿主管理字段（运行时 map 优先，文件补齐）。
func refreshMetadata(req pluginapi.AuthRefreshRequest, raw []byte) map[string]any {
	metadata := make(map[string]any, len(req.Metadata))
	for k, v := range req.Metadata {
		metadata[k] = v
	}
	for k, v := range persistedMetadata(raw) {
		if _, exists := metadata[k]; !exists {
			metadata[k] = v
		}
	}
	for _, key := range credentialJSONKeys() {
		delete(metadata, key)
	}
	return metadata
}
