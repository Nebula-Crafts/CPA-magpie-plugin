# magpie-template

从 Magpie 移植到 CPA 的插件骨架，界面按 Oh-My-CPA（OMC）控制台风格实现。它本身是一个可加载、可打开页面的真实插件（用于冒烟测试），**不收录进 `registry.json`**；移植新插件时复制本目录再改身份即可。

## 能力

- `management_api`：注册一个插件页面 `/index.html`（菜单名 `Magpie 模板`）和一条自有管理路由 `GET /v0/management/plugins/magpie-template/ping`
- 内嵌资源：`index.html`、`logo.svg`、`omc.json`（`go:embed`，随动态库分发）
- 配置项：`greeting`（string）、`max_concurrency`（integer），写在 CPA 的 `plugins.configs.magpie-template` 下
- 不声明 `auth_provider` / `model_provider` / `executor`，所以启用后不影响网关的模型路由

## 本地构建与测试

```sh
# 测试（无需 C 编译器；CGO 被禁用时 main.go 不参与测试构建）
make test

# 本机构建 c-shared 动态库 -> build/magpie-template.{dll,so,dylib}
make build

# Windows 本机没有 gcc 时，用 Zig 作为 C 编译器
make build CC="zig cc -target x86_64-windows-gnu"

# 打商店可安装的 zip（<id>_<version>_<goos>_<goarch>.zip）
make package VERSION=0.1.0
```

`go.mod` 固定 `github.com/router-for-me/CLIProxyAPI/v8 v8.1.37`（当前 CPA 版本，`pluginabi.SchemaVersion = 16`）。

## 接入本地 CPA / OMC 联调

1. 把 `build/magpie-template.dll`（Linux 为 `.so`，macOS 为 `.dylib`）放进 CPA 的 `plugins.dir`。
2. 在 CPA 的 `config.yaml` 里启用并配置：

   ```yaml
   plugins:
     enabled: true
     configs:
       magpie-template:
         enabled: true
         priority: 1
         greeting: "Hello from Magpie"
         max_concurrency: 3
   ```

3. 重启 CPA（CPA 不会热替换同名动态库的二进制内容，换构建后需重启）。确认 `GET /v8/management/plugins` 里 `registered: true`、`effective_enabled: true`，并带 `runtime_generation` 与 `artifact_sha256`。
4. 在 OMC 控制台「插件」分组下会出现「Magpie 模板」页面；页面里可以：
   - 看到插件版本、运行态 generation、主题/语言/凭据桥接状态
   - 点「调用 ping」调插件自有路由（OMC 宿主会把 `/v0/management/...` 改写并升级成作用域路由 `/v8/management/plugin-routes/magpie-template/plugins/magpie-template/ping`）

## 移植时替换清单

| 位置 | 改成 |
| --- | --- |
| 目录名 `plugins/magpie-template/` | `plugins/<new-id>/` |
| `go/resources.go` 的 `pluginStoreID` | `<new-id>` |
| `go/dispatch.go` 的 `pluginDisplayName` / `pluginAuthor` / `pluginRepository` | 新插件信息 |
| `go/go.mod` 的 module 路径 | `github.com/Nebula-Crafts/CPA-magpie-plugin/plugins/<new-id>` |
| `Makefile` 的 `PLUGIN_ID` | `<new-id>` |
| `go/assets/omc.json` 的 `plugin_id` / `i18n.description` | 新插件声明 |
| `go/dispatch.go` 的 `registration()` | 增加 `capabilities` 与 `config_fields` |
| `go/dispatch.go` 的 `handleMethod` | 按 Magpie 钩子补齐 `auth.*` / `model.*` / `executor.*` / `quota.*` 分支 |

## 页面写作约定（OMC 风格）

- 主题/语言取自父文档：`window.parent.document.documentElement.getAttribute('data-theme' | 'lang')`，并用 `MutationObserver` 跟随切换；独立打开（直接访问 CPA 资源地址）时回退 `prefers-color-scheme` 与 `navigator.language`。
- 判断是否在 OMC 宿主里用 `location.href.includes('/api/v1/plugin-host/')`：OMC 的脚本适配会把 `location.pathname` 改写成不含宿主前缀的自然路径。
- 配色只用 OMC 的九个核心 token（`--bg/--surface/--elevated/--fg/--fg-2/--muted/--border/--accent`），圆角 4/6/10/12，分层用边缘环 + 浅投影，不用实线边框和胶囊圆角。
- 调用自有管理路由时优先写 CPAMC 风格绝对路径 `/v0/management/plugins/<id>/<subpath>`，OMC 宿主会负责改写与鉴权注入；页面自己附带凭据时从 `localStorage['cli-proxy-auth']` 解出（`enc::v2::` 前缀、XOR 盐 `cli-proxy-api-webui::secure-storage|<host>`，详见 `assets/index.html` 里的 `cpamcManagementKey`）。
- 页面 CSP 由插件自己给出：允许 `style-src 'unsafe-inline'`、`script-src 'unsafe-inline'`、`connect-src 'self'`、`frame-ancestors 'self'`（OMC 宿主会往页面里注入 shim 脚本）。
