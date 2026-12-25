package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const signInTimeout = 15 * time.Minute

var phonePattern = regexp.MustCompile(`^1\d{10}$`)

var loginPortPool = []int{18432, 19654, 19723, 53699}

// loginFlow 是一次登录会话：本地引导页收集输入，auth.login.poll 的宿主回调上下文执行上游请求。
type loginFlow struct {
	mu         sync.Mutex
	ID         string
	Key        string
	Site       string
	Vendor     string
	DeviceID   string
	Expires    time.Time
	Processing bool

	Status       string // waiting / pending / done / error
	Step         string // phone / sending / code / verifying / oauth / oauth_wait / exchanging / done
	Message      string
	Error        string
	AuthorizeURL string
	Captcha      map[string]any

	Phone          string
	Code           string
	CaptchaReceipt string
	OAuthCode      string
	OAuthState     string
	ExpectedState  string

	Pending string
	Fatal   bool
	Auth    *pluginapi.AuthData
	Summary *flowSummary
}

var loginFlows = struct {
	sync.Mutex
	m map[string]*loginFlow
}{m: map[string]*loginFlow{}}

func putFlow(f *loginFlow) {
	loginFlows.Lock()
	loginFlows.m[f.ID] = f
	for id, old := range loginFlows.m {
		if time.Now().After(old.Expires) {
			delete(loginFlows.m, id)
		}
	}
	loginFlows.Unlock()
}

func getFlow(id string) *loginFlow {
	loginFlows.Lock()
	defer loginFlows.Unlock()
	return loginFlows.m[id]
}

func deleteFlow(id string) {
	loginFlows.Lock()
	delete(loginFlows.m, id)
	loginFlows.Unlock()
}

func findFlowByExpectedState(state string) *loginFlow {
	loginFlows.Lock()
	defer loginFlows.Unlock()
	for _, f := range loginFlows.m {
		f.mu.Lock()
		match := f.ExpectedState != "" && f.ExpectedState == state && time.Now().Before(f.Expires)
		f.mu.Unlock()
		if match {
			return f
		}
	}
	return nil
}

// loginSite 解析登录入口：显式条目优先，旧宿主只传插件 id 时用配置的默认站点，未知值报错。
func loginSite(provider string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", pluginStoreID:
		return getConfig().DefaultSite, nil
	case siteOverseas:
		return siteOverseas, nil
	case siteCN:
		return siteCN, nil
	default:
		return "", errors.New("unknown login entry: use autoclaw or autoclaw-cn")
	}
}

// ---- 本地登录引导页服务器 ----

var localLogin struct {
	mu     sync.Mutex
	server *http.Server
	port   int
}

func ensureLoginServer() (int, error) {
	localLogin.mu.Lock()
	defer localLogin.mu.Unlock()
	if localLogin.server != nil {
		return localLogin.port, nil
	}
	var ln net.Listener
	for _, p := range loginPortPool {
		l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			ln = l
			localLogin.port = p
			break
		}
	}
	if ln == nil {
		return 0, fmt.Errorf("本地端口 %d 均被占用——OAuth 回调需要其中之一（官方客户端白名单端口）", loginPortPool)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", serveLoginPage)
	mux.HandleFunc("/api/flow", serveFlowAPI)
	mux.HandleFunc("/api/cmd", serveFlowCmd)
	mux.HandleFunc("/auth/callback-", serveOAuthCallback)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	localLogin.server = srv
	go func() { _ = srv.Serve(ln) }()
	return localLogin.port, nil
}

func localOriginOK(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	ok, _ := regexp.MatchString(`(?i)^https?://(127\.0\.0\.1|localhost|\[::1\])(:\d+)?$`, origin)
	return ok
}

func flowView(f *loginFlow) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return map[string]any{
		"status":         f.Status,
		"step":           f.Step,
		"message":        f.Message,
		"error":          f.Error,
		"authorize_url":  f.AuthorizeURL,
		"captcha_config": f.Captcha,
		"vendor":         f.Vendor,
		"site":           f.Site,
		"site_name":      displayName(f.Site),
		"phone":          f.Phone,
		"summary":        f.Summary,
		"expires_at":     f.Expires.UnixMilli(),
	}
}

func serveLoginPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	id := r.URL.Query().Get("state")
	key := r.URL.Query().Get("k")
	f := getFlow(id)
	if f == nil {
		writeNoticePage(w, http.StatusNotFound, "登录会话不存在", "本次登录已过期或已结束，请回到 Oh-My-CPA 控制台重新发起 AutoClaw 登录。", "", "", false)
		return
	}
	f.mu.Lock()
	ok := f.Key == key && time.Now().Before(f.Expires)
	site := f.Site
	f.mu.Unlock()
	if !ok {
		writeNoticePage(w, http.StatusForbidden, "无法打开登录页", "请使用控制台给出的登录链接，或重新发起 AutoClaw 登录。", "", "", false)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, renderAuthPage(site, id, key))
}

func serveFlowAPI(w http.ResponseWriter, r *http.Request) {
	writeJSON := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	id := r.URL.Query().Get("state")
	key := r.URL.Query().Get("k")
	f := getFlow(id)
	if f == nil {
		writeJSON(http.StatusNotFound, map[string]any{"error": "登录会话不存在或已过期"})
		return
	}
	f.mu.Lock()
	ok := f.Key == key
	f.mu.Unlock()
	if !ok {
		writeJSON(http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	writeJSON(http.StatusOK, flowView(f))
}

func serveFlowCmd(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "method not allowed"})
		return
	}
	if !localOriginOK(r) {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "forbidden origin"})
		return
	}
	var body struct {
		State   string `json:"state"`
		Key     string `json:"k"`
		Action  string `json:"action"`
		Phone   string `json:"phone"`
		Code    string `json:"code"`
		Vendor  string `json:"vendor"`
		Receipt string `json:"receipt"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body) != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid body"})
		return
	}
	f := getFlow(body.State)
	if f == nil {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "登录会话不存在或已过期，请重新发起登录"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Key != body.Key {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "forbidden"})
		return
	}
	if time.Now().After(f.Expires) {
		f.Status, f.Error = "error", "登录已超时，请重新发起登录"
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": f.Error})
		return
	}
	if f.Status == "done" {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": errFlowFinished.Error()})
		return
	}
	switch body.Action {
	case "vendor":
		if body.Vendor == "zai" {
			f.Vendor = "zai"
		} else {
			f.Vendor = "google"
		}
		if f.Step == "oauth" && f.Pending == "" {
			f.Error = ""
			f.Message = ""
		}
	case "send_code":
		phone := strings.TrimSpace(body.Phone)
		if !phonePattern.MatchString(phone) {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "请输入 11 位手机号（不带 +86）"})
			return
		}
		f.Phone = phone
		f.Pending = "send_code"
		f.Step = "sending"
		f.Message = "正在发送验证码…"
		f.Error = ""
	case "verify":
		code := strings.TrimSpace(body.Code)
		if code == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "请输入收到的验证码"})
			return
		}
		f.Code = code
		f.Pending = "verify"
		f.Step = "verifying"
		f.Message = "正在登录…"
		f.Error = ""
	case "oauth_start":
		if body.Vendor == "zai" {
			f.Vendor = "zai"
		} else {
			f.Vendor = "google"
		}
		if f.Vendor != "google" && f.Vendor != "zai" {
			f.Vendor = "google"
		}
		f.CaptchaReceipt = strings.TrimSpace(body.Receipt)
		f.Pending = "oauth_url"
		f.Step = "oauth"
		f.Status = "waiting"
		f.Message = "正在获取授权页地址…"
		f.Error = ""
		f.AuthorizeURL = ""
		f.ExpectedState = ""
		f.OAuthCode = ""
		f.OAuthState = ""
	case "abort":
		f.Pending = ""
		f.Status = "error"
		f.Fatal = true
		f.Error = "用户取消登录"
	default:
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "unknown action"})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

func serveOAuthCallback(w http.ResponseWriter, r *http.Request) {
	vendor := strings.TrimPrefix(r.URL.Path, "/auth/callback-")
	if vendor != "google" && vendor != "zai" {
		http.NotFound(w, r)
		return
	}
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	f := findFlowByExpectedState(state)
	if f == nil {
		writeCallbackPage(w, false, "授权尚未发起或已结束，请回控制台重新发起登录。", "")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	backURL := fmt.Sprintf("http://127.0.0.1:%d/?state=%s&k=%s", localLogin.port, f.ID, f.Key)
	if code == "" || f.Vendor != vendor {
		writeCallbackPage(w, false, "回调校验失败，已拒绝——请重新发起登录。", backURL)
		return
	}
	f.OAuthCode = code
	f.OAuthState = state
	f.Pending = "exchange"
	f.Step = "exchanging"
	f.Message = "授权成功，正在换取登录令牌…"
	f.Error = ""
	writeCallbackPage(w, true, "", backURL)
}

func writeCallbackPage(w http.ResponseWriter, ok bool, note, backURL string) {
	if ok {
		writeNoticePage(w, http.StatusOK, "授权完成", "已收到授权结果，正在换取登录令牌并保存账号。可关闭此页，登录页会自动显示账号与额度信息。", backURL, "返回登录页查看结果", true)
		return
	}
	writeNoticePage(w, http.StatusOK, "授权未能完成", note, backURL, "返回登录页重试", false)
}

// ---- AuthProvider ----

func authEntries() []pluginapi.AuthProviderEntry {
	return []pluginapi.AuthProviderEntry{
		{Identifier: siteOverseas, Name: "AutoClaw 国际版", Logo: resourceAssetURL(logoAssetName)},
		{Identifier: siteCN, Name: "AutoClaw 国内版", Logo: resourceAssetURL(logoAssetName)},
	}
}

func startLogin(req pluginapi.AuthLoginStartRequest, sender httpSender) (pluginapi.AuthLoginStartResponse, error) {
	var out pluginapi.AuthLoginStartResponse
	site, err := loginSite(req.Provider)
	if err != nil {
		return out, err
	}
	port, err := ensureLoginServer()
	if err != nil {
		return out, err
	}
	now := time.Now()
	f := &loginFlow{
		ID:       randomHex(16),
		Key:      randomHex(16),
		Site:     site,
		Vendor:   "google",
		DeviceID: randomHex(32),
		Expires:  now.Add(signInTimeout),
		Status:   "waiting",
		Step:     "oauth",
	}
	if site == siteCN {
		f.Step = "phone"
	} else {
		// 海外登录：启动时读取滑块配置（失败按未启用处理）
		body, _ := json.Marshal(map[string]any{})
		if resp, callErr := sender.Do(pluginapi.HTTPRequest{Method: http.MethodPost, URL: globalHost + "/userapi/overseasv1/oauth-captcha-config", Headers: bizHeaders(""), Body: body}); callErr == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var env struct {
				Code json.RawMessage `json:"code"`
				Data map[string]any  `json:"data"`
			}
			if json.Unmarshal(resp.Body, &env) == nil && env.Data != nil {
				f.Captcha = env.Data
			}
		}
		if f.Captcha == nil {
			f.Captcha = map[string]any{"enabled": false}
		}
	}
	putFlow(f)
	url := fmt.Sprintf("http://127.0.0.1:%d/?state=%s&k=%s", port, f.ID, f.Key)
	return pluginapi.AuthLoginStartResponse{Provider: credentialProvider, URL: url, State: f.ID, ExpiresAt: f.Expires}, nil
}

func pollLogin(req pluginapi.AuthLoginPollRequest, sender httpSender) (pluginapi.AuthLoginPollResponse, error) {
	pending := pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending}
	f := getFlow(req.State)
	if f == nil {
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "登录会话不存在或已过期，请重新发起登录"}, nil
	}
	if time.Now().After(f.Expires) {
		deleteFlow(f.ID)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "登录已超时，请重新发起登录"}, nil
	}
	f.mu.Lock()
	if f.Status == "done" && f.Auth != nil {
		auth := *f.Auth
		f.mu.Unlock()
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusSuccess, Auth: auth}, nil
	}
	if f.Error != "" && f.Pending == "" {
		if f.Fatal {
			msg := f.Error
			f.mu.Unlock()
			return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: msg}, nil
		}
		// 可重试的错误（验证码错误、授权页获取失败等）：会话继续等待，引导页可改写输入后重试。
		pending.Message = f.Error
		f.mu.Unlock()
		return pending, nil
	}
	pending.Message = f.Message
	if f.Pending == "" || f.Processing {
		f.mu.Unlock()
		return pending, nil
	}
	action := f.Pending
	f.Pending = ""
	f.Processing = true
	f.Status = "pending"
	site := f.Site
	deviceID := f.DeviceID
	f.mu.Unlock()

	var (
		auth *pluginapi.AuthData
		msg  string
		err  error
	)
	switch action {
	case "send_code":
		f.mu.Lock()
		phone := f.Phone
		f.mu.Unlock()
		msg, err = runSendCode(sender, f, phone, deviceID)
	case "verify":
		f.mu.Lock()
		phone, code := f.Phone, f.Code
		f.mu.Unlock()
		auth, msg, err = runVerifyCode(sender, f, phone, code, deviceID)
	case "oauth_url":
		f.mu.Lock()
		vendor, receipt := f.Vendor, f.CaptchaReceipt
		f.mu.Unlock()
		msg, err = runOAuthURL(sender, f, vendor, receipt, deviceID)
	case "exchange":
		f.mu.Lock()
		vendor, code, state := f.Vendor, f.OAuthCode, f.OAuthState
		f.mu.Unlock()
		auth, msg, err = runOAuthExchange(sender, f, vendor, code, state, deviceID)
	}

	f.mu.Lock()
	f.Processing = false
	if err != nil || (action == "send_code") && msg == "" {
		// 失败：把错误写回页面，停留在可重试步骤
		if err == nil {
			err = errors.New("操作失败")
		}
		f.Error = err.Error()
		if f.Step == "sending" || f.Step == "verifying" || f.Step == "oauth" || f.Step == "exchanging" {
			if site == siteCN {
				if action == "send_code" {
					f.Step = "phone"
				} else {
					f.Step = "code"
				}
			} else {
				f.Step = "oauth"
			}
		}
		f.Message = ""
		msg = f.Error
		f.mu.Unlock()
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending, Message: msg}, nil
	}
	if action == "send_code" {
		f.Step = "code"
		f.Message = msg
		f.Error = ""
		f.mu.Unlock()
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending, Message: msg}, nil
	}
	if action == "oauth_url" {
		f.Step = "oauth_wait"
		f.Message = msg
		f.Error = ""
		f.mu.Unlock()
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending, Message: msg}, nil
	}
	// verify / exchange 成功
	f.Auth = auth
	f.Status = "done"
	f.Step = "done"
	f.Message = ""
	f.Error = ""
	f.mu.Unlock()
	if auth != nil {
		// 在宿主回调上下文里读取一次账号数据（积分、签到），给引导页的成功态展示。
		summary := buildFlowSummary(sender, *auth)
		f.mu.Lock()
		f.Summary = summary
		f.Expires = time.Now().Add(flowRetentionAfterDone)
		f.mu.Unlock()
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusSuccess, Auth: *auth}, nil
	}
	return pending, nil
}

func runSendCode(sender httpSender, f *loginFlow, phone, deviceID string) (string, error) {
	body, _ := json.Marshal(map[string]any{"source_id": product, "device_id": deviceID, "phone": phone})
	env, err := callEnvelope(sender, http.MethodPost, cnHost+"/userapi/v1/agent-send-code", "", body, nil)
	if err != nil {
		return "", err
	}
	if env.Status < 200 || env.Status >= 300 || (env.Code != "" && env.Code != "0") {
		return "", fmt.Errorf("发送验证码失败: %s", firstNonEmpty(env.Msg, "code "+env.Code))
	}
	return fmt.Sprintf("验证码已发送到 %s 的短信，请输入收到的验证码。", maskPhone(phone)), nil
}

func runVerifyCode(sender httpSender, f *loginFlow, phone, code, deviceID string) (*pluginapi.AuthData, string, error) {
	var codeVal any = strings.TrimSpace(code)
	if n, err := strconv.Atoi(strings.TrimSpace(code)); err == nil {
		codeVal = n
	}
	body, _ := json.Marshal(map[string]any{"source_id": product, "device_id": deviceID, "phone": phone, "code": codeVal})
	env, err := callEnvelope(sender, http.MethodPost, cnHost+"/userapi/v1/agent-login/", "", body, nil)
	if err != nil {
		return nil, "", err
	}
	if env.Status < 200 || env.Status >= 300 || (env.Code != "" && env.Code != "0") || len(env.Data) == 0 {
		return nil, "", fmt.Errorf("登录失败: %s", firstNonEmpty(env.Msg, "code "+env.Code))
	}
	access, refresh, expires, err := tokenFields(env.Data, "")
	if err != nil {
		return nil, "", err
	}
	var data struct {
		UserID string `json:"user_id"`
	}
	_ = json.Unmarshal(env.Data, &data)
	prof := fetchUserProfile(sender, access, cnHost, deviceID, refresh)
	uid := firstNonEmpty(prof.UserID, data.UserID, jwtClaim(access, "user_id"), jwtClaim(access, "uid"), maskPhone(phone), "cn-"+randomHex(6))
	label := firstNonEmpty(prof.Name, maskPhone(phone), prof.Phone, uid)
	c := credential{
		Type:          credentialProvider,
		OAuthProvider: siteCN,
		Access:        access,
		Refresh:       refresh,
		Expires:       expires,
		DeviceID:      deviceID,
		UID:           uid,
		Name:          prof.Name,
		Phone:         firstNonEmpty(prof.Phone, phone),
		Email:         label,
		AccountID:     label,
		Source:        "sms",
	}
	auth := authFor(c)
	return &auth, "", nil
}

func runOAuthURL(sender httpSender, f *loginFlow, vendor, receipt, deviceID string) (string, error) {
	if vendor != "zai" {
		vendor = "google"
	}
	port := localLogin.port
	redirect := fmt.Sprintf("http://localhost:%d/auth/callback-%s", port, vendor)
	payload := map[string]any{"source_id": product, "device_id": deviceID, "navigate_uri": redirect}
	if receipt != "" {
		payload["ali_captcha_verify_param"] = receipt
	}
	body, _ := json.Marshal(payload)
	env, err := callEnvelope(sender, http.MethodPost, globalHost+"/userapi/overseasv1/"+vendor+"-oauth-url", "", body, nil)
	if err != nil {
		return "", err
	}
	if env.Status < 200 || env.Status >= 300 || env.Code != "0" || len(env.Data) == 0 {
		return "", fmt.Errorf("获取授权页失败: %s", firstNonEmpty(env.Msg, "code "+env.Code))
	}
	var data map[string]any
	_ = json.Unmarshal(env.Data, &data)
	authURL := firstNonEmpty(asString(data["oauth_url"]), asString(data["url"]), asString(data["login_url"]), asString(data["auth_url"]), asString(data["verify_url"]))
	if authURL == "" {
		return "", errors.New("上游未返回授权页地址")
	}
	state := ""
	if u, err := url.Parse(authURL); err == nil {
		state = u.Query().Get("state")
	}
	if state == "" {
		return "", errors.New("上游授权页地址缺少 state 参数，已取消登录（回调校验必需）")
	}
	f.mu.Lock()
	f.ExpectedState = state
	f.AuthorizeURL = authURL
	f.OAuthCode = ""
	f.OAuthState = ""
	f.mu.Unlock()
	return "请在打开的授权页完成登录，完成后自动返回。", nil
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func runOAuthExchange(sender httpSender, f *loginFlow, vendor, code, state, deviceID string) (*pluginapi.AuthData, string, error) {
	if vendor != "zai" {
		vendor = "google"
	}
	port := localLogin.port
	redirect := fmt.Sprintf("http://localhost:%d/auth/callback-%s", port, vendor)
	body, _ := json.Marshal(map[string]any{"source_id": product, "device_id": deviceID, "code": code, "state": state, "navigate_uri": redirect})
	env, err := callEnvelope(sender, http.MethodPost, globalHost+"/userapi/overseasv1/"+vendor+"-oauth-login", "", body, nil)
	if err != nil {
		return nil, "", err
	}
	if env.Status < 200 || env.Status >= 300 || env.Code != "0" || len(env.Data) == 0 {
		return nil, "", fmt.Errorf("登录失败: %s", firstNonEmpty(env.Msg, "code "+env.Code))
	}
	access, refresh, expires, err := tokenFields(env.Data, "")
	if err != nil {
		return nil, "", err
	}
	var data struct {
		UserID string `json:"user_id"`
	}
	_ = json.Unmarshal(env.Data, &data)
	prof := fetchUserProfile(sender, access, globalHost, deviceID, refresh)
	uid := firstNonEmpty(prof.UserID, data.UserID, jwtClaim(access, "user_id"), jwtClaim(access, "sub"), "ov-"+randomHex(6))
	label := firstNonEmpty(prof.Name, prof.Phone, uid)
	c := credential{
		Type:          credentialProvider,
		OAuthProvider: siteOverseas,
		Access:        access,
		Refresh:       refresh,
		Expires:       expires,
		DeviceID:      deviceID,
		UID:           uid,
		Name:          prof.Name,
		Phone:         prof.Phone,
		Email:         firstNonEmpty(prof.Name, prof.Phone, uid),
		AccountID:     label,
		Source:        "oauth-" + vendor,
	}
	auth := authFor(c)
	return &auth, "", nil
}

// parseAuth 识别已落盘的 "type": "autoclaw" 凭据文件并保留宿主管理字段。
func parseAuth(req pluginapi.AuthParseRequest) pluginapi.AuthParseResponse {
	switch strings.ToLower(strings.TrimSpace(req.Provider)) {
	case "", credentialProvider, siteCN, pluginStoreID:
	default:
		return pluginapi.AuthParseResponse{}
	}
	var persisted struct {
		Type  string `json:"type"`
		Email string `json:"email"`
		Label string `json:"label"`
	}
	if json.Unmarshal(req.RawJSON, &persisted) != nil || persisted.Type != credentialProvider {
		return pluginapi.AuthParseResponse{}
	}
	c, err := readCredential(req.RawJSON)
	if err != nil {
		return pluginapi.AuthParseResponse{}
	}
	name := req.FileName
	if name == "" {
		name = req.Path
	}
	label := firstNonEmpty(persisted.Label, persisted.Email, c.label())
	meta := persistedMetadata(req.RawJSON)
	meta["email"] = label
	meta["type"] = credentialProvider
	meta["oauth_provider"] = c.site()
	a := pluginapi.AuthData{
		Provider:         credentialProvider,
		ID:               name,
		FileName:         req.FileName,
		Label:            label,
		StorageJSON:      append([]byte(nil), req.RawJSON...),
		Metadata:         meta,
		NextRefreshAfter: nextRefresh(c),
	}
	return pluginapi.AuthParseResponse{Handled: true, Auth: a}
}
