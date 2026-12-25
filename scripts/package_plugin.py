#!/usr/bin/env python3
"""把构建出的插件动态库打成 CPA 插件商店可安装的 zip 与 checksums.txt。

用法：
  python3 scripts/package_plugin.py zip \
      --plugin-id magpie-template --version 0.1.0 --goos windows --goarch amd64 \
      --library plugins/magpie-template/build/magpie-template.dll --out dist

  python3 scripts/package_plugin.py checksums --out dist/checksums.txt dist/*.zip

约定（与 README / CPA 插件商店一致）：
  - 压缩包名：<plugin-id>_<version>_<goos>_<goarch>.zip
  - 压缩包根目录直接是 <plugin-id>.<dll|so|dylib>，不放在子目录里
  - checksums.txt 每行：<sha256>  <zip 文件名>
"""

from __future__ import annotations

import argparse
import hashlib
import sys
import zipfile
from pathlib import Path


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def cmd_zip(args: argparse.Namespace) -> int:
    library = Path(args.library)
    if not library.is_file():
        print(f"ERROR: library not found: {library}", file=sys.stderr)
        return 1
    out_dir = Path(args.out)
    out_dir.mkdir(parents=True, exist_ok=True)
    archive_path = out_dir / f"{args.plugin_id}_{args.version}_{args.goos}_{args.goarch}.zip"
    with zipfile.ZipFile(archive_path, "w", compression=zipfile.ZIP_DEFLATED) as archive:
        archive.write(library, arcname=library.name)
    print(f"zipped {archive_path} ({archive_path.stat().st_size} bytes, member: {library.name})")
    return 0


def cmd_checksums(args: argparse.Namespace) -> int:
    archives = sorted({Path(item) for item in args.archives})
    if not archives:
        print("ERROR: no archives given", file=sys.stderr)
        return 1
    lines: list[str] = []
    for archive in archives:
        if not archive.is_file():
            print(f"ERROR: archive not found: {archive}", file=sys.stderr)
            return 1
        lines.append(f"{sha256_file(archive)}  {archive.name}")
    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text("\n".join(lines) + "\n", encoding="utf-8")
    print(f"wrote {out} ({len(lines)} archives)")
    for line in lines:
        print(line)
    return 0


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest="command", required=True)

    zip_parser = sub.add_parser("zip", help="package one plugin library into a store-ready zip")
    zip_parser.add_argument("--plugin-id", required=True)
    zip_parser.add_argument("--version", required=True)
    zip_parser.add_argument("--goos", required=True, choices=["linux", "darwin", "windows"])
    zip_parser.add_argument("--goarch", required=True, choices=["amd64", "arm64"])
    zip_parser.add_argument("--library", required=True)
    zip_parser.add_argument("--out", required=True)
    zip_parser.set_defaults(func=cmd_zip)

    sums_parser = sub.add_parser("checksums", help="write checksums.txt for release archives")
    sums_parser.add_argument("--out", required=True)
    sums_parser.add_argument("archives", nargs="+")
    sums_parser.set_defaults(func=cmd_checksums)

    args = parser.parse_args(argv)
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
