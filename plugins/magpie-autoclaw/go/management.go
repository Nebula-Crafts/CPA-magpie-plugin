package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type rpcAuthListResponse struct {
	Files []pluginapi.HostAuthFileEntry `json:"files"`
}

type rpcAuthGet struct {
	pluginapi.HostAuthGetRequest
	CallbackID string `json:"host_callback_id"`
}

type rpcAuthGetResponse struct {
	AuthIndex string          `json:"auth_index"`
	Name      string          `json:"name"`
	Path      string          `json:"path"`
	JSON      json.RawMessage `json:"json"`
}

type rpcAuthSave struct {
	pluginapi.HostAuthSaveRequest
	CallbackID string `json:"host_callback_id"`
}

type rpcAuthSaveResponse struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func pluginNotConfigured(sender cpaSender) bool { return sender.callbackID == "" }

func listAuthEntries(sender cpaSender) ([]pluginapi.HostAuthFileEntry, error) {
	var out rpcAuthListResponse
	err := hostRPC("host.auth.list", map[string]any{"host_callback_id": sender.callbackID}, &out)
	return out.Files, err
}

func loadAuthJSON(sender cpaSender, authIndex string) ([]byte, string, error) {
	var out rpcAuthGetResponse
	err := hostRPC("host.auth.get", rpcAuthGet{
		HostAuthGetRequest: pluginapi.HostAuthGetRequest{AuthIndex: authIndex},
		CallbackID:         sender.callbackID,
	}, &out)
	if err != nil {
		return nil, "", err
	}
	return out.JSON, firstNonEmpty(out.Name, authIndex), nil
}

func isAutoclawEntry(e pluginapi.HostAuthFileEntry) bool {
	if e.Provider == credentialProvider || e.Type == credentialProvider {
		return true
	}
	if strings.HasPrefix(e.ID, "autoclaw-") || strings.HasPrefix(e.Name, "autoclaw-") {
		return true
	}
	return false
}

type accountView struct {
	AuthIndex  string `json:"auth_index"`
	ID         string `json:"id,omitempty"`
	Label      string `json:"label"`
	Site       string `json:"site"`
	SiteName   string `json:"site_name"`
	Status     string `json:"status,omitempty"`
	Disabled   bool   `json:"disabled"`
	Expires    int64  `json:"expires,omitempty"`
	HasRefresh bool   `json:"has_refresh"`
	Source     string `json:"source,omitempty"`
}

func listAccounts(sender cpaSender) ([]accountView, error) {
	entries, err := listAuthEntries(sender)
	if err != nil {
		return nil, err
	}
	out := make([]accountView, 0, len(entries))
	for _, e := range entries {
		if !isAutoclawEntry(e) {
			continue
		}
		v := accountView{AuthIndex: e.AuthIndex, ID: e.ID, Label: firstNonEmpty(e.Label, e.Email, e.ID), Status: e.Status, Disabled: e.Disabled}
		if raw, _, err := loadAuthJSON(sender, e.AuthIndex); err == nil {
			if c, cerr := readCredential(raw); cerr == nil {
				v.Site = c.site()
				v.Label = c.label()
				v.Expires = c.Expires
				v.HasRefresh = c.Refresh != ""
				v.Source = c.Source
			}
		}
		if v.Site == "" {
			v.Site = siteOverseas
		}
		v.SiteName = displayName(v.Site)
		if v.Status == "" {
			if v.Disabled {
				v.Status = "disabled"
			} else {
				v.Status = "active"
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func loadCredential(sender cpaSender, authIndex string) (credential, error) {
	raw, _, err := loadAuthJSON(sender, authIndex)
	if err != nil {
		return credential{}, err
	}
	return readCredential(raw)
}

func saveCredential(sender cpaSender, c credential) (string, error) {
	id := authIDFor(c)
	var out rpcAuthSaveResponse
	err := hostRPC("host.auth.save", rpcAuthSave{
		HostAuthSaveRequest: pluginapi.HostAuthSaveRequest{Name: id, JSON: marshalCredential(c)},
		CallbackID:          sender.callbackID,
	}, &out)
	if err != nil {
		return "", err
	}
	return id, nil
}

func readBodyMap(r pluginapi.ManagementRequest) map[string]any {
	out := map[string]any{}
	if len(r.Body) > 0 {
		_ = json.Unmarshal(r.Body, &out)
	}
	return out
}

func bodyString(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// handlePluginAPI 处理插件自有管理路由（/v0/management/plugins/magpie-autoclaw/...）。
func handlePluginAPI(req pluginapi.ManagementRequest, sender cpaSender) (pluginapi.ManagementResponse, error) {
	suffix := strings.TrimPrefix(strings.TrimSpace(req.Path), managementRouteBase)
	switch suffix {
	case "/overview":
		if req.Method != http.MethodGet {
			return methodNotAllowed(http.MethodGet), nil
		}
		accounts, err := listAccounts(sender)
		if err != nil {
			accounts = []accountView{}
		}
		cfg := getConfig()
		return jsonResponse(http.StatusOK, map[string]any{
			"plugin": map[string]any{"id": pluginStoreID, "version": pluginVersion},
			"config": map[string]any{"default_site": cfg.DefaultSite, "max_concurrency": cfg.MaxConcurrency},
			"accounts": accounts,
		}), nil
	case "/usage":
		if req.Method != http.MethodGet {
			return methodNotAllowed(http.MethodGet), nil
		}
		return apiQuota(req, sender), nil
	case "/checkin":
		if req.Method != http.MethodPost {
			return methodNotAllowed(http.MethodPost), nil
		}
		return apiCheckin(req, sender), nil
	case "/login/token":
		if req.Method != http.MethodPost {
			return methodNotAllowed(http.MethodPost), nil
		}
		return apiPasteToken(req, sender), nil
	case "/login/sms/send":
		if req.Method != http.MethodPost {
			return methodNotAllowed(http.MethodPost), nil
		}
		return apiSMSStart(req, sender), nil
	case "/login/sms/verify":
		if req.Method != http.MethodPost {
			return methodNotAllowed(http.MethodPost), nil
		}
		return apiSMSVerify(req, sender), nil
	default:
		return jsonResponse(http.StatusNotFound, map[string]any{"error": "not_found"}), nil
	}
}

func apiQuota(req pluginapi.ManagementRequest, sender cpaSender) pluginapi.ManagementResponse {
	authIndex := strings.TrimSpace(req.Query.Get("auth_index"))
	if authIndex == "" {
		return jsonResponse(http.StatusBadRequest, map[string]any{"error": "auth_index is required"})
	}
	c, err := loadCredential(sender, authIndex)
	if err != nil {
		return jsonResponse(http.StatusNotFound, map[string]any{"error": "找不到该 AutoClaw 账号"})
	}
	site := c.site()
	resp := map[string]any{
		"account": map[string]any{"label": c.label(), "site": site, "site_name": displayName(site), "expires": c.Expires},
	}
	data, tries := fetchWallets(sender, c.Access, walletRoutes(site))
	if data != nil && data.TotalBalance != nil {
		resp["balance"] = *data.TotalBalance
		wallets := make([]map[string]any, 0, len(data.Wallets))
		for _, w := range data.Wallets {
			if w.Display != nil && !*w.Display {
				continue
			}
			wallets = append(wallets, map[string]any{
				"name":    firstNonEmpty(w.DisplayName, w.PublicWalletType, "积分"),
				"balance": w.Balance,
			})
		}
		resp["wallets"] = wallets
	} else {
		resp["error"] = walletsError(tries)
	}
	card, cardErr := readCheckinCard(sender, c.Access, site)
	if cardErr == nil {
		checkin := map[string]any{
			"status":      "unclaimed",
			"amount":      nil,
			"card_visible": card["card_visible"] == true,
		}
		if card["claim_status"] == "claimed" {
			checkin["status"] = "claimed"
			if amt := optNumber(card["claimed_amount"]); amt != nil {
				checkin["amount"] = *amt
			}
		} else if daily, ok := card["daily"].(map[string]any); ok {
			if amt := optNumber(daily["amount"]); amt != nil {
				checkin["amount"] = *amt
			}
			if streak := cardStreakFromAny(daily["streak"]); streak != nil {
				checkin["streak"] = *streak
			}
		}
		if streak := cardStreakFromAny(card["streak"]); streak != nil {
			checkin["streak"] = *streak
		}
		resp["checkin"] = checkin
	} else {
		resp["checkin"] = map[string]any{"status": "unknown"}
	}
	return jsonResponse(http.StatusOK, resp)
}

func apiCheckin(req pluginapi.ManagementRequest, sender cpaSender) pluginapi.ManagementResponse {
	body := readBodyMap(req)
	authIndex := bodyString(body, "auth_index")
	if authIndex == "" {
		return jsonResponse(http.StatusBadRequest, map[string]any{"error": "auth_index is required"})
	}
	c, err := loadCredential(sender, authIndex)
	if err != nil {
		return jsonResponse(http.StatusNotFound, map[string]any{"error": "找不到该 AutoClaw 账号"})
	}
	result := claimCheckin(sender, c.Access, c.site())
	return jsonResponse(http.StatusOK, result)
}

var probeHosts = map[string][]string{
	siteOverseas: {globalHost, cnHost},
	siteCN:       {cnHost, globalHost},
}

// probeToken 正向验证粘贴的 accessToken：上游对无效 token 回 HTTP 200 + code 410000。
func probeToken(sender httpSender, token, site string) bool {
	hosts := dedupeHosts(probeHosts[normSite(site)])
	for _, host := range hosts {
		resp, err := sender.Do(pluginapi.HTTPRequest{Method: http.MethodGet, URL: host + walletsPath, Headers: bizHeaders(token)})
		if err != nil {
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			continue
		}
		code, _ := saidOf(resp.Body)
		if resp.StatusCode >= 200 && resp.StatusCode < 300 && (code == "0" || code == "") {
			// 只有明确的 code 0 才算通过；缺 code 的 2xx 不算
			if code == "0" {
				return true
			}
		}
	}
	return false
}

func apiPasteToken(req pluginapi.ManagementRequest, sender cpaSender) pluginapi.ManagementResponse {
	body := readBodyMap(req)
	token := bareToken(bodyString(body, "token"))
	if token == "" {
		return jsonResponse(http.StatusBadRequest, map[string]any{"error": "请粘贴 accessToken"})
	}
	site := normSite(bodyString(body, "site"))
	if !probeToken(sender, token, site) {
		return jsonResponse(http.StatusBadRequest, map[string]any{"error": "accessToken 无效或已过期（上游未认可该登录）"})
	}
	deviceID := firstNonEmpty(jwtClaim(token, "device_id"), randomHex(32))
	base := globalHost
	if isCN(site) {
		base = cnHost
	}
	prof := fetchUserProfile(sender, token, base, deviceID, "")
	uid := firstNonEmpty(prof.UserID, jwtClaim(token, "user_id"), jwtClaim(token, "uid"), jwtClaim(token, "sub"))
	if uid == "" {
		uid = "tok-" + sha256Hex(token)[:12]
	}
	label := firstNonEmpty(prof.Name, prof.Phone, uid)
	expires := jwtExpiresAtMs(token) - oauthExpirySkewMs
	if expires <= 0 {
		expires = time.Now().UnixMilli() + int64(fallbackExpiresS*1000) - oauthExpirySkewMs
	}
	c := credential{
		Type:          credentialProvider,
		OAuthProvider: site,
		Access:        token,
		Expires:       expires,
		DeviceID:      deviceID,
		UID:           uid,
		Name:          prof.Name,
		Phone:         prof.Phone,
		Email:         label,
		AccountID:     label,
		Source:        "token",
	}
	id, err := saveCredential(sender, c)
	if err != nil {
		return jsonResponse(http.StatusBadGateway, map[string]any{"error": "保存凭据失败: " + err.Error()})
	}
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "id": id, "label": c.label(), "site": site, "site_name": displayName(site), "expires": expires})
}

func apiSMSStart(req pluginapi.ManagementRequest, sender cpaSender) pluginapi.ManagementResponse {
	body := readBodyMap(req)
	phone := bodyString(body, "phone")
	if !phonePattern.MatchString(phone) {
		return jsonResponse(http.StatusBadRequest, map[string]any{"error": "请输入 11 位手机号（不带 +86）"})
	}
	deviceID := randomHex(32)
	msg, err := runSendCode(sender, &loginFlow{}, phone, deviceID)
	if err != nil {
		return jsonResponse(http.StatusBadGateway, map[string]any{"error": err.Error()})
	}
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "device_id": deviceID, "message": msg})
}

func apiSMSVerify(req pluginapi.ManagementRequest, sender cpaSender) pluginapi.ManagementResponse {
	body := readBodyMap(req)
	phone := bodyString(body, "phone")
	code := bodyString(body, "code")
	deviceID := bodyString(body, "device_id")
	if !phonePattern.MatchString(phone) {
		return jsonResponse(http.StatusBadRequest, map[string]any{"error": "手机号格式不正确"})
	}
	if code == "" || deviceID == "" {
		return jsonResponse(http.StatusBadRequest, map[string]any{"error": "缺少验证码或 device_id，请先发送验证码"})
	}
	auth, _, err := runVerifyCode(sender, &loginFlow{DeviceID: deviceID}, phone, code, deviceID)
	if err != nil {
		return jsonResponse(http.StatusBadRequest, map[string]any{"error": err.Error()})
	}
	var c credential
	if json.Unmarshal(auth.StorageJSON, &c) != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"error": "凭据序列化失败"})
	}
	id, saveErr := saveCredential(sender, c)
	if saveErr != nil {
		return jsonResponse(http.StatusBadGateway, map[string]any{"error": "保存凭据失败: " + saveErr.Error()})
	}
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "id": id, "label": c.label(), "site": c.site(), "site_name": displayName(c.site())})
}
