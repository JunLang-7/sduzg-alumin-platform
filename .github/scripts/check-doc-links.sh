#!/usr/bin/env bash
set -euo pipefail

# 校验仓库内 Markdown 的相对链接目标存在，避免文档移动或删除后留下死链。
root="$(git rev-parse --show-toplevel)"
cd "$root"

python3 - <<'PY'
import re
import subprocess
import sys
from pathlib import Path

files = subprocess.run(
    ["git", "-c", "core.quotePath=false", "ls-files", "--", "*.md"],
    capture_output=True,
    text=True,
    check=True,
).stdout.splitlines()

link = re.compile(r'!?\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)')
broken = []
for name in files:
    text = Path(name).read_text(encoding="utf-8")
    for match in link.finditer(text):
        target = match.group(1)
        if target.startswith(("http://", "https://", "mailto:", "#", "//")):
            continue
        path = target.split("#", 1)[0]
        if not path:
            continue
        if not (Path(name).parent / path).resolve().exists():
            broken.append((name, target))

if broken:
    print("文档包含无法解析的相对链接：", file=sys.stderr)
    for name, target in broken:
        print(f"  {name}: {target}", file=sys.stderr)
    sys.exit(1)

print(f"文档链接检查通过：{len(files)} 个 Markdown 文件")
PY
