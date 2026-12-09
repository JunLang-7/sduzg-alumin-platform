#!/usr/bin/env bash
set -euo pipefail

validator="$(cd "$(dirname "$0")" && pwd)/check-commit-messages.sh"
check() {
  local expected="$1"
  shift
  local actual=0
  printf '%s\n' "$@" | bash "$validator" >/dev/null 2>&1 || actual=$?
  if [[ "$actual" != "$expected" ]]; then
    echo "Commit subject failure: expected=$expected actual=$actual subject=$*" >&2
    exit 1
  fi
}

# 合并提交必须失败，并给出改用 rebase 的具体操作。
check 1 "Merge branch 'main' into dependabot/github_actions/actions/setup-node-7.2.0"
check 1 'Merge pull request #272 from JunLang-7/dependabot/github_actions/actions/setup-node-7.2.0'
check 1 'feat(alumni): 新增校友导出' "Merge branch 'main' into feat/alumni-export"
hint_actual=0
hint_output="$(printf '%s\n' "Merge branch 'main' into feat/x" | bash "$validator" 2>&1)" || hint_actual=$?
if [[ "$hint_actual" != '1' ]] || ! grep -qF -- 'gh pr update-branch <PR> --rebase' <<< "$hint_output"; then
  echo 'Merge commit failure must point at gh pr update-branch --rebase' >&2
  exit 1
fi

# 合法标题：各 type、scope 与中文描述。
check 0 'feat(alumni): 新增校友导出'
check 0 'fix(auth): 修复登录失败提示'
check 0 'docs(readme): 补充部署说明'
check 0 'style(web): 统一缩进'
check 0 'refactor(service): 拆分导入逻辑'
check 0 'perf(query): 减少一次全表扫描'
check 0 'test(handler): 补充权限用例'
check 0 'build(docker): bump golang from 1.26.11-alpine to 1.26.12-alpine in /server'
check 0 'ci(actions): bump actions/setup-node from 5.0.0 to 7.2.0'
check 0 'chore(deps): bump the go-dependencies group in /server with 2 updates'
check 0 'feat(alumni)!: 调整导出格式'
check 0 'feat(web/components): 新增表格组件'

# 空输入不算失败。
check 0 ''

# 非法标题。
check 1 'bump golang from 1.26.11-alpine to 1.26.12-alpine'
check 1 'feat(alumni):'
check 1 'feat: 缺少 scope'
check 1 'Feat(alumni): type 必须小写'
check 1 'feat(Alumni): scope 必须小写'
check 1 'feat (alumni): type 与 scope 之间不能有空格'
check 1 'update(alumni): 未收录的 type'
check 1 'feat(alumni) 缺少冒号'

echo 'All 22 commit subject regression cases passed.'
