#!/usr/bin/env bash
# The web app's built files live in web/app, because the Go binary embeds them
# and `go build` must work without Node. They are generated, and their names
# change with their content, so two pull requests that both commit them always
# conflict. So a pull request that changes frontend/ leaves web/app alone, and
# one pull request rebuilds it after a group of them has merged.
#
#   scripts/bundle.sh build   install what the lockfile names, then rebuild web/app
#   scripts/bundle.sh check   fail when web/app, just rebuilt, differs from the commit
#
# In CI, BASE_REF is the branch a pull request targets, and HEAD is GitHub's
# merge of the two. There, a pull request to any branch but main that doesn't
# touch web/app may differ. A push, a pull request to main, and one that touches
# web/app must match.
set -euo pipefail
cd "$(dirname "$0")/.."

case "${1:-}" in
  build)
    cd frontend
    pnpm install --frozen-lockfile
    pnpm run build
    ;;
  check)
    changed=$(git status --porcelain --untracked-files=all -- web/app)
    if [ -z "$changed" ]; then
      echo "web/app matches frontend/."
      exit 0
    fi
    base=${BASE_REF:-}
    if [ -n "$base" ] && [ "$base" != main ] && git rev-parse -q --verify 'HEAD^2' >/dev/null &&
      git diff --quiet HEAD^1 HEAD -- web/app; then
      echo "::notice::web/app is behind this change, as it should be: this pull request doesn't touch it. Rebuild it in a pull request of its own once the screen changes have merged (scripts/bundle.sh build)."
      exit 0
    fi
    echo "::error::web/app does not match a fresh build of frontend/."
    cat <<'TEXT'

The Go binary embeds web/app, so what is committed there is what the app serves.

- On dev, after screen changes merged: open a pull request that only rebuilds it.
    scripts/bundle.sh build
- In a pull request that changes frontend/: leave web/app out of it.
    git rm -rqf web/app && git checkout origin/dev -- web/app
- If you did rebuild it: check that you used pnpm, at the version in
  frontend/package.json, and the Node in .nvmrc. npm and yarn arrange the same
  packages differently, which gives the files other names and contents.
- After a merge conflict in web/app: don't pick a side. Take dev's, then rebuild
  if this is the pull request that rebuilds.

TEXT
    echo "$changed"
    exit 1
    ;;
  *)
    echo "usage: scripts/bundle.sh build|check" >&2
    exit 2
    ;;
esac
