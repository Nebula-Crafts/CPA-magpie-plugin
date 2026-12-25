package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type fakeSender struct {
	mu      sync.Mutex
	calls   []pluginapi.HTTPRequest
	handler func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error)
}

func (f *fakeSender) Do(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	h := f.handler
	f.mu.Unlock()
	if h == nil {
		return pluginapi.HTTPResponse{StatusCode: 500}, nil
	}
	return h(req)
}

func jsonResp(status int, body string) pluginapi.HTTPResponse {
	return pluginapi.HTTPResponse{StatusCode: status, Headers: http.Header{"Content-Type": {"application/json"}}, Body: []byte(body)}
}

func makeJWT(claims map[string]any) string {
	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	raw, _ := json.Marshal(claims)
	return head + "." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}

func TestRewriteBodyOverseas(t *testing.T) {
	in := `{
		"model":"zai_auto","max_tokens":99,"stream":true,"tools":[],
		"messages":[
			{"role":"system","content":"You are Claude Code, the CLI."},
			{"role":"user","content":null,"reasoning_content":"old"},
			{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":{"a":1}}}]}
		]}`
	payload, body, ok := rewriteBody([]byte(in), nil, "")
	if !ok {
		t.Fatal("rewrite failed")
	}
	if _, has := payload["max_tokens"]; has {
		t.Fatal("max_tokens not removed")
	}
	if _, has := payload["tools"]; has {
		t.Fatal("empty tools not removed")
	}
	if _, has := payload["tool_choice"]; has {
		t.Fatal("tool_choice not removed")
	}
	msgs := payload["messages"].([]any)
	sys := msgs[0].(map[string]any)["content"].(string)
	if !strings.HasPrefix(sys, officialSystemPrompt+"\n\n") {
		t.Fatalf("system prompt not prefixed: %q", sys)
	}
	if !strings.Contains(sys, "You are the Claude Code CLI") {
		t.Fatalf("identity line not rewritten: %q", sys)
	}
	user := msgs[1].(map[string]any)
	if user["content"] != "" {
		t.Fatalf("null content should become empty string, got %#v", user["content"])
	}
	if _, has := user["reasoning_content"]; has {
		t.Fatal("reasoning_content should be removed")
	}
	call := msgs[2].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)
	args := call["function"].(map[string]any)["arguments"]
	if s, ok := args.(string); !ok || !strings.Contains(s, `"a":1`) {
		t.Fatalf("tool arguments should be JSON string, got %#v", args)
	}
	if !strings.Contains(string(body), `"stream":true`) {
		t.Fatalf("stream flag should be preserved: %s", body)
	}
}

func TestRewriteBodyPrependsSystemAndForcesStream(t *testing.T) {
	in := `{"model":"m","stream":false,"messages":[{"role":"user","content":"hi"}]}`
	force := true
	payload, body, ok := rewriteBody([]byte(in), &force, "m")
	if !ok {
		t.Fatal("rewrite failed")
	}
	msgs := payload["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("expected prepended system message, got %d", len(msgs))
	}
	if msgs[0].(map[string]any)["content"] != officialSystemPrompt {
		t.Fatalf("unexpected system prompt: %#v", msgs[0])
	}
	if !strings.Contains(string(body), `"stream":true`) {
		t.Fatalf("stream not forced true: %s", body)
	}
	if _, _, ok := rewriteBody([]byte(`{"model":"m"}`), nil, ""); ok {
		t.Fatal("payload without messages should be rejected")
	}
}

func TestUnflagPatterns(t *testing.T) {
	cases := map[string]string{
		"You are a coding agent powered by the glm-5.3 model.": "powered by a local model",
		"You are a coding agent powered by the GLM-5.4 model.":  "powered by a local model",
		"You are Hermes Agent, built by Nous Research":         "You are the agent Hermes",
		"You are an interactive agent in TraeCode that helps":  "Trae app",
		"an agent for Claude Code CLI":                         "an agent for Claude Code CLI",
		"an agent for Claude Code.":                            "an agent for the Claude Code CLI.",
	}
	for in, want := range cases {
		got := unflagged(in)
		if !strings.Contains(got, want) {
			t.Errorf("unflagged(%q) = %q, want contains %q", in, got, want)
		}
	}
}

func TestTokenFieldsFromJWT(t *testing.T) {
	access := makeJWT(map[string]any{"exp": 4102444800, "device_id": "dev-1"})
	data, _ := json.Marshal(map[string]any{"access_token": "Bearer " + access, "refresh_token": "rt-1"})
	a, r, exp, err := tokenFields(data, "")
	if err != nil {
		t.Fatal(err)
	}
	if a != access || r != "rt-1" {
		t.Fatalf("unexpected tokens: %q %q", a, r)
	}
	if exp != 4102444800*1000-oauthExpirySkewMs {
		t.Fatalf("unexpected expiry %d", exp)
	}
	if _, _, _, err := tokenFields([]byte(`{"access_token":"a"}`), ""); err == nil {
		t.Fatal("missing refresh should fail")
	}
}

func TestRefusalClassification(t *testing.T) {
	if banned := bannedSaid([]byte(`{"code":410004,"message":"The account has been banned"}`)); banned == "" {
		t.Fatal("ban not detected")
	}
	if msg, ok := isQuotaRefusal(403, []byte(`{"code":810000,"message":"GLM-5.3 免费额度已用完"}`)); !ok || !strings.Contains(msg, "额度") {
		t.Fatalf("quota refusal not detected: %q %v", msg, ok)
	}
	if _, ok := isQuotaRefusal(403, []byte(`{"code":410004,"message":"banned"}`)); ok {
		t.Fatal("ban must not be read as quota")
	}
	if msg, ok := isQuotaRefusal(403, []byte(`{"message":"余额不足"}`)); !ok || msg == "" {
		t.Fatal("quota words not detected")
	}
}

func TestWalletRoutesOrder(t *testing.T) {
	cn := walletRoutes(siteCN)
	if cn[0].Host != managedHost || !cn[0].SignIn {
		t.Fatalf("cn route order wrong: %+v", cn)
	}
	ov := walletRoutes(siteOverseas)
	if ov[0].Host != globalHost || ov[1].Host != zaiHost {
		t.Fatalf("overseas route order wrong: %+v", ov)
	}
}

func TestFetchWalletsAndSignInHolds(t *testing.T) {
	sender := &fakeSender{handler: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.Contains(req.URL, walletsPath) {
			return jsonResp(200, `{"code":0,"data":{"total_balance":"1234.5","wallets":[{"display_name":"活动积分","balance":1000},{"display_name":"基础积分","balance":234.5}]}}`), nil
		}
		return jsonResp(404, `{}`), nil
	}}
	data, tries := fetchWallets(sender, "tok", []walletRoute{{Host: globalHost, Home: true, SignIn: true, Header: func(string) http.Header { return http.Header{} }}})
	if data == nil || data.TotalBalance == nil || *data.TotalBalance != 1234.5 {
		t.Fatalf("wallets not parsed: %+v tries=%+v", data, tries)
	}
	if len(data.Wallets) != 2 {
		t.Fatalf("wallets list not parsed: %+v", data.Wallets)
	}
	holds := signInHolds(sender, "tok", []walletRoute{{Host: globalHost, Home: true, SignIn: true, Header: func(string) http.Header { return http.Header{} }}})
	if holds == nil || !*holds {
		t.Fatalf("signInHolds should be true, got %v", holds)
	}
}

func TestSignInHoldsFalse(t *testing.T) {
	sender := &fakeSender{handler: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonResp(200, `{"code":410000,"msg":"Please log in to continue."}`), nil
	}}
	holds := signInHolds(sender, "tok", []walletRoute{{Host: globalHost, SignIn: true, Header: func(string) http.Header { return http.Header{} }}})
	if holds == nil || *holds {
		t.Fatalf("all refused should be false, got %v", holds)
	}
}

func TestQuotaFetchAndCheckin(t *testing.T) {
	sender := &fakeSender{handler: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.Contains(req.URL, walletsPath):
			return jsonResp(200, `{"code":0,"data":{"total_balance":500,"wallets":[{"display_name":"赠送积分","balance":500}]}}`), nil
		case strings.HasSuffix(req.URL, checkinCardPth):
			return jsonResp(200, `{"code":0,"data":{"biz_date":"2026-12-25","claim_status":"unclaimed","card_visible":true,"daily":{"amount":88,"streak":{"current_streak_days":3}}}}`), nil
		case strings.HasSuffix(req.URL, checkinClaim):
			if req.Method != http.MethodPost {
				t.Errorf("claim should POST")
			}
			return jsonResp(200, `{"code":0,"data":{"result":"success","claimed_amount":88,"streak":{"current_streak_days":4},"items":[{"replayed":false}]}}`), nil
		}
		return jsonResp(404, `{}`), nil
	}}
	cred := credential{Type: credentialProvider, OAuthProvider: siteCN, Access: "tok", UID: "u1"}
	raw, _ := json.Marshal(cred)
	resp, err := quotaFetch(pluginapi.QuotaFetchRequest{StorageJSON: raw}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Subscription == nil || resp.Subscription.Plan != "AutoClaw 国内版" {
		t.Fatalf("unexpected subscription: %+v", resp.Subscription)
	}
	if len(resp.Summary) < 2 || resp.Summary[0].Value != 500 {
		t.Fatalf("unexpected summary: %+v", resp.Summary)
	}
	if len(resp.Groups) != 1 || resp.Groups[0].Buckets[0].RemainingFraction != 0 {
		t.Fatalf("expected unclaimed checkin bucket, got %+v", resp.Groups)
	}
	res := claimCheckin(sender, "tok", siteCN)
	if res.Outcome != "claimed" || res.Credit == nil || *res.Credit != 88 || res.Streak == nil || *res.Streak != 4 {
		t.Fatalf("unexpected claim result: %+v", res)
	}
}

func TestCatalogModelsFilters(t *testing.T) {
	sender := &fakeSender{handler: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if !strings.HasSuffix(req.URL, catalogPath) {
			t.Fatalf("unexpected url %s", req.URL)
		}
		if req.Headers.Get("X-Channel") != cnChannel {
			t.Errorf("cn catalog should use channel %s, got %q", cnChannel, req.Headers.Get("X-Channel"))
		}
		return jsonResp(200, `{"models":[
			"zai_auto",
			{"id":"zaicoding_glm-5.3","name":"GLM-5.3","api":"openai-completions","reasoning":true,"input":["text","image"],"contextWindow":200000,"maxTokens":65536,"reasoningLevels":["low","high","max"],"creditCostFactor":2.25},
			{"id":"claude-x","name":"X","api":"anthropic-messages"},
			{"id":"hidden-one","api":"openai-completions","metadata":{"gates":[{"effect":"hidden","dimension":"channel","in":["domestic"]}]}}
		]}`), nil
	}}
	models := catalogModels(sender, siteCN, "tok")
	if len(models) != 2 {
		t.Fatalf("expected 2 models after filtering, got %+v", models)
	}
	if models[0].ID != "zai_auto" || models[0].Name != "Auto" || models[0].Context != 1048576 {
		t.Fatalf("bare id should map to known seed: %+v", models[0])
	}
	if models[1].ID != "zaicoding_glm-5.3" || models[1].Images != true || models[1].Output != 65536 || len(models[1].Levels) != 3 {
		t.Fatalf("catalog entry not parsed: %+v", models[1])
	}
}

func TestModelsFallbackOnError(t *testing.T) {
	sender := &fakeSender{handler: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonResp(401, `{"error":"nope"}`), nil
	}}
	raw := marshalCredential(credential{Type: credentialProvider, OAuthProvider: siteOverseas, Access: "tok", UID: "u"})
	resp, err := modelsForAuth(pluginapi.AuthModelRequest{StorageJSON: raw}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Models) != 4 || resp.Models[0].ID != "zai_auto" {
		t.Fatalf("expected overseas fallback models, got %+v", resp.Models)
	}
}

func TestRefreshSharedSingleFlight(t *testing.T) {
	newAccess := makeJWT(map[string]any{"exp": 4102444800, "device_id": "d"})
	var hits int32
	sender := &fakeSender{handler: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if strings.Contains(req.URL, "/userapi/v1/refresh") {
			atomic.AddInt32(&hits, 1)
			body, _ := json.Marshal(map[string]any{"code": 0, "data": map[string]any{"access_token": newAccess, "refresh_token": "new-rt"}})
			return pluginapi.HTTPResponse{StatusCode: 200, Body: body}, nil
		}
		return jsonResp(404, `{}`), nil
	}}
	// 清空全局单飞表，避免测试间干扰
	refreshMu.Lock()
	refreshGates = map[string]*refreshGate{}
	rotatedMemo = map[string]rotatedToken{}
	refreshMu.Unlock()

	var wg sync.WaitGroup
	results := make([][3]string, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			a, r, _, err := refreshShared(sender, "spent-rt", []string{globalHost, cnHost})
			if err != nil {
				t.Errorf("refresh error: %v", err)
				return
			}
			results[i] = [3]string{a, r, ""}
		}(i)
	}
	wg.Wait()
	if n := atomic.LoadInt32(&hits); n != 1 {
		t.Fatalf("same refresh token should hit upstream once, got %d", n)
	}
	if results[0][0] != newAccess || results[1][0] != newAccess || results[0][1] != "new-rt" {
		t.Fatalf("unexpected refresh results: %+v", results)
	}
	// 60 秒内旧 RT 再次续期应直接命中旋转备忘录，不再打网络
	if _, r, _, err := refreshShared(sender, "spent-rt", nil); err != nil || r != "new-rt" {
		t.Fatalf("memo reuse failed: r=%q err=%v", r, err)
	}
	if n := atomic.LoadInt32(&hits); n != 1 {
		t.Fatalf("memo should avoid extra upstream call, got %d hits", n)
	}
}

func TestRefreshCredentialPreservesMetadataAndKeepsBan(t *testing.T) {
	// 封禁：刷新返回 403 410004，应保留登录（403 permission_error），而不是要求重登
	sender := &fakeSender{handler: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonResp(403, `{"code":410004,"message":"The account has been banned"}`), nil
	}}
	refreshMu.Lock()
	refreshGates = map[string]*refreshGate{}
	rotatedMemo = map[string]rotatedToken{}
	refreshMu.Unlock()
	raw := marshalCredential(credential{Type: credentialProvider, OAuthProvider: siteOverseas, Access: "a", Refresh: "rt-banned", UID: "u"})
	_, err := refreshCredential(pluginapi.AuthRefreshRequest{AuthID: "autoclaw-x.json", StorageJSON: raw, Metadata: map[string]any{"note": "keep me"}}, sender)
	if err == nil || !strings.Contains(err.Error(), "banned") {
		t.Fatalf("expected banned refresh error, got %v", err)
	}
}

func TestAuthForAndParseAuthRoundTrip(t *testing.T) {
	c := credential{Type: credentialProvider, OAuthProvider: siteCN, Access: "a", Refresh: "r", Expires: 4102444800000, UID: "u1", Name: "小明", Phone: "13800138000", Source: "sms"}
	auth := authFor(c)
	if !strings.HasPrefix(auth.ID, "autoclaw-") || !strings.HasSuffix(auth.ID, ".json") {
		t.Fatalf("unexpected auth id %q", auth.ID)
	}
	if auth.Metadata["type"] != credentialProvider || auth.Metadata["oauth_provider"] != siteCN {
		t.Fatalf("unexpected metadata: %+v", auth.Metadata)
	}
	if auth.Label != "小明" {
		t.Fatalf("label should prefer name, got %q", auth.Label)
	}
	// 落盘文件合并宿主管理字段后再解析
	file := map[string]any{}
	_ = json.Unmarshal(auth.StorageJSON, &file)
	file["note"] = "工作账号"
	file["priority"] = 2
	raw, _ := json.Marshal(file)
	parsed := parseAuth(pluginapi.AuthParseRequest{Provider: "autoclaw", FileName: auth.FileName, RawJSON: raw})
	if !parsed.Handled {
		t.Fatal("parseAuth should handle the file")
	}
	if parsed.Auth.Metadata["note"] != "工作账号" {
		t.Fatalf("host metadata not preserved: %+v", parsed.Auth.Metadata)
	}
	if _, leaked := parsed.Auth.Metadata["access"]; leaked {
		t.Fatal("credential fields must not leak into metadata")
	}
	if got := parsed.Auth.Label; got != "小明" {
		t.Fatalf("unexpected parsed label %q", got)
	}
}

func TestBuildFlowSummary(t *testing.T) {
	sender := &fakeSender{handler: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		switch {
		case strings.Contains(req.URL, walletsPath):
			return jsonResp(200, `{"code":0,"data":{"total_balance":1280.5,"wallets":[{"display_name":"积分","balance":1000},{"display_name":"体验金","balance":280.5},{"display_name":"隐藏","balance":9,"display":false}]}}`), nil
		case strings.HasSuffix(req.URL, checkinCardPth):
			return jsonResp(200, `{"code":0,"data":{"biz_date":"2026-12-25","claim_status":"unclaimed","card_visible":true,"daily":{"amount":20,"streak":{"current_streak_days":5}}}}`), nil
		}
		return jsonResp(404, `{}`), nil
	}}
	c := credential{Type: credentialProvider, OAuthProvider: siteCN, Access: "tok", UID: "u1", Name: "演示账号", Phone: "13800138000", Source: "sms"}
	summary := buildFlowSummary(sender, authFor(c))
	if summary == nil {
		t.Fatal("summary is nil")
	}
	if summary.Label != "演示账号" || summary.SiteName != "AutoClaw 国内版" || summary.Source != "sms" {
		t.Fatalf("unexpected identity: %+v", summary)
	}
	if summary.Balance == nil || *summary.Balance != 1280.5 {
		t.Fatalf("unexpected balance: %+v", summary.Balance)
	}
	if len(summary.Wallets) != 2 || summary.Wallets[1].Name != "体验金" {
		t.Fatalf("hidden wallet should be skipped: %+v", summary.Wallets)
	}
	if summary.Checkin["status"] != "unclaimed" || summary.Checkin["amount"] != 20.0 || summary.Checkin["streak"] != 5 {
		t.Fatalf("unexpected checkin: %+v", summary.Checkin)
	}

	denied := &fakeSender{handler: func(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return jsonResp(200, `{"code":410000,"msg":"用户未登录，请重新登录"}`), nil
	}}
	failed := buildFlowSummary(denied, authFor(c))
	if failed == nil || failed.Balance != nil || !strings.Contains(failed.QuotaError, "410000") {
		t.Fatalf("expected quota error summary, got %+v", failed)
	}
}

func TestRenderAuthPages(t *testing.T) {
	for _, site := range []string{siteOverseas, siteCN} {
		page := renderAuthPage(site, "flow123", "key456")
		for _, want := range []string{"flow123", "key456", "data:image/svg+xml;base64,", "renderSummary", "prefers-color-scheme"} {
			if !strings.Contains(page, want) {
				t.Fatalf("%s page missing %q", site, want)
			}
		}
		for _, left := range []string{"__STATE__", "__KEY__", "__CSS__", "__SUMMARY_JS__", "__STATUS__", "__LOGO__"} {
			if strings.Contains(page, left) {
				t.Fatalf("%s page left placeholder %q", site, left)
			}
		}
	}
	if isCN(siteCN) == false || !strings.Contains(renderAuthPage(siteCN, "a", "b"), "手机验证码登录") {
		t.Fatal("cn page should be the sms variant")
	}
	if !strings.Contains(renderAuthPage(siteOverseas, "a", "b"), "网页授权登录") {
		t.Fatal("overseas page should be the web oauth variant")
	}
}

func TestPollLoginKeepsRetryableErrorPending(t *testing.T) {
	f := &loginFlow{ID: "retry-flow", Key: "k", Site: siteOverseas, Expires: time.Now().Add(time.Minute), Status: "pending", Step: "oauth", Error: "获取授权页失败: 当前版本已停止服务"}
	putFlow(f)
	defer deleteFlow(f.ID)
	resp, err := pollLogin(pluginapi.AuthLoginPollRequest{Provider: siteOverseas, State: f.ID}, &fakeSender{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != pluginapi.AuthLoginStatusPending || !strings.Contains(resp.Message, "已停止服务") {
		t.Fatalf("retryable error should stay pending, got %+v", resp)
	}
	f.mu.Lock()
	f.Fatal = true
	f.mu.Unlock()
	resp, err = pollLogin(pluginapi.AuthLoginPollRequest{Provider: siteOverseas, State: f.ID}, &fakeSender{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != pluginapi.AuthLoginStatusError {
		t.Fatalf("fatal error should end the session, got %+v", resp)
	}
}
