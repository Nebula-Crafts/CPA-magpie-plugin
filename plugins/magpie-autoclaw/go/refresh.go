package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// tokenFields 把上游 token 响应解析成凭据字段：优先 JWT exp，其次 expires_in，最后 5 小时兜底，
// 统一减去 10 分钟提前量。
func tokenFields(data json.RawMessage, fallbackRefresh string) (access, refresh string, expires int64, err error) {
	var d struct {
		AccessToken  string  `json:"access_token"`
		RefreshToken string  `json:"refresh_token"`
		ExpiresIn    float64 `json:"expires_in"`
	}
	if e := json.Unmarshal(data, &d); e != nil {
		return "", "", 0, errors.New("AutoClaw token response invalid")
	}
	access = bareToken(d.AccessToken)
	if access == "" {
		return "", "", 0, errors.New("AutoClaw token response contained no access_token")
	}
	refresh = bareToken(firstNonEmpty(d.RefreshToken, fallbackRefresh))
	if refresh == "" {
		return "", "", 0, errors.New("AutoClaw token response contained no refresh_token")
	}
	if jwtExp := jwtExpiresAtMs(access); jwtExp > 0 {
		expires = jwtExp - oauthExpirySkewMs
	} else {
		secs := d.ExpiresIn
		if secs <= 0 {
			secs = fallbackExpiresS
		}
		expires = time.Now().UnixMilli() + int64(secs*1000) - oauthExpirySkewMs
	}
	return access, refresh, expires, nil
}

func dedupeHosts(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

var deadRefreshPattern = regexp.MustCompile(`(?i)invalid[_ ]?grant|revoked|expired|登录已失效|token 失效`)

// refreshTokens 用 refresh token 换新令牌；按 refresh JWT 的 source_id 决定 host 顺序。
func refreshTokens(sender httpSender, refreshToken string, preferred []string) (access, refresh string, expires int64, err error) {
	deviceID := jwtClaim(refreshToken, "device_id")
	body, _ := json.Marshal(map[string]any{"source_id": product, "device_id": deviceID, "refresh_token": refreshToken})
	isSMS := strings.HasPrefix(strings.ToLower(jwtClaim(refreshToken, "source_id")), "agent")
	var order []string
	if isSMS {
		order = append([]string{cnHost, globalHost}, preferred...)
	} else {
		order = append([]string{globalHost, cnHost}, preferred...)
	}
	order = dedupeHosts(order)

	var result envelope
	var lastErr error
	got := false
	for _, base := range order {
		env, callErr := callEnvelope(sender, http.MethodPost, base+"/userapi/v1/refresh", "", body, nil)
		if callErr != nil {
			var kept *keptError
			if errors.As(callErr, &kept) {
				return "", "", 0, kept
			}
			lastErr = callErr
			continue
		}
		if env.Code == "400002" {
			env, callErr = callEnvelope(sender, http.MethodPost, base+"/userapi/v1/agent-refresh", "", body, nil)
			if callErr != nil {
				var kept *keptError
				if errors.As(callErr, &kept) {
					return "", "", 0, kept
				}
				lastErr = callErr
				continue
			}
		}
		result = env
		got = true
		if env.Code == "400000" {
			// 该 host 暂不可用，换下一个再试
			lastErr = fmt.Errorf("AutoClaw token refresh failed (HTTP %d): %s", env.Status, firstNonEmpty(env.Msg, "code "+env.Code))
			continue
		}
		break
	}
	if !got {
		if lastErr != nil {
			return "", "", 0, lastErr
		}
		return "", "", 0, errors.New("AutoClaw refresh: no host attempted")
	}
	if result.ok() && len(result.Data) > 0 && string(result.Data) != "null" {
		return tokenFields(result.Data, refreshToken)
	}
	if result.Banned != "" {
		return "", "", 0, &keptError{message: "AutoClaw: " + result.Banned, status: http.StatusForbidden}
	}
	msg := result.Msg
	if result.Status == http.StatusUnauthorized || result.Status == http.StatusForbidden || deadRefreshPattern.MatchString(msg) {
		return "", "", 0, &expiredError{message: fmt.Sprintf("AutoClaw token refresh failed (HTTP %d): %s", result.Status, firstNonEmpty(msg, "code "+result.Code))}
	}
	return "", "", 0, fmt.Errorf("AutoClaw token refresh failed (HTTP %d): %s", result.Status, firstNonEmpty(msg, "code "+result.Code))
}

// refreshGate 单飞：同一 refresh token 的并发续期共享一次网络请求，
// 完成结果 60 秒内复用（rotate 后的旧 RT 已作废，不能再拿去打网络）。
type refreshGate struct {
	at      time.Time
	pending bool
	done    chan struct{}
	access  string
	refresh string
	expires int64
	err     error
}

const refreshShareWindow = 60 * time.Second

var (
	refreshMu     sync.Mutex
	refreshGates  = map[string]*refreshGate{}
	rotatedMemo   = map[string]rotatedToken{}
	rotatedMax    = 50
)

type rotatedToken struct {
	access  string
	refresh string
	expires int64
}

func rememberRotated(spent string, t rotatedToken) {
	delete(rotatedMemo, spent)
	rotatedMemo[spent] = t
	for len(rotatedMemo) > rotatedMax {
		for k := range rotatedMemo {
			delete(rotatedMemo, k)
			break
		}
	}
}

// refreshShared 返回共享/缓存的续期结果。
func refreshShared(sender httpSender, refreshToken string, preferred []string) (string, string, int64, error) {
	if strings.TrimSpace(refreshToken) == "" {
		return "", "", 0, &expiredError{message: "AutoClaw: no refresh token to renew"}
	}
	refreshMu.Lock()
	if memo, ok := rotatedMemo[refreshToken]; ok {
		if memo.expires > time.Now().UnixMilli() {
			refreshMu.Unlock()
			return memo.access, memo.refresh, memo.expires, nil
		}
		delete(rotatedMemo, refreshToken)
		refreshMu.Unlock()
		return refreshShared(sender, memo.refresh, preferred)
	}
	if g, ok := refreshGates[refreshToken]; ok {
		if g.pending || time.Since(g.at) < refreshShareWindow {
			refreshMu.Unlock()
			<-g.done
			return g.access, g.refresh, g.expires, g.err
		}
		delete(refreshGates, refreshToken)
	}
	for k, g := range refreshGates {
		if !g.pending && time.Since(g.at) >= refreshShareWindow {
			delete(refreshGates, k)
		}
	}
	g := &refreshGate{at: time.Now(), pending: true, done: make(chan struct{})}
	refreshGates[refreshToken] = g
	refreshMu.Unlock()

	access, refresh, expires, err := refreshTokens(sender, refreshToken, preferred)

	refreshMu.Lock()
	g.access, g.refresh, g.expires, g.err = access, refresh, expires, err
	g.pending = false
	g.at = time.Now()
	if err != nil {
		if cur, ok := refreshGates[refreshToken]; ok && cur == g {
			delete(refreshGates, refreshToken)
		}
	} else {
		rememberRotated(refreshToken, rotatedToken{access: access, refresh: refresh, expires: expires})
	}
	refreshMu.Unlock()
	close(g.done)
	return access, refresh, expires, err
}

// refreshCredential 处理 auth.refresh：保留宿主管理字段，更新令牌与刷新时间。
func refreshCredential(req pluginapi.AuthRefreshRequest, sender httpSender) (pluginapi.AuthRefreshResponse, error) {
	var out pluginapi.AuthRefreshResponse
	c, err := readCredential(req.StorageJSON)
	if err != nil {
		return out, pluginabiError("invalid_auth", "invalid AutoClaw credential", http.StatusUnauthorized)
	}
	if strings.TrimSpace(c.Refresh) == "" {
		return out, pluginabiError("reauth_required", "AutoClaw: this sign-in carries no refresh token; sign in again", http.StatusUnauthorized)
	}
	preferred := []string{cnHost, globalHost}
	if !isCN(c.site()) {
		preferred = []string{globalHost, cnHost}
	}
	access, refresh, expires, err := refreshShared(sender, c.Refresh, preferred)
	if err != nil {
		var expired *expiredError
		if errors.As(err, &expired) {
			return out, pluginabiError("reauth_required", err.Error(), http.StatusUnauthorized)
		}
		var kept *keptError
		if errors.As(err, &kept) {
			return out, pluginabiError("permission_error", kept.message, http.StatusForbidden)
		}
		return out, pluginabiError("refresh_error", err.Error(), http.StatusServiceUnavailable)
	}
	c.Access = access
	c.Refresh = refresh
	c.Expires = expires
	if c.DeviceID == "" {
		c.DeviceID = jwtClaim(access, "device_id")
	}
	meta := refreshMetadata(req, req.StorageJSON)
	label := c.label()
	meta["email"] = label
	meta["type"] = credentialProvider
	meta["oauth_provider"] = c.site()
	next := nextRefresh(c)
	return pluginapi.AuthRefreshResponse{
		Auth: pluginapi.AuthData{
			Provider:         credentialProvider,
			ID:               req.AuthID,
			Label:            label,
			StorageJSON:      marshalCredential(c),
			Metadata:         meta,
			NextRefreshAfter: next,
		},
		NextRefreshAfter: next,
	}, nil
}
