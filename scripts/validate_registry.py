#!/usr/bin/env python3
"""校验 registry.json 是否符合 CPA 插件商店与 OMC 生态的源格式。

规则对齐 omc-community/omc-plugins 的 registry_test.go：
  - schema_version 为 1（或 2）；本仓库约定为 1
  - id 匹配 ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$，且全文件唯一
  - name / description / author 必填
  - version 可选；存在时匹配 ^[0-9][0-9A-Za-z.+-]*$，不带前导 v
  - repository 必须是 https://github.com/{owner}/{repo}（不带 .git、查询串、锚点）
  - install.type 缺省为 github-release；schema_version 1 不支持 direct
  - 可选展示字段（OMC 商店卡片会读取）：logo、homepage、license、tags、locales

用法：
  python3 scripts/validate_registry.py [registry.json]
"""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path
from urllib.parse import urlparse

PLUGIN_ID_PATTERN = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")
PLUGIN_VERSION_PATTERN = re.compile(r"^[0-9][0-9A-Za-z.+-]*$")
SUPPORTED_INSTALL_TYPES = {"github-release", "direct"}


def is_https_url(value: str) -> bool:
    try:
        parsed = urlparse(value)
    except ValueError:
        return False
    return parsed.scheme == "https" and bool(parsed.netloc)


def is_supported_logo(value: str) -> bool:
    """OMC 只接受绝对 HTTP(S) 地址或有界的 data:image/... 内联图稿。"""
    logo = value.strip()
    if is_https_url(logo) or logo.startswith("http://"):
        return True
    return bool(re.match(r"^data:image/[a-z0-9.+-]+(;[a-z0-9=._+-]+)*;base64,[A-Za-z0-9+/=\s]+$", logo))


def validate_repository(repository: str) -> str | None:
    parsed = urlparse(repository.strip())
    if parsed.scheme != "https" or parsed.hostname != "github.com" or parsed.query or parsed.fragment:
        return "repository must be https://github.com/{owner}/{repo}"
    segments = [segment for segment in parsed.path.split("/") if segment]
    if len(segments) != 2 or segments[1].endswith(".git"):
        return "repository must be https://github.com/{owner}/{repo} (no .git suffix)"
    return None


def validate_locales(locales: object) -> list[str]:
    errors: list[str] = []
    if not isinstance(locales, dict):
        return ["locales must be an object keyed by locale ID (zh-CN, en, ...)"]
    for locale, entry in locales.items():
        if not isinstance(entry, dict):
            errors.append(f"locales[{locale}] must be an object")
            continue
        for key in ("name", "description", "author", "homepage", "license"):
            if key in entry and not isinstance(entry[key], str):
                errors.append(f"locales[{locale}].{key} must be a string")
        if "tags" in entry:
            if not isinstance(entry["tags"], list) or any(not isinstance(tag, str) for tag in entry["tags"]):
                errors.append(f"locales[{locale}].tags must be a list of strings")
    return errors


def validate_plugin(plugin: object, schema_version: int) -> list[str]:
    if not isinstance(plugin, dict):
        return ["plugin entry must be an object"]

    errors: list[str] = []
    install = plugin.get("install")
    if install is None:
        install_type = "github-release"
    elif isinstance(install, dict):
        install_type = str(install.get("type") or "github-release").strip().lower()
    else:
        errors.append("install must be an object like {\"type\": \"github-release\"}")
        install_type = ""

    for field in ("id", "name", "description", "author"):
        value = plugin.get(field)
        if not isinstance(value, str) or not value.strip():
            errors.append(f"missing required field {field}")
    if install_type == "github-release":
        value = plugin.get("repository")
        if not isinstance(value, str) or not value.strip():
            errors.append("missing required field repository")

    plugin_id = plugin.get("id")
    if isinstance(plugin_id, str) and plugin_id.strip() and not PLUGIN_ID_PATTERN.match(plugin_id.strip()):
        errors.append(f"invalid id {plugin_id!r}")

    version = plugin.get("version")
    if version is not None and version != "":
        if not isinstance(version, str) or version.startswith("v") or not PLUGIN_VERSION_PATTERN.match(version.strip()):
            errors.append(f"invalid version {version!r} (must match {PLUGIN_VERSION_PATTERN.pattern}, no leading 'v')")

    if install_type == "direct" and schema_version < 2:
        errors.append("install.type direct requires schema_version 2")
    if install_type not in SUPPORTED_INSTALL_TYPES:
        errors.append(f"unsupported install.type {install_type!r}")
    if install_type == "github-release" and isinstance(plugin.get("repository"), str) and plugin["repository"].strip():
        repository_error = validate_repository(plugin["repository"])
        if repository_error:
            errors.append(repository_error)

    for field in ("homepage",):
        value = plugin.get(field)
        if value is not None and (not isinstance(value, str) or not is_https_url(value)):
            errors.append(f"{field} must be an https:// URL")
    if "logo" in plugin and plugin["logo"] is not None:
        if not isinstance(plugin["logo"], str) or not is_supported_logo(plugin["logo"]):
            errors.append("logo must be an absolute http(s) URL or a data:image/...;base64 inline image")
    if "license" in plugin and plugin["license"] is not None and not isinstance(plugin["license"], str):
        errors.append("license must be a string")
    if "tags" in plugin and plugin["tags"] is not None:
        tags = plugin["tags"]
        if not isinstance(tags, list) or any(not isinstance(tag, str) for tag in tags):
            errors.append("tags must be a list of strings")
    if "locales" in plugin and plugin["locales"] is not None:
        errors.extend(validate_locales(plugin["locales"]))
    return errors


def validate_registry(raw: bytes) -> tuple[dict, list[str], list[str]]:
    errors: list[str] = []
    warnings: list[str] = []
    try:
        document = json.loads(raw.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        return {}, [f"invalid JSON: {exc}"], warnings
    if not isinstance(document, dict):
        return {}, ["registry document must be a JSON object"], warnings

    schema_version = document.get("schema_version")
    if schema_version not in (1, 2):
        errors.append(f"unsupported schema_version {schema_version!r} (expected 1 or 2)")
        schema_version = 1
    plugins = document.get("plugins")
    if not isinstance(plugins, list):
        errors.append("plugins must be an array")
        plugins = []

    seen: set[str] = set()
    for index, plugin in enumerate(plugins):
        for problem in validate_plugin(plugin, schema_version):
            errors.append(f"plugins[{index}]: {problem}")
        if isinstance(plugin, dict) and isinstance(plugin.get("id"), str):
            plugin_id = plugin["id"].strip()
            if plugin_id in seen:
                errors.append(f"plugins[{index}]: duplicate plugin id {plugin_id!r}")
            seen.add(plugin_id)
    return document, errors, warnings


def main(argv: list[str]) -> int:
    path = Path(argv[1]) if len(argv) > 1 else Path(__file__).resolve().parent.parent / "registry.json"
    try:
        raw = path.read_bytes()
    except OSError as exc:
        print(f"ERROR: cannot read {path}: {exc}", file=sys.stderr)
        return 1

    document, errors, warnings = validate_registry(raw)
    for warning in warnings:
        print(f"WARN: {warning}")
    if errors:
        for problem in errors:
            print(f"ERROR: {problem}", file=sys.stderr)
        return 1

    plugins = document.get("plugins", [])
    print(f"OK: {path.name} schema_version={document.get('schema_version')} plugins={len(plugins)}")
    root = path.resolve().parent
    for plugin in plugins:
        plugin_id = plugin["id"].strip()
        plugin_dir = root / "plugins" / plugin_id
        if not (plugin_dir / "go" / "go.mod").is_file():
            print(f"WARN: {plugin_id} is listed but plugins/{plugin_id}/go/go.mod does not exist in this repository")
        descriptor = plugin_dir / "go" / "assets" / "omc.json"
        if descriptor.is_file():
            try:
                declared = json.loads(descriptor.read_text(encoding="utf-8"))
            except (OSError, json.JSONDecodeError) as exc:
                print(f"WARN: {descriptor} is unreadable: {exc}")
            else:
                if declared.get("plugin_id") != plugin_id:
                    print(f"WARN: {descriptor} plugin_id={declared.get('plugin_id')!r} != {plugin_id!r}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
