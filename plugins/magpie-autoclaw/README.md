# magpie-autoclaw

从 Magpie 插件 `@magpie-community/opencode-autoclaw-auth`（0.2.47）移植的 **AutoClaw（智谱）** 原生 CPA 插件：把 TS/Bun 的登录、指纹请求与额度逻辑重写为 Go 动态库，页面按 Oh-My-CPA（OMC）控制台风格实现。

- 插件 ID：`magpie-autoclaw`；凭据 provider 键：`autoclaw`（`identifiers`: `autoclaw`（国际版）/ `autoclaw-cn`（国内版））
- 依赖：`github.com/router-for-me/CLIProxyAPI/v8 v8.1.37`（ABI 1，`schema_version = 16`）
- 版本：0.1.1（0.1.0 首发；0.1.1 重做登录引导页：OMC 风格明暗主题、分步卡片、错误可重试，登录成功后展示账号、积分与每日签到数据）

## 能力

| 能力 | 说明 |
| --- | --- |
| `auth_provider` | 登录入口 `autoclaw`（国际版网页 OAuth：Google / z.ai）与 `autoclaw-cn`（国内版手机短信验证码）。`auth.parse` 把已有 auth 文件识别为 `autoclaw` |
| `model_provider` | 静态种子模型表 + 按凭据拉取上游模型目录（`/autoclaw-proxy/proxy/autoclaw-model-config`，过滤 `anthropic-messages`、按 `gates` 剔除不可用项；失败回退静态表） |
| `executor` | `executor_model_scope: "oauth"`，输入输出均为 `openai`；复刻官方客户端指纹头、请求体整形与非流式/流式两种执行路径 |
| `quota_provider` | 读取积分余额（`v2/wallets`，缺 `total_balance` 时回退 `v1/wallet-instances`）与每日签到卡片，不提供重置（`SupportsReset: false`） |
| `management_api` | 1 个 OMC 页面（菜单名 `AutoClaw`）+ 6 条插件自有管理路由 |

配置项（写在 CPA 的 `plugins.configs.magpie-autoclaw` 下）：

| 字段 | 类型 | 默认 | 说明 |
| --- | --- | --- | --- |
| `default_site` | enum | `autoclaw` | 登录请求未指明站点时的默认入口：`autoclaw`（国际版）或 `autoclaw-cn`（国内版） |
| `max_concurrency` | integer | `3` | 同一凭据的并发请求上限（1–100） |

## 登录

1. **国际版网页 OAuth**（`autoclaw`）：在 Oh-My-CPA 的「OAuth 管理 → OAuth 登录」抽屉里选择 **AutoClaw 国际版**，点击「开始 AutoClaw 国际版 登录」，CPA 会调 `/v8/management/oauth/auth-url?provider=autoclaw`，`auth.login.start` 返回插件本地引导页地址 `http://127.0.0.1:<port>/?state=<flow>&k=<key>`。本地引导页服务器默认监听 `127.0.0.1:18432`（被占用时顺延到 `19654 / 19723 / 53699`），页面内选择 Google 或 z.ai、完成滑块验证后点「继续授权」，插件获取上游授权页并在「打开授权页面」里新标签打开；上游回调到 `http://localhost:<port>/auth/callback-<vendor>` 记下 `code/state`，CPA 轮询 `auth.login.poll` 时插件完成 `*-oauth-login` 换取 token 并保存凭据。
   > 与 Magpie 的差异：Magpie 由宿主浏览器直接打开上游授权页；CPA 下引导页由插件自己提供，滑块回执随 `oauth_start` 一并提交，`oauth_url` 失败信息通过 poll 的 message 与引导页错误条回传。
2. **国内版手机短信**（`autoclaw-cn`）：抽屉里选择 **AutoClaw 国内版** 后打开本地引导页（或插件页「添加账号」），输入 11 位手机号 → `POST /userapi/v1/agent-send-code` 发送验证码 → 输入验证码 → `/userapi/v1/agent-login/` 登录；也可直接 `POST /v0/management/plugins/magpie-autoclaw/login/sms/send|verify`。
3. **粘贴 accessToken**：插件页「添加账号 → 粘贴 accessToken」或 `POST /v0/management/plugins/magpie-autoclaw/login/token {token, site}`，先用钱包接口正向校验（`code == 0` 才通过），再读 `/userapi/v1/user-profile` 落盘。

### 本地引导页（`127.0.0.1:<port>`）

引导页按 Oh-My-CPA 的调色板与形状约定实现（9 个核心 token、圆角 6/8/10/12、边缘环 + 浅投影、墨色主按钮，按系统 `prefers-color-scheme` 切换明暗），国际版与国内版各一套：

- **国际版**：步骤 1「选择授权账号」（Google / z.ai 卡片）、步骤 2「完成安全验证」（滑块组件直接绑定「继续授权」，验证通过的回调里提交回执）、步骤 3「在授权页完成登录」（显示授权页 URL 与「打开授权页面」按钮，新标签打开，不冲掉引导页）、状态条（等待 spinner / 红色错误框）。
- **国内版**：步骤 1「输入手机号」（+86 前缀、发送验证码）、步骤 2「输入短信验证码」（重新发送 60 秒倒计时、登录）。
- **登录成功态**：隐藏步骤卡片，显示「登录成功」卡片与账号数据快照——已登录账号（显示名、站点、登录来源、有效期至）、积分余额（总额 + 各钱包明细）、每日签到（今日是否已签、奖励积分、连签天数）；取不到额度时显示原因。快照在宿主回调上下文里读一次（`buildFlowSummary`：`fetchWallets` + `readCheckinCard`），会话完成后保留 30 分钟供页面继续查看。
- **错误可重试**：验证码错误、`oauth_url` 失败等可重试错误不再结束 CPA 会话（poll 继续返回 pending 并在 message 里带回文案），引导页显示错误条并恢复按钮，可直接改输入/重新验证后重试；只有超时与用户取消（`abort`）才以 error 结束。
- 上游授权回调落点（`/auth/callback-<vendor>`）同样是 OMC 风格结果页：成功页提示已收到授权结果、提供「返回登录页查看结果」，失败页提供「返回登录页重试」。

### 登录好的账号在哪里显示

| 位置 | 显示内容 |
| --- | --- |
| Oh-My-CPA「OAuth 管理」页 | 凭证列表按登录入口分组为 **AutoClaw 国际版 / AutoClaw 国内版**（带插件 logo 与账号数），行内显示凭据文件 `autoclaw-<hash12>.json`、额度状态（来自 `quota.fetch`）、启用开关、刷新等操作；「全部账号」里也会汇总 |
| Oh-My-CPA「插件 → AutoClaw」页 | 插件自有管理页：账号表（显示名、站点、状态、来源、有效期）、「详情」显示积分余额/钱包明细/每日签到与连签并可点「领取签到」、下方「添加账号」支持国内手机验证码与粘贴 accessToken |
| CPA 管理端 | `GET /v0/management/auth-files` 里的 `autoclaw-*.json`，或 `GET /v0/management/plugins/magpie-autoclaw/overview` 的 `accounts` 数组 |
| 本地引导页 | 登录成功态直接显示该账号的显示名、站点、有效期、积分余额与签到状态（快照） |

登录态维护：token 过期前 10 分钟刷新（`POST /userapi/v1/refresh`，`code 400002` 时改走 `agent-refresh`，400000 时换 host）；同一 refresh token 的刷新按「单飞 + 60 秒共享结果 + 旋转备忘录（50 条）」去重，RT 只用一次。刷新失败时按上游语义区分：封禁/额度拒绝保留登录并标 403 `keptError`，登录态确已失效才返回 401 让 CPA 判为掉线；401/403 时用钱包路由（`signInHolds`）确认是否仍有效，仍有效则保留登录返回原状态。

## 执行器

- 请求整形：`unflag` 去掉 Magpie 规则表里的身份/风控标记并改写模型名（国内版替换为 GLM 模型名）；消息 `null` 内容改为 `""`、删 `reasoning_content`、`tool_calls.arguments` 非字符串时 JSON 化、空 `tools` 整组删除；海外版在 system 前追加官方前缀并去掉 `max_tokens/max_completion_tokens`。
- 指纹头：海外 `officialChatHeaders` 复刻官方 `2.0.3`（`OpenAI/JS 6.26.0`、`X-Stainless-*`、`X-Channel: official`、`X-Version: 2.0.3`、`X-Auth-Appid/Sign`、`x_trace_id: autoclaw-desktop`、`X-Session-Id`、`X-Authorization` 等），国内用 `managedHeaders`（`AutoClaw26/2.1.0`、`X-Agent-Id: main`），另保留 Magpie 的 `bizHeaders`（1.18.1 / `AutoClaw4` / `X-Auth-Sign`）与 2.6 签到头族（`checkinHeaders`）。
- 站点路由：国内走 `https://autoglm-acceleration-api.zhipuai.cn` + `/autoclaw-proxy/proxy/autoclaw/chat/completions`；海外走 `https://autoglm-api.autoglm.ai` + `/autoclaw-proxy/proxy/autoclaw/v1/chat/completions`，401/403（非额度/封禁）时换备用 host 重试一次。
- 错误语义：`403 + 810000` 或文案含「额度」→ 429 `rate_limit_error` 但保留登录；`410004` 或封禁文案 → 403 `permission_error` 保留登录；`406` → `permission_error` + 拒绝提示；确认掉线 → 401 `authentication_error`。
- 非流式：强制 `stream=false`；若上游仍回 SSE（`data:` 行且非合法 JSON），用 `aggregateSSE` 合并成 `chat.completion`（含 `reasoning_content`、`tool_calls` 分片拼接与 `usage`）。
- 流式：先经 `host.http.do_stream` 确认状态码与 `Content-Type`，非 2xx 或 JSON 响应先整段读完并按错误语义上报（不向客户端发任何帧；401/403 非额度/封禁时同样换备用 host 重试）；确认是 SSE 后起 goroutine 把 chunk 经 `host.stream.emit` 透传，结束调用 `host.stream.close`。
- 并发：按 `auth_index` 的 `sync.Cond` 闸门限制同一凭据同时在途请求数（`max_concurrency`）。
- `executor.count_tokens` 与 `executor.http_request` 返回 `not_supported`（501）。

## 管理路由（`/v0/management/plugins/magpie-autoclaw/...`）

| 方法 | 子路径 | 说明 |
| --- | --- | --- |
| GET | `/overview` | 插件版本、当前配置、已保存的账号列表（`auth_index`、显示名、站点、状态、有效期、来源） |
| GET | `/usage?auth_index=` | 账号积分余额与钱包明细、每日签到卡（是否可领/已领、奖励额、连签天数）、上游错误文案 |
| POST | `/checkin` | 领取每日签到奖励，body `{auth_index}`（`650301` 不可领、`650302` 处理中、`650303` 身份不可用、`650304` 已领） |
| POST | `/login/token` | 粘贴 accessToken 保存，body `{token, site}` |
| POST | `/login/sms/send` | 国内手机号发送验证码，body `{phone}` → `device_id` |
| POST | `/login/sms/verify` | 国内短信登录，body `{phone, code, device_id}` |

> `quota` 子路径被 CPA 核心保留（注册时会被跳过），所以额度路由命名为 `/usage`。

页面资源：`/v0/resource/plugins/magpie-autoclaw/index.html`（菜单 `AutoClaw`）、`logo.svg`、`omc.json`。在 OMC 控制台里是「插件 → AutoClaw」页面；页面读取父文档 `data-theme` / `lang` 跟随明暗与语言，管理密钥从 `localStorage['cli-proxy-auth']` 解出（CPAMC 兼容格式）。

## 凭据文件

保存为 `autoclaw-<sha256(site + "\x00" + uid)[:12]>.json`，保留宿主管理字段（`note`、`prefix`、`priority` 等）：

| 字段 | 说明 |
| --- | --- |
| `type` / `oauth_provider` | 固定 `autoclaw`；`oauth_provider` 记录站点 `autoclaw` / `autoclaw-cn` |
| `access` / `refresh` / `expires` | 访问令牌、刷新令牌（可能没有）、过期时间（毫秒，已扣 10 分钟余量） |
| `device_id` / `uid` | 上游设备标识与用户 ID |
| `name` / `phone` / `email` / `account_id` | 资料字段，显示名优先级：昵称 > 邮箱 > 脱敏手机号 > 账号 ID > uid |
| `source` | 登录来源：`oauth-google` / `oauth-zai` / `sms` / `token` |

## 本地构建与测试

```sh
# 测试（无 C 编译器也能跑：CGO 关闭时 main.go 被排除，main_nocgo.go 补 hostRPC 桩）
make test

# 本机构建 c-shared 动态库 -> build/magpie-autoclaw.{dll,so,dylib}
make build

# Windows 本机没有 gcc 时，用 Zig 作为 C 编译器
make build CC="zig cc -target x86_64-windows-gnu"

# 打商店可安装的 zip（magpie-autoclaw_<version>_<goos>_<goarch>.zip）
make package VERSION=0.1.0
```

## 接入本地 CPA / OMC

1. 把 `build/magpie-autoclaw.dll`（Linux `.so` / macOS `.dylib`）放进 CPA 的 `plugins.dir`。发布产物在仓库 Release 里：`magpie-autoclaw_<version>_<goos>_<goarch>.zip`（CI 必出 linux/amd64、linux/arm64、windows/amd64；darwin/arm64 视 GitHub macOS runner 容量而定，缺失时可在 Mac 上本地 `make build GOOS=darwin GOARCH=arm64`）。
2. 在 CPA 的 `config.yaml` 启用并配置：

   ```yaml
   plugins:
     enabled: true
     configs:
       magpie-autoclaw:
         enabled: true
         priority: 2
         default_site: autoclaw
         max_concurrency: 3
   ```

3. 重启 CPA（不热替换同名动态库）。`GET /v8/management/plugins` 里应看到 `registered: true`、`effective_enabled: true`、`oauth_providers: ["autoclaw","autoclaw-cn"]`、`supports_quota: true` 以及 `pages`。
4. OMC 控制台「插件 → AutoClaw」打开管理页；CPA 原生面板里对应 `/v0/resource/plugins/magpie-autoclaw/index.html`。

## 验证记录（0.1.1）

- `go test ./...`：17 个单测通过（CGO 关闭与 Zig 提供 C 编译器两种方式均通过；新增 `buildFlowSummary`、引导页渲染占位符替换、可重试错误保持 pending 三组测试），`go vet ./...` 无告警。
- CPA v8.1.37（18317）+ OMC v0.5.3（18318）加载成功，无管理路由冲突；插件页与 OMC 抽屉（插件分组里两张卡片：AutoClaw 国际版 / AutoClaw 国内版）均渲染正常。
- 新版引导页实测截图（`omc-test/`）：`guide-intl-light.png` / `guide-intl-dark.png`（国际版步骤 1-2 明暗两套）、`guide-intl-error.png`（上游 `631002` 错误条，按钮恢复可重试）、`guide-cn-light.png` / `guide-cn-error.png`（国内版手机号步骤与本地校验错误）、`guide-intl-done.png`（成功态账号 + 积分钱包 + 每日签到快照）；`omc-oauth-with-account.png` 为 OMC「OAuth 管理」页显示 AutoClaw 国内版分组的截图。
- 驱动 `/api/cmd` 提交 `oauth_start` 并经 CPA `oauth/status` 轮询，确认上游错误后流程回到步骤 2 且会话未结束（`status=pending`、`step=oauth`、`error=获取授权页失败: 当前版本已停止服务…`），可在引导页直接重试。

### 已知限制

- **海外网页 OAuth 目前无法端到端完成**：向 `https://autoglm-api.autoglm.ai/userapi/overseasv1/google-oauth-url`（以及各探测过的 `X-Version` / `X-Channel` 组合）请求时上游返回 `{"code":631002,"msg":"当前版本已停止服务，请前往官网下载最新版"}`；本插件已按官方 2.0.3 指纹与 Magpie 协议实现，但上游不接受该路径，需要等 Magpie 侧更新新版协议后再同步。钱包、资料、模型目录接口在各指纹下响应正常，说明 host 与路径无误。
- 国内短信登录与粘贴 token 仅用测试凭据验证到接口层（未登录 `410000`），真实账号的收发短信、签到领取与刷新旋转需要实测。
- CPA 的 `/v8/management/oauth/status` 不会把插件的 `oauth_url` 失败文案作为状态展示（OMC 抽屉仍显示等待），错误与重试都在本地引导页里。
- OMC 抽屉里的步骤 2「授权回调」是它对所有插件流程统一渲染的输入框，CPA 不会把粘贴的回调转交给插件轮询；远端授权的回调由插件本地引导页（`/auth/callback-<vendor>`）承接，无需手动粘贴。
