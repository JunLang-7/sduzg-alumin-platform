#!/usr/bin/env bash
set -euo pipefail

# 逐行读取提交标题（git log --format=%s 的输出）并校验 Conventional Commit 格式。
#
# 合并提交不参与校验：它们的标题由 GitHub 生成（"Merge branch '...' into ..."、
# "Merge pull request #1 from ..."），不是作者撰写的标题。若校验它们，在「分支必须与
# main 同步」的分支保护下，任何 Update branch 都会让 PR 永久无法通过该检查（见 #276）。
pattern='^(feat|fix|docs|style|refactor|perf|test|build|ci|chore)\([a-z0-9][a-z0-9._/-]*\)!?: .+$'
invalid=0
while IFS= read -r subject; do
  [[ -z "$subject" ]] && continue
  case "$subject" in
    "Merge "*) continue ;;
  esac
  if ! [[ "$subject" =~ $pattern ]]; then
    echo "不符合提交规范：$subject" >&2
    invalid=1
  fi
done

if [ "$invalid" -ne 0 ]; then
  echo '提交标题必须为 type(scope): 描述，例如 feat(alumni): 新增校友导出。' >&2
  types_msg='允许的 type：feat、fix、docs、style、refactor、perf、'
  types_msg="${types_msg}test、build、ci、chore；scope 使用小写模块名。"
  echo "$types_msg" >&2
  exit 1
fi
