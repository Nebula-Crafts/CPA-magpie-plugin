package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type walletRoute struct {
	Host   string
	Home   bool
	SignIn bool
	Header func(token string) http.Header
}

// walletRoutes 是读积分（钱包）要问的 host 顺序，按 Magpie 的规则区分官方网关与旧业务 host。
func walletRoutes(site string) []walletRoute {
	official := func(host string, signIn bool) walletRoute {
		cn := isCN(site)
		return walletRoute{Host: host, Home: true, SignIn: signIn, Header: func(t string) http.Header { return checkinHeaders(t, cn) }}
	}
	legacy := func(host string, home bool) walletRoute {
		return walletRoute{Host: host, Home: home, SignIn: home, Header: func(t string) http.Header { return bizHeaders(t) }}
	}
	if isCN(site) {
		return []walletRoute{official(managedHost, true), legacy(cnHost, true), legacy(globalHost, false)}
	}
	return []walletRoute{legacy(globalHost, true), official(zaiHost, false), legacy(cnHost, false)}
}

func numericValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case string:
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(n), "%g", &f); err == nil && strings.TrimSpace(n) != "" {
			return f, true
		}
	}
	return 0, false
}

type walletEntry struct {
	DisplayName      string  `json:"display_name"`
	PublicWalletType string  `json:"public_wallet_type"`
	Balance          float64 `json:"balance"`
	Display          *bool   `json:"display"`
}

type walletsData struct {
	TotalBalance *float64      `json:"-"`
	Wallets      []walletEntry `json:"wallets"`
}

type walletTry struct {
	Route         walletRoute
	Why           string
	Said          string
	Refused       bool
	Gone          bool
	Status        int
	Code          string
	DataReturned  bool
}

type walletReadResult struct {
	Data         json.RawMessage
	DataReturned bool
	Refused      bool
	Gone         bool
	Status  int
	Code    string
	Said    string
	Why     string
}

func walletRead(sender httpSender, route walletRoute, path, token string) (walletReadResult, error) {
	r := walletReadResult{}
	resp, err := sender.Do(pluginapi.HTTPRequest{Method: http.MethodGet, URL: route.Host + path, Headers: route.Header(token)})
	if err != nil {
		r.Why = "连不上（" + err.Error() + "）"
		return r, nil
	}
	r.Status = resp.StatusCode
	code, msg := saidOf(resp.Body)
	r.Code = code
	r.Said = msg
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		if banned := bannedSaid(resp.Body); banned != "" {
			return r, &keptError{message: "AutoClaw: " + banned, status: http.StatusForbidden}
		}
		r.Refused = true
		return r, nil
	}
	if code == strconvItoa(signedOutCode) {
		r.Refused = true
		return r, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		r.Gone = true
		return r, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return r, nil
	}
	var payload struct {
		Code json.RawMessage `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(resp.Body, &payload) != nil {
		r.Why = "不是 JSON"
		return r, nil
	}
	if code != "" && code != "0" {
		return r, nil
	}
	if len(payload.Data) == 0 || string(payload.Data) == "null" {
		r.Said = "code 0 但没有 data"
		return r, nil
	}
	r.Data = payload.Data
	r.DataReturned = true
	return r, nil
}

func strconvItoa(n int) string {
	return fmt.Sprintf("%d", n)
}

// fetchWallets 按 host 顺序读钱包余额：先 v2 wallets，没有 total_balance 时回退 v1。
func fetchWallets(sender httpSender, token string, routes []walletRoute) (*walletsData, []walletTry) {
	var tries []walletTry
	for _, route := range routes {
		v2, err := walletRead(sender, route, walletsPath, token)
		if err != nil {
			var kept *keptError
			if errors.As(err, &kept) {
				tries = append(tries, walletTry{Route: route, Said: kept.message, Status: http.StatusForbidden})
				return nil, tries
			}
		}
		if v2.DataReturned {
			var raw map[string]any
			if json.Unmarshal(v2.Data, &raw) == nil {
				if tv, ok := numericValue(raw["total_balance"]); ok {
					d := walletsData{TotalBalance: &tv}
					if wraw, err := json.Marshal(raw["wallets"]); err == nil {
						_ = json.Unmarshal(wraw, &d.Wallets)
					}
					return &d, tries
				}
			}
		}
		if v2.Refused || v2.Why != "" {
			tries = append(tries, walletTry{Route: route, Refused: v2.Refused, Why: v2.Why, Status: v2.Status, Code: v2.Code, Said: v2.Said})
			continue
		}
		v1, _ := walletRead(sender, route, walletsV1Path, token)
		if v1.DataReturned {
			var raw map[string]any
			if json.Unmarshal(v1.Data, &raw) == nil {
				if tv, ok := numericValue(raw["total_balance"]); ok {
					out := &walletsData{TotalBalance: &tv}
					if v2.DataReturned {
						var d2 walletsData
						if json.Unmarshal(v2.Data, &d2) == nil {
							out.Wallets = d2.Wallets
						}
					}
					return out, tries
				}
			}
		}
		if v2.DataReturned {
			tries = append(tries, walletTry{Route: route, Status: http.StatusOK, Code: "0", Said: "回复里没有积分余额（total_balance）"})
		} else {
			tries = append(tries, walletTry{Route: route, Refused: v2.Refused, Gone: v2.Gone, Status: v2.Status, Code: v2.Code, Said: v2.Said, Why: v2.Why})
		}
	}
	return nil, tries
}

func walletTrySaid(t walletTry) string {
	host := strings.TrimPrefix(strings.TrimPrefix(t.Route.Host, "https://"), "http://")
	if t.Why != "" {
		return host + " " + t.Why
	}
	words := ""
	if t.Said != "" {
		words = "：" + t.Said
	}
	if t.Refused {
		if t.Code == strconvItoa(signedOutCode) {
			return fmt.Sprintf("%s 不认这个登录（code %d）", host, signedOutCode)
		}
		return fmt.Sprintf("%s 不认这个登录（HTTP %d）", host, t.Status)
	}
	if t.Gone {
		return fmt.Sprintf("%s HTTP 404（没有这条路由）%s", host, words)
	}
	if t.Code != "" && t.Code != "0" && t.Status == http.StatusOK {
		return fmt.Sprintf("%s code %s%s", host, t.Code, words)
	}
	return fmt.Sprintf("%s HTTP %d%s", host, t.Status, words)
}

func walletsError(tries []walletTry) string {
	var home []walletTry
	for _, t := range tries {
		if t.Route.Home {
			home = append(home, t)
		}
	}
	for _, t := range home {
		if t.Refused && t.Route.SignIn {
			what := fmt.Sprintf("HTTP %d", t.Status)
			if t.Code == strconvItoa(signedOutCode) {
				what = fmt.Sprintf("%d", signedOutCode)
				if t.Said != "" {
					what += "「" + t.Said + "」"
				}
			}
			return fmt.Sprintf("积分接口拒绝了当前登录（%s），请重新登录该账号", what)
		}
	}
	scope := home
	if len(scope) == 0 {
		scope = tries
	}
	var parts []string
	for _, t := range scope {
		parts = append(parts, walletTrySaid(t))
	}
	said := strings.Join(parts, "；")
	if said == "" {
		said = "没有可问的 host"
	}
	msg := fmt.Sprintf("积分读不到（%s），不是余额为 0", said)
	if len(msg) > 600 {
		msg = msg[:600] + "…"
	}
	return msg
}

// signInHolds 用钱包路由确认登录是否仍然有效：true 有效，false 全部拒绝，nil 未知。
func signInHolds(sender httpSender, token string, routes []walletRoute) *bool {
	refused := 0
	for _, route := range routes {
		r, err := walletRead(sender, route, walletsPath, token)
		if err != nil {
			continue
		}
		if r.Refused {
			refused++
			continue
		}
		if r.Gone {
			continue
		}
		if r.DataReturned {
			return boolPtr(true)
		}
	}
	if refused == len(routes) {
		return boolPtr(false)
	}
	return nil
}

func boolPtr(v bool) *bool { return &v }

// ---- 每日签到（2.6 连续签到卡片） ----

type checkinResult struct {
	Outcome string   `json:"outcome"`
	Credit  *float64 `json:"credit,omitempty"`
	Streak  *int     `json:"streak,omitempty"`
	Message string   `json:"message,omitempty"`
}

type checkinCallResult struct {
	Env         map[string]any
	Status      int
	Raw         []byte
	Unreachable bool
}

func checkinHosts(site string) []string {
	if isCN(site) {
		return []string{managedHost, cnHost}
	}
	return []string{globalHost}
}

func checkinCall(sender httpSender, hosts []string, path, method string, headersFn func() http.Header, body []byte) checkinCallResult {
	last := checkinCallResult{}
	for _, host := range hosts {
		req := pluginapi.HTTPRequest{Method: method, URL: host + path, Headers: headersFn(), Body: body}
		resp, err := sender.Do(req)
		if err != nil {
			continue
		}
		last.Status = resp.StatusCode
		last.Raw = resp.Body
		if resp.StatusCode >= 500 {
			continue
		}
		var env map[string]any
		if json.Unmarshal(resp.Body, &env) != nil || env == nil {
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				continue
			}
			return checkinCallResult{Status: resp.StatusCode, Raw: resp.Body}
		}
		if _, ok := env["code"].(float64); !ok {
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return checkinCallResult{Status: resp.StatusCode, Raw: resp.Body}
			}
			continue
		}
		return checkinCallResult{Env: env, Status: resp.StatusCode, Raw: resp.Body}
	}
	last.Unreachable = true
	return last
}

func envCode(env map[string]any) string {
	if env == nil {
		return ""
	}
	if n, ok := env["code"].(float64); ok {
		return fmt.Sprintf("%.0f", n)
	}
	if s, ok := env["code"].(string); ok {
		return s
	}
	return ""
}

func envMsg(env map[string]any) string {
	if env == nil {
		return ""
	}
	if s, ok := env["message"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	if s, ok := env["msg"].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func envData(env map[string]any) map[string]any {
	if env == nil {
		return nil
	}
	d, _ := env["data"].(map[string]any)
	return d
}

func optNumber(v any) *float64 {
	f, ok := v.(float64)
	if !ok || f < 0 {
		return nil
	}
	return &f
}

func cardStreak(streak map[string]any) *int {
	if streak == nil {
		return nil
	}
	if f, ok := streak["current_streak_days"].(float64); ok && f >= 0 {
		n := int(f)
		if n > 0 {
			return &n
		}
	}
	return nil
}

// readCheckinCard 只读连续签到卡片，供额度页展示今日签到状态。
func readCheckinCard(sender httpSender, token, site string) (map[string]any, error) {
	cn := isCN(site)
	r := checkinCall(sender, checkinHosts(site), checkinCardPth, http.MethodGet, func() http.Header {
		return checkinHeaders(token, cn)
	}, nil)
	if r.Env == nil || envCode(r.Env) != "0" {
		return nil, errors.New("签到卡片不可用")
	}
	card := envData(r.Env)
	if card == nil {
		return nil, errors.New("签到卡片不可用")
	}
	if _, ok := card["biz_date"].(string); !ok {
		return nil, errors.New("签到卡片无法解析")
	}
	return card, nil
}

// claimCheckin 读卡片并在未领时领取连续签到奖励。
func claimCheckin(sender httpSender, token, site string) checkinResult {
	cn := isCN(site)
	hosts := checkinHosts(site)
	read := checkinCall(sender, hosts, checkinCardPth, http.MethodGet, func() http.Header { return checkinHeaders(token, cn) }, nil)
	if read.Unreachable {
		return checkinResult{Outcome: "failed", Message: "连续签到卡片无响应"}
	}
	if read.Env == nil {
		return checkinResult{Outcome: "failed", Message: "连续签到卡片无法解析"}
	}
	if code := envCode(read.Env); code != "0" {
		return cardRefusal(code, envMsg(read.Env), "卡片读取")
	}
	card := envData(read.Env)
	bizDate, _ := card["biz_date"].(string)
	if card == nil || bizDate == "" {
		return checkinResult{Outcome: "failed", Message: "连续签到卡片无法解析"}
	}
	daily, _ := card["daily"].(map[string]any)
	streakBefore, _ := daily["streak"].(map[string]any)
	if card["claim_status"] == "claimed" {
		return checkinResult{Outcome: "done", Credit: optNumber(card["claimed_amount"]), Streak: cardStreak(streakBefore)}
	}
	if card["card_visible"] != true {
		return checkinResult{Outcome: "inactive"}
	}
	if card["claim_status"] == "processing" {
		return checkinResult{Outcome: "failed", Message: "连续签到奖励发放中，稍后再查"}
	}
	body, _ := json.Marshal(map[string]any{"client_request_id": randomUUID()})
	claimed := checkinCall(sender, hosts, checkinClaim, http.MethodPost, func() http.Header {
		h := checkinHeaders(token, cn)
		h.Set("Content-Type", "application/json")
		return h
	}, body)
	if claimed.Unreachable {
		return checkinResult{Outcome: "failed", Message: "连续签到领取无响应"}
	}
	if claimed.Env == nil {
		return checkinResult{Outcome: "failed", Message: "连续签到领取结果无法解析"}
	}
	if code := envCode(claimed.Env); code != "0" {
		r := cardRefusal(code, envMsg(claimed.Env), "领取")
		if r.Outcome != "done" {
			return r
		}
		again := checkinCall(sender, hosts, checkinCardPth, http.MethodGet, func() http.Header { return checkinHeaders(token, cn) }, nil)
		if again.Env != nil && envCode(again.Env) == "0" {
			if now := envData(again.Env); now != nil {
				r.Credit = optNumber(now["claimed_amount"])
				if nd, ok := now["daily"].(map[string]any); ok {
					if ns, ok := nd["streak"].(map[string]any); ok && cardStreak(ns) != nil {
						r.Streak = cardStreak(ns)
					}
				}
			}
		}
		if r.Streak == nil {
			r.Streak = cardStreak(streakBefore)
		}
		return r
	}
	d := envData(claimed.Env)
	if d == nil {
		d = map[string]any{}
	}
	items, _ := d["items"].([]any)
	amount := optNumber(d["claimed_amount"])
	streak := cardStreakFromAny(d["streak"])
	if streak == nil {
		if daily != nil {
			if f, ok := daily["projected_current_streak_days"].(float64); ok && f > 0 {
				n := int(f)
				streak = &n
			}
		}
	}
	if streak == nil {
		streak = cardStreak(streakBefore)
	}
	if d["result"] == "partial_success" {
		msg := "连续签到部分到账"
		if amount != nil {
			msg += fmt.Sprintf(" +%s", formatAmount(*amount))
		}
		msg += "，其余稍后重试"
		return checkinResult{Outcome: "failed", Credit: amount, Streak: streak, Message: msg}
	}
	if d["result"] != "success" {
		res := "无结果"
		if s, ok := d["result"].(string); ok && s != "" {
			res = s
		}
		return checkinResult{Outcome: "failed", Message: fmt.Sprintf("连续签到领取失败（%s）", res)}
	}
	allReplayed := len(items) > 0
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok || item["replayed"] != true {
			allReplayed = false
			break
		}
	}
	if allReplayed {
		return checkinResult{Outcome: "done", Credit: amount, Streak: streak}
	}
	return checkinResult{Outcome: "claimed", Credit: amount, Streak: streak}
}

func cardStreakFromAny(v any) *int {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	return cardStreak(m)
}

func cardRefusal(code, message, what string) checkinResult {
	switch code {
	case "650301":
		msg := "连续签到不可领"
		if message != "" {
			msg += "（" + message + "）"
		}
		return checkinResult{Outcome: "ineligible", Message: msg}
	case "650304":
		return checkinResult{Outcome: "done"}
	default:
		if message == "" {
			message = "未知错误"
		}
		return checkinResult{Outcome: "failed", Message: fmt.Sprintf("连续签到%s失败：%s（%s）", what, message, code)}
	}
}

func formatAmount(v float64) string {
	var text string
	if v == float64(int64(v)) {
		text = fmt.Sprintf("%.0f", v)
	} else {
		text = fmt.Sprintf("%.1f", v)
	}
	whole, fraction, hasFraction := strings.Cut(text, ".")
	var b strings.Builder
	for i := 0; i < len(whole); i++ {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(whole[i])
	}
	if hasFraction {
		b.WriteByte('.')
		b.WriteString(fraction)
	}
	return b.String()
}

// ---- QuotaProvider ----

func quotaDescription() pluginapi.QuotaDescribeResponse {
	return pluginapi.QuotaDescribeResponse{SupportedProviders: []string{credentialProvider}, DisplayName: "AutoClaw", SupportsReset: false}
}

func quotaReset() pluginapi.QuotaResetResponse {
	return pluginapi.QuotaResetResponse{Success: false, Message: "AutoClaw 积分不支持重置；每日签到请在插件页面领取"}
}

func quotaFetch(req pluginapi.QuotaFetchRequest, sender httpSender) (pluginapi.QuotaFetchResponse, error) {
	out := pluginapi.QuotaFetchResponse{}
	c, err := readCredential(req.StorageJSON)
	if err != nil {
		return out, pluginabiError("invalid_auth", "invalid AutoClaw credential", http.StatusUnauthorized)
	}
	site := c.site()
	routes := walletRoutes(site)
	data, tries := fetchWallets(sender, c.Access, routes)
	if data == nil || data.TotalBalance == nil {
		return out, pluginabiError("usage_error", walletsError(tries), http.StatusBadGateway)
	}
	total := *data.TotalBalance
	out.Subscription = &pluginapi.QuotaSubscription{Plan: displayName(site), TierName: "积分"}
	out.Summary = append(out.Summary, pluginapi.QuotaMetric{Key: "balance", Label: "积分余额", Value: total, Unit: "积分", Format: "number"})
	shown := 0
	for _, w := range data.Wallets {
		if shown >= 6 {
			break
		}
		if w.Display != nil && !*w.Display {
			continue
		}
		if w.Balance <= 0 {
			continue
		}
		name := firstNonEmpty(w.DisplayName, w.PublicWalletType, "积分")
		out.Summary = append(out.Summary, pluginapi.QuotaMetric{
			Key:    fmt.Sprintf("wallet_%d", shown),
			Label:  name,
			Value:  w.Balance,
			Unit:   "积分",
			Format: "number",
		})
		shown++
	}
	if card, err := readCheckinCard(sender, c.Access, site); err == nil {
		fraction := 0.0
		desc := "今日未签"
		if card["claim_status"] == "claimed" {
			fraction = 1
			desc = "今日已签 ✓"
			if amt := optNumber(card["claimed_amount"]); amt != nil && *amt > 0 {
				desc += " +" + formatAmount(*amt)
			}
		} else if card["card_visible"] != true {
			fraction = 0.5
			desc = "签到卡片未对该账号展示"
		} else if daily, ok := card["daily"].(map[string]any); ok {
			if amt := optNumber(daily["amount"]); amt != nil && *amt > 0 {
				desc += "（+" + formatAmount(*amt) + "）"
			}
		}
		out.Groups = append(out.Groups, pluginapi.QuotaGroup{
			DisplayName: "每日签到",
			Buckets: []pluginapi.QuotaBucket{{
				Window:            "每日签到",
				RemainingFraction: fraction,
				ResetTime:         time.Now().Add(time.Hour * 24).Format(time.RFC3339),
				Description:       desc,
			}},
		})
	}
	return out, nil
}
