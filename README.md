# CPA-magpie-plugin

面向 **Oh-My-CPA（OMC）** 的第三方 CPA 插件源，兼容 CLIProxyAPI（CPA）v8+，同时用于存放我们从 **Magpie** 移植过来的 CPA 原生插件。

- 插件商店源（`plugins.store-sources`）：<https://raw.githubusercontent.com/Nebula-Crafts/CPA-magpie-plugin/main/registry.json>
- 移植来源：Magpie（OpenCode 风格的 TS 插件，跑在 Bun 里）；目标形态：CPA 原生 Go 动态库（`.dll` / `.so` / `.dylib`）
- 本仓库的 `plugins/magpie-template/` 是**已跑通的最小骨架**（OMC 风格页面 + 宿主桥接 + 自有管理路由），移植新插件时从它复制。
- 已发布插件见下文「已发布插件」；`registry.json` 目前收录 1 个插件（`magpie-autoclaw`）。

## 在 OMC 中接入（实际部署形态）

OMC 控制台读取 CPA 的插件商店：内置 `Official` 源、编译进 OMC 的 `OMC-Community` 源，以及 `plugins.store-sources` 里的每个第三方源。本仓库的 `registry.json` 走第三种：

1. 在 OMC 控制台把本仓库地址加入插件源列表（对应 CPA 的 `plugins.store-sources`）：
   ```
   https://raw.githubusercontent.com/Nebula-Crafts/CPA-magpie-plugin/main/registry.json
   ```
   如果你的 OMC 直接挂的是同一台 CPA，也可以写进 CPA 的 `config.yaml`，OMC 做源对账时会保留运维手动添加的源：

   ```yaml
   plugins:
     enabled: true
     store-sources:
       - https://raw.githubusercontent.com/Nebula-Crafts/CPA-magpie-plugin/main/registry.json
   ```

2. 回到 OMC 的插件商店，本仓库会以 `raw.githubusercontent.com` 为源名出现（OMC 按 URL 主机名给非内置源命名；只有内置的 OMC-Community 源显示专属名称）。目前列表里会看到 `AutoClaw` 一条。

## 已发布插件

### magpie-autoclaw（AutoClaw，0.1.1）

从 Magpie 插件 `@magpie-community/opencode-autoclaw-auth`（0.2.47）移植的 AutoClaw（智谱）订阅池插件：

- 登录：国际版网页 OAuth（Google / z.ai，插件本地引导页 `127.0.0.1:18432` 起）、国内版手机短信、粘贴 accessToken
- 登录引导页（0.1.1）：OMC 风格明暗主题、分步卡片、错误可重试；登录成功态直接展示账号、积分钱包与每日签到数据
- 执行器：复刻官方客户端指纹头（海外 `officialChatHeaders` 2.0.3、国内 `managedHeaders` 2.1.0），请求体去标记与整形，非流式/流式（`host.http.do_stream` 透传），同凭据并发闸门
- 模型：静态种子表 + 上游模型目录（按 `gates` 过滤，失败回退静态表）
- 额度：积分余额（v2 → v1 回退）+ 每日签到卡片/领取
- 页面：OMC 控制台「插件 → AutoClaw」，管理路由在 `/v0/management/plugins/magpie-autoclaw/...`；登录好的账号显示在 OMC「OAuth 管理」页的 AutoClaw 国际版 / 国内版分组与插件页账号表里

配置（CPA `plugins.configs.magpie-autoclaw`）：

```yaml
plugins:
  enabled: true
  configs:
    magpie-autoclaw:
      enabled: true
      priority: 2
      default_site: autoclaw   # autoclaw（国际版）| autoclaw-cn（国内版）
      max_concurrency: 3       # 同凭据并发上限 1-100
```

详细说明、管理路由与已知限制（海外 OAuth 上游目前返回 `631002 当前版本已停止服务`）见 [`plugins/magpie-autoclaw/README.md`](./plugins/magpie-autoclaw/README.md)。

### OMC 下插件条目的三条行为（写进 README 免得踩坑）

| 行为 | 说明 |
| --- | --- |
| 安装确认 | 仓库不在 `omc-community` / `router-for-me` 组织下的条目（本仓库属于 `Nebula-Crafts`）安装时要**输入完整插件 ID**二次确认，这是 OMC 对非默认源插件的固定要求。 |
| 页面托管 | 插件页面由 OMC 同源宿主 `/api/v1/plugin-host/v0/resource/plugins/<id>/...` 打开，挂在控制台「插件」分组下（如截图里的「Magpie 模板」）；页面脚本发往 `/v0/management/...`、`/v8/management/...` 的请求会被宿主 shim 自动改写到该前缀，带上 `X-OMC-Plugin-ID`，并在网关支持 v8 运行时身份时升级为作用域路由。 |
| 管理与凭据 | 插件自有管理路由推荐注册成 `/v0/management/plugins/<id>/<subpath>`；页面对它的调用无需自己拼管理密钥——页面在 OMC 里没有显式凭据时由宿主注入，同时 OMC 会把 CPA 管理密钥镜像进 `localStorage` 的 `cli-proxy-auth`（CPAMC 兼容格式），直接访问 `/v0/management/...` 的 CPAMC 风格页面也能工作。 |

### OMC 宿主给页面提供了什么（样式与桥接）

- **主题**：OMC 把 `data-theme="light|dark"` 写在包裹插件页面的 shell 文档根节点（`window.parent.document.documentElement`）上，同时设置 `color-scheme`。
- **语言**：同一个根节点上有 `lang`（如 `zh-CN`）。
- **`location.pathname` 被改写**：OMC 的脚本适配会把页面里的 `location.pathname` 替换成不含宿主前缀的自然路径（`/v0/resource/plugins/<id>/...`），判断是否处于 OMC 宿主里要用 `location.href`。
- **样式 token**：插件页应直接复用 OMC 的调色板（见下表），不要引入自己的配色体系。

| Token | OMC Dark | OMC Light |
| --- | --- | --- |
| `--bg`（页面） | `#131314` | `#f7f7f8` |
| `--surface`（卡片） | `#1b1b1c` | `#f0f0f2` |
| `--elevated`（浮层） | `#212123` | `#fefefe` |
| `--fg` | `#e3e3e4` | `#1e1e20` |
| `--fg-2` | `#a7a7ab` | `#525255` |
| `--muted`（说明文字） | `#7b7b7f` | `#78787c` |
| `--border` | `#2b2b2d` | `#dcdcde` |
| `--accent` | `#00a2fb` | `#1c6ba3` |

其余 OMC 风格约定：圆角只用 4 / 6 / 10 / 12（标签 4、控件 6、块 10、卡片 12，不用胶囊圆角，圆点/头像除外）；分层靠「1px 的 `color-mix(fg 9%)` 边缘环 + 很浅的投影」而不是实线边框；正文 13px，标题 16–20px，等宽字体只给标识符和数字；主按钮用墨色填充（`bg: var(--fg)`、`color: var(--bg)`），次按钮用 6% 前景透明底。

`plugins/magpie-template/go/assets/index.html` 是一份可直接抄的完整实现：读取父文档主题/语言（含 `MutationObserver` 跟随）、解 `cli-proxy-auth` 里的管理密钥、调 `/api/v1/management/plugins` 找自己的运行时身份、调自己的 ping 路由。

## CPA 侧直接接入（不使用 OMC 时）

```yaml
plugins:
  enabled: true
  store-sources:
    - https://raw.githubusercontent.com/Nebula-Crafts/CPA-magpie-plugin/main/registry.json
  configs:
    magpie-template:
      enabled: true
      greeting: "Hello from Magpie"
```

重启后 CPA 管理面板的插件商店即可看到本仓库条目（页面在 CPA 原生面板里同样可打开，只是没有 OMC 的主题桥接与凭据镜像）。

## 目录结构

```text
.
├─ registry.json                     # CPA 插件商店源（schema_version 1）
├─ plugins/
│  ├─ magpie-template/               # 移植骨架 / 冒烟测试插件（不收录进 registry）
│  │  ├─ Makefile                    # make test / make build / make package
│  │  ├─ assets/logo.svg             # 商店卡片用图稿
│  │  └─ go/
│  │     ├─ go.mod                   # 依赖 CLIProxyAPI/v8 sdk（ABI 1 插件契约）
│  │     ├─ main.go                  # C ABI 入口（cliproxy_plugin_init 等）
│  │     ├─ dispatch.go              # plugin.register/reconfigure、management.* 方法分发
│  │     ├─ config.go                # plugins.configs.<id> 的 YAML 配置解析
│  │     ├─ resources.go             # 内嵌页面/图稿/omc.json + ping 路由
│  │     ├─ dispatch_test.go          # 契约测试
│  │     └─ assets/
│  │        ├─ index.html            # OMC 风格管理页（跟随主题/语言、宿主桥接）
│  │        ├─ logo.svg
│  │        └─ omc.json              # OMC 插件声明（可选，多语言描述）
│  └─ magpie-autoclaw/               # AutoClaw 插件（已发布，registry 收录）
│     ├─ Makefile
│     ├─ README.md                   # 登录/执行器/额度/路由/限制说明
│     ├─ assets/logo.svg             # 商店卡片图稿（registry.logo 指向它）
│     └─ go/
│        ├─ main.go / main_nocgo.go  # ABI 1 入口；无 CGO 时提供 hostRPC 桩供测试
│        ├─ dispatch.go              # 方法分发与能力声明
│        ├─ config.go                # default_site / max_concurrency
│        ├─ headers.go               # 上游常量、指纹头族、JWT/签名工具
│        ├─ host_http.go             # host.http.do 封装与错误语义
│        ├─ credential.go            # 凭据结构、auth 文件命名、显示名、元数据保留
│        ├─ refresh.go               # token 刷新（单飞 + 旋转备忘录）
│        ├─ models.go                # 模型目录与静态种子表
│        ├─ rewrite.go               # 请求体整形与去标记（unflag）
│        ├─ executor.go              # 非流式/流式执行器、并发闸门
│        ├─ quota.go                 # 积分余额、签到卡片与领取
│        ├─ login.go                 # 本地 OAuth 引导页服务、短信、粘贴 token、auth.parse
│        ├─ login_pages.go           # OMC 风格引导页/结果页模板、成功态数据快照
│        ├─ management.go            # 插件自有管理路由
│        ├─ resources.go             # 页面/图稿/omc.json 与路由注册
│        ├─ plugin_test.go           # 单测（17 个）
│        └─ assets/                  # index.html、logo.svg、omc.json（go:embed）
├─ scripts/
│  ├─ validate_registry.py           # 校验 registry.json（对齐 omc-community 规则）
│  └─ package_plugin.py              # 打 zip + checksums.txt
└─ .github/workflows/
   ├─ validate.yml                   # PR / push 校验 registry 与插件测试
   └─ release.yml                    # 打 tag 后按 plugins/ 自动矩阵构建并发布 Release
```

## 移植一个新插件的流程

1. 复制骨架，改三处身份：`plugins/magpie-template/` 目录名、`pluginStoreID`（`resources.go`）、`pluginDisplayName / pluginAuthor / pluginRepository`（`dispatch.go`）、`go.mod` 的 module 路径、`Makefile` 的 `PLUGIN_ID`，以及 `go/assets/omc.json` 的 `plugin_id`。
2. 按要移植的 Magpie 插件补齐 `dispatch.go` 里的方法分支与 `registration()` 的 `capabilities`（`auth_provider`、`model_provider`、`executor`、`quota_provider` 等），配置项同步写进 `pluginConfig` 与 `config_fields`。
3. 页面、额度卡片、签到按钮等放进 `go/assets/`，用 `management.register` 的 `resources`（`menu` 非空即注册为 OMC 页面）和 `routes`（插件自有管理路由，按 `/plugins/<id>/<subpath>` 命名 -> `/v0/management/plugins/<id>/<subpath>`）暴露。
4. 本地联调：`make test` → `make build`（Windows 无 gcc 时 `make build CC="zig cc -target x86_64-windows-gnu"`）→ 把 `build/<id>.dll` 放进 CPA 的 `plugins.dir`、在 `plugins.configs.<id>` 写 `enabled: true` → 重启 CPA → 在 OMC 插件页里打开并验证。
5. 在 `registry.json` 的 `plugins` 数组里加条目（字段见下节），运行 `python3 scripts/validate_registry.py`。
6. 打 tag（如 `v0.1.0`）推送到本仓库，CI 会构建全部 `plugins/*` 的各平台库，统一打包成 `<id>_<version>_<goos>_<goarch>.zip` + 一份 `checksums.txt` 发布到该 tag 的 Release。`linux/amd64`、`linux/arm64`、`windows/amd64` 为必出目标；`darwin/arm64` 为尽力而为——GitHub 托管 macOS arm64 runner 排不到队时该矩阵任务超时跳过，Release 仍照常发布（需要在 Mac 上可用的插件可本地 `make build GOOS=darwin GOARCH=arm64` 自行构建）。

## registry.json 字段规范

对齐 `omc-community/omc-plugins` 与 CPA 插件商店：

```json
{
  "schema_version": 1,
  "plugins": [
    {
      "id": "example-provider",
      "name": "Example Provider",
      "description": "Example provider ported from a Magpie plugin.",
      "author": "Nebula-Crafts",
      "version": "0.1.0",
      "repository": "https://github.com/Nebula-Crafts/CPA-magpie-plugin",
      "logo": "https://raw.githubusercontent.com/Nebula-Crafts/CPA-magpie-plugin/main/plugins/example-provider/assets/logo.png",
      "homepage": "https://github.com/Nebula-Crafts/CPA-magpie-plugin",
      "license": "MIT",
      "tags": ["Provider", "OAuth", "Quota", "Magpie"],
      "locales": {
        "zh-CN": { "description": "从 Magpie 移植的示例提供商插件。" }
      },
      "install": { "type": "github-release" }
    }
  ]
}
```

- 必填：`id`（`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`，全局唯一）、`name`、`description`、`author`、`repository`（`https://github.com/{owner}/{repo}`，不带 `.git`）
- `version`：展示兜底版本，`^[0-9][0-9A-Za-z.+-]*$`，不带前导 `v`；实际安装版本取仓库 latest Release tag
- `install.type`：`github-release`（默认）；`version` 与 tag 不一致时以 tag 为准
- `logo`：绝对 http(s) 地址或 `data:image/...;base64,...`（OMC 限制 512 KB 解码后）；不能用相对路径
- `locales`：可选，`zh-CN` / `zh-Hant` / `en` / `ms` 等，键值与 OMC 商店卡片对应
- `tags`：字符串数组；首个词的惯例（`Provider`、`OAuth`、`Quota` 等）只用于展示

### 同仓库多插件的版本约定

CPA 安装时按「仓库的 latest Release tag」取版本并下载对应 zip，所以同仓库插件**共用同一个 Release tag**：每个 tag 的 Release 都包含当前所有 `plugins/*` 的各平台 zip 与一份 `checksums.txt`，zip 内文件名 `<id>_<version>_<goos>_<goarch>.zip`，压缩包根目录直接是 `<id>.so/.dylib/.dll`。若某个插件需要独立版本节奏，再拆成独立仓库并改对应条目的 `repository`。

## 移植要点（简）

- Magpie 钩子 → CPA 能力：`auth` + `loader.fetch` → `auth_provider` + `executor`；`provider.models` → `model.static` / `model.for_auth`；`auth.refresh` → 凭证刷新 + `host.auth.save`；`auth.usage` / `auth.action` / `auth.checkin` 无标准钩子，按骨架的做法用插件自有管理路由 + 内嵌页面 + 插件内调度器实现。
- 骨架按 ABI 1（JSON 信封）编写，构建只需 Go + CGO + C 编译器；仓库内 `go.mod` 锁定 `CLIProxyAPI/v8 v8.1.37`，`schema_version` 取 SDK 常量（16），宿主版本低于该 schema 时需下调 `go.mod` 版本或显式指定协议版本。
- Magpie 是 TS/Bun，CPA 插件是 Go 动态库，**必须重写**；优先保证「登录 → 列模型 → 对话」闭环，再做额度/冷却语义和请求指纹（头族、头顺序、TLS 指纹）一致性。
- 线上登录/额度/签到这类插件的页面对应 OMC 的「插件 → 该插件」导航项，样式遵循上面的 token 表，不要在插件里另起一套配色。

## License

MIT，见 [LICENSE](./LICENSE)。
