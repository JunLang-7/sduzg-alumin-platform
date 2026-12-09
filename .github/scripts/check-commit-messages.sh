#!/usr/bin/env bash
set -euo pipefail

# 逐行读取提交标题（git log --format=%s 的输出）并校验 Conventional Commit 格式。
#
# 合并提交同样校验：PR 分支必须保持线性，落后时用 rebase 同步，不要把基分支合并进
# 分支（见 #278）。GitHub 的 Update branch 按钮默认产生合并提交，需要选
# 「Update with rebase」；命令行对应 gh pr update-branch --rebase。
pattern='^(feat|fix|docs|style|refactor|perf|test|build|ci|chore)\([a-z0-9][a-z0-9._/-]*\)!?: .+$'
invalid=0
while IFS= read -r subject; do
  [[ -z "$subject" ]] && continue
  if [[ "$subject" == Merge\ * ]]; then
    echo "PR 分支包含合并提交：$subject" >&2
    echo '分支落后时请用 rebase 同步，不要把 base 分支合并进 PR 分支：' >&2
    echo '  GitHub PR 页面：Update branch 下拉 → Update with rebase → Rebase branch' >&2
    echo '  命令行：gh pr update-branch <PR> --rebase' >&2
    invalid=1
    continue
  fi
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
