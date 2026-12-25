package main

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// 上游协议常量，取自 Magpie 插件 @magpie-community/opencode-autoclaw-auth 0.2.47。
const (
	pluginStoreID      = "magpie-autoclaw"
	credentialProvider = "autoclaw"

	siteOverseas = "autoclaw"
	siteCN       = "autoclaw-cn"

	appID     = "100003"
	appKey    = "38d2391985e2369a5fb8227d8e6cd5e5"
	product   = "autoclaw"
	channel   = "AutoClaw4"
	clientVer = "1.18.1"

	cnChannel   = "AutoClaw26"
	cnClientVer = "2.1.0"

	officialChannel  = "official"
	officialClientV  = "2.0.3"
	officialLang     = "en"
	openaiSDKVersion = "6.26.0"
	officialNodeVer  = "v24.18.0"

	globalHost  = "https://autoglm-api.autoglm.ai"
	cnHost      = "https://autoglm-api.zhipuai.cn"
	managedHost = "https://autoglm-acceleration-api.zhipuai.cn"
	zaiHost     = "https://autoglm-api.z.ai"

	chatPath       = "/autoclaw-proxy/proxy/autoclaw/v1/chat/completions"
	cnChatPath     = "/autoclaw-proxy/proxy/autoclaw/chat/completions"
	catalogPath    = "/autoclaw-proxy/proxy/autoclaw-model-config"
	walletsPath    = "/agent-assetmgr/api/v2/wallets?biz_app_id=" + product
	walletsV1Path  = "/agent-assetmgr/api/v1/wallet-instances?wallet_type=all&wallet_scope=all"
	campaignPath   = "/agent-assetmgr/api/v1/ledgers_std?biz_app_id=" + product + "&page_size=200&wallet_scope=campaign"
	expiringPath   = "/agent-assetmgr/api/v1/points/expiring-instances"
	checkinCardPth = "/asset-operation/api/v1/checkin/card"
	checkinClaim   = "/asset-operation/api/v1/checkin/claim"

	officialSystemPrompt = "You are AutoClaw. Answer the user directly and concisely."

	oauthExpirySkewMs = 10 * 60 * 1000
	fallbackExpiresS  = 5 * 3600

	checkinCNVer     = "2.6.0"
	checkinGlobalVer = "2.6.1"
	checkinChrome    = "152.0.7977.130"
	checkinElectron  = "44.7.0"

	signedOutCode = 410000
)

func normSite(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case siteCN, "autoclaw_cn", "autoclawcn", "cn":
		return siteCN
	default:
		return siteOverseas
	}
}

func isCN(site string) bool { return normSite(site) == siteCN }

func displayName(site string) string {
	if isCN(site) {
		return "AutoClaw 国内版"
	}
	return "AutoClaw 国际版"
}

// platformName 对应 Node 的 process.platform；platformArch 对应 process.arch。
func platformName() string {
	switch runtime.GOOS {
	case "darwin":
		return "darwin"
	case "windows":
		return "win32"
	default:
		return runtime.GOOS
	}
}

func platformArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "arm64"
	case "386":
		return "ia32"
	default:
		return runtime.GOARCH
	}
}

func platformTm() string {
	switch runtime.GOOS {
	case "darwin":
		return "mac"
	case "windows":
		return "win"
	default:
		return runtime.GOOS
	}
}

func stainlessOS() string {
	switch runtime.GOOS {
	case "darwin":
		return "MacOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	default:
		return "Other:" + runtime.GOOS
	}
}

func userAgent() string {
	return fmt.Sprintf("AutoClaw/%s (%s-%s)", clientVer, platformName(), platformArch())
}

func cnUserAgent() string {
	return fmt.Sprintf("AutoClaw/%s (%s-%s)", cnClientVer, platformName(), platformArch())
}

func zworkUserAgent(version string) string {
	osPart := "X11; Linux x86_64"
	switch runtime.GOOS {
	case "darwin":
		osPart = "Macintosh; Intel Mac OS X 10_15_7"
	case "windows":
		osPart = "Windows NT 10.0; Win64; x64"
	}
	return fmt.Sprintf("Mozilla/5.0 (%s) AppleWebKit/537.36 (KHTML, like Gecko) zwork/%s Chrome/%s Electron/%s Safari/537.36",
		osPart, version, checkinChrome, checkinElectron)
}

func md5Hex(input string) string {
	sum := md5.Sum([]byte(input))
	return hex.EncodeToString(sum[:])
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func randomHex(n int) string {
	return hex.EncodeToString(randomBytes(n))
}

func randomUUID() string {
	b := randomBytes(16)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// bareToken 剥掉 token 上误带的 "Bearer " 前缀。
func bareToken(v string) string {
	t := strings.TrimSpace(v)
	for strings.HasPrefix(strings.ToLower(t), "bearer ") && len(t) >= 7 {
		t = strings.TrimSpace(t[7:])
	}
	return t
}

func nonEmptyString(v any) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return ""
}

func authSign(ts string) string {
	return md5Hex(appID + "&" + ts + "&" + appKey)
}

// bizHeaders 是业务接口（登录、钱包、刷新）的请求头。
func bizHeaders(accessToken string) http.Header {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "*/*")
	h.Set("User-Agent", userAgent())
	h.Set("X-Version", clientVer)
	h.Set("X-Tm", platformTm())
	h.Set("X-Product", product)
	h.Set("X-Auth-Appid", appID)
	h.Set("X-Auth-TimeStamp", ts)
	h.Set("X-Auth-Sign", authSign(ts))
	h.Set("X-Trace-Id", randomHex(16))
	h.Set("X-Lang", "zh-CN")
	h.Set("X-Channel", channel)
	h.Set("Origin", "http://localhost:18432")
	h.Set("Referer", "http://localhost:18432/")
	if accessToken != "" {
		h.Set("Authorization", "Bearer "+bareToken(accessToken))
	}
	return h
}

// catalogHeaders 是读取模型目录的请求头（官方客户端 managed gateway 的 GET 头）。
func catalogHeaders(accessToken, site string) http.Header {
	cn := isCN(site)
	h := bizHeaders(accessToken)
	h.Del("Content-Type")
	h.Del("Origin")
	h.Del("Referer")
	h.Set("Accept", "*/*")
	if cn {
		h.Set("X-Version", cnClientVer)
		h.Set("X-Channel", cnChannel)
		h.Set("X-Lang", "zh-CN")
		h.Set("User-Agent", cnUserAgent())
	} else {
		h.Set("X-Version", officialClientV)
		h.Set("X-Channel", officialChannel)
		h.Set("X-Lang", officialLang)
		h.Del("User-Agent")
	}
	return h
}

// checkinHeaders 是 2.6 客户端对 identity_gateway（签到卡片、钱包）的请求头。
func checkinHeaders(accessToken string, cn bool) http.Header {
	version := checkinGlobalVer
	if cn {
		version = checkinCNVer
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	h := http.Header{}
	h.Set("Accept", "application/json")
	h.Set("User-Agent", zworkUserAgent(version))
	h.Set("X-Version", version)
	h.Set("X-Tm", platformTm())
	h.Set("X-Product", product)
	h.Set("X-Auth-Appid", appID)
	h.Set("X-Auth-TimeStamp", ts)
	h.Set("X-Auth-Sign", authSign(ts))
	h.Set("X-Lang", "zh-CN")
	h.Set("X-Channel", officialChannel)
	h.Set("X-Request-ID", randomUUID())
	h.Set("x-trace-id", randomUUID())
	if accessToken != "" {
		h.Set("Authorization", "Bearer "+bareToken(accessToken))
	}
	return h
}

// managedHeaders 是国内托管网关（积分通道）对话请求头。
func managedHeaders(token, model string) http.Header {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	rid := randomHex(16)
	h := bizHeaders("")
	h.Set("Accept", "application/json")
	h.Set("User-Agent", cnUserAgent())
	h.Set("X-Channel", cnChannel)
	h.Set("X-Version", cnClientVer)
	h.Set("X-Trace-Id", rid)
	h.Set("X-Request-Id", rid)
	h.Set("X-Request-Model", model)
	h.Set("X-Client-Type", "pc")
	h.Set("x_trace_id", "autoclaw-desktop")
	h.Set("X-Agent-Id", "main")
	h.Set("X-Auth-TimeStamp", ts)
	h.Set("X-Auth-Sign", authSign(ts))
	h.Set("X-Authorization", "Bearer "+bareToken(token))
	h.Del("Authorization")
	return h
}

// officialChatHeaders 复刻海外官方 2.0.3 桌面客户端的对话指纹。
func officialChatHeaders(accessToken, model, sessionID string) http.Header {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	rid := randomUUID()
	h := http.Header{}
	h.Set("Accept", "application/json")
	h.Set("Content-Type", "application/json")
	h.Set("User-Agent", "OpenAI/JS "+openaiSDKVersion)
	h.Set("X-Stainless-Retry-Count", "0")
	h.Set("X-Stainless-Timeout", "600")
	h.Set("X-Stainless-Lang", "js")
	h.Set("X-Stainless-Package-Version", openaiSDKVersion)
	h.Set("X-Stainless-OS", stainlessOS())
	h.Set("X-Stainless-Arch", platformArch())
	h.Set("X-Stainless-Runtime", "node")
	h.Set("X-Stainless-Runtime-Version", officialNodeVer)
	h.Set("X-Version", officialClientV)
	if runtime.GOOS != "linux" {
		h.Set("X-Tm", platformTm())
	}
	h.Set("X-Product", product)
	h.Set("X-Auth-Appid", appID)
	h.Set("X-Auth-TimeStamp", ts)
	h.Set("X-Auth-Sign", authSign(ts))
	h.Set("X-Lang", officialLang)
	h.Set("X-Channel", officialChannel)
	h.Set("X-Trace-Id", rid)
	h.Set("X-Request-Id", rid)
	if model != "" {
		h.Set("X-Request-Model", model)
	}
	h.Set("X-Client-Type", "pc")
	h.Set("x_trace_id", "autoclaw-desktop")
	h.Set("X-Session-Id", sessionID)
	h.Set("X-Authorization", "Bearer "+bareToken(accessToken))
	return h
}

// jwtClaim 读取 JWT payload 字段（不校验签名）。
func jwtClaim(token, key string) string {
	raw := bareToken(token)
	parts := strings.Split(raw, ".")
	if len(parts) < 2 {
		return ""
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return ""
		}
	}
	var claims map[string]any
	if json.Unmarshal(decoded, &claims) != nil {
		return ""
	}
	switch v := claims[key].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatInt(int64(v), 10)
	}
	return ""
}

// jwtExpiresAtMs 返回 access token 的 exp（毫秒），无则 0。
func jwtExpiresAtMs(token string) int64 {
	raw := bareToken(token)
	parts := strings.Split(raw, ".")
	if len(parts) < 2 {
		return 0
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return 0
		}
	}
	var claims struct {
		Exp float64 `json:"exp"`
	}
	if json.Unmarshal(decoded, &claims) != nil || claims.Exp <= 0 {
		return 0
	}
	return int64(claims.Exp) * 1000
}

func sha256Hex(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}
