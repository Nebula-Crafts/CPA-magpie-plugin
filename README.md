# CPA-magpie-plugin

CLIProxyAPI（CPA）第三方插件源，同时用于存放从 Magpie 移植过来的 CPA 插件。

- 插件商店源（`store-sources`）：<https://raw.githubusercontent.com/Nebula-Crafts/CPA-magpie-plugin/main/registry.json>
- 移植来源：Magpie（OpenCode 风格的 TS 插件，跑在 Bun 里）

> 当前为初始化骨架，`registry.json` 的 `plugins` 为空，等待第一个移植插件。

## CPA 侧接入

在 CPA 的 `config.yaml` 里加上本仓库的 `registry.json` 地址：

```yaml
plugins:
  enabled: true
  store-sources:
    - https://raw.githubusercontent.com/Nebula-Crafts/CPA-magpie-plugin/main/registry.json
```

重启后，CPA 管理面板 →「插件」→「插件商店」里会出现本仓库收录的插件，点安装即可
（安装时会从本仓库 GitHub Release 下载对应平台的 zip 并校验 `checksums.txt`）。

## 目录结构

```text
.
├─ registry.json            # CPA 插件商店源（schema_version: 1）
├─ plugins/                 # 移植插件源码，一个子目录一个插件（Go，CGO 构建为 c-shared 动态库）
│  └─ <plugin-id>/
├─ README.md
└─ LICENSE
```

## 发布一个移植插件

1. 在 `plugins/<plugin-id>/` 下放 Go 源码，用 CGO 构建 `c-shared` 动态库，
   导出 CPA 的 C ABI（`cliproxy_plugin_init` 等，`capabilities` 只声明真正实现的能力）。
   上游请求优先走 `host.http.*` / `host.model.*`，凭证读写走 `host.auth.*`。
2. 推送 tag（如 `v0.1.0`），在 GitHub Release 上传资产：
   - `<plugin-id>_<version>_<goos>_<goarch>.zip`
     （zip 根目录直接是 `<plugin-id>.so` / `.dylib` / `.dll`，不能放在子目录里）
   - `checksums.txt`（sha256 清单，格式：`<sha256>  <zip 文件名>`）
3. 在 `registry.json` 的 `plugins` 数组里加一条记录，例如：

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
      "homepage": "https://github.com/Nebula-Crafts/CPA-magpie-plugin",
      "license": "MIT",
      "tags": ["provider"]
    }
  ]
}
```

字段约定（按 CPA 插件商店要求）：`schema_version` 必须为 `1`；`id`、`name`、`description`、
`author`、`repository` 必填；`repository` 必须是 `https://github.com/{owner}/{repo}` 且不带 `.git`；
`version` 不带前导 `v`（仅作展示兜底，实际安装版本取 Release tag）。

### 同仓库多插件的版本约定

CPA 安装时按「仓库的 latest Release tag」取版本并下载对应 zip，所以放在同一仓库的插件
**共用一个 Release tag**：每个 Release 都要包含当前所有插件、各目标平台的 zip 和一份
`checksums.txt`，`<version>` 与 tag（去掉前导 `v`）一致。若某个插件需要独立版本节奏，
再把它拆成独立仓库并改对应 registry 条目的 `repository`。

### 移植要点（简）

- Magpie 钩子 → CPA 能力：`auth` / `loader.fetch` → `auth_provider` + `executor`；
  `provider.models` → `model.static` / `model.for_auth`；`auth.refresh` → 凭证刷新 + `host.auth.save`；
  `auth.usage` / `auth.action` / `auth.checkin` 无标准钩子，用插件 management 路由 + 内嵌资源页 + 插件内调度器实现。
- Magpie 是 TS/Bun，CPA 插件是 Go 动态库，必须重写；优先保证「登录 → 列模型 → 对话」闭环，
  再做额度/冷却语义和请求指纹一致性。

## License

MIT，见 [LICENSE](./LICENSE)。
