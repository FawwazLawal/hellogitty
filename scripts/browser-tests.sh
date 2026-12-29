#!/usr/bin/env bash
# Runs the browser tests against a test build of HelloGitty and a made-up GitHub,
# all in a temporary folder on this machine. No token and no network.
# web/app must hold the build to test: cd frontend && pnpm run build
# Extra arguments go to Playwright, for example: scripts/browser-tests.sh -g "Next"
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
app_port=${HG_TEST_PORT:-18930}
api_port=${HG_TEST_API_PORT:-18931}

dir=$(mktemp -d "${TMPDIR:-/tmp}/hellogitty-e2e.XXXXXX")
pids=()
stop() {
  for p in ${pids[@]+"${pids[@]}"}; do kill "$p" 2>/dev/null || true; done
  wait 2>/dev/null || true
  rm -rf "$dir"
}
trap stop EXIT

go build -tags e2e -o "$dir/hellogitty" ./cmd/hellogitty
go build -tags e2e -o "$dir/fakegithub" ./internal/e2e/fakegithub
touch "$dir/.hellogitty-e2e"
cat > "$dir/pipeline.json" <<'JSON'
{"stages": ["triage", "build", "review"],
 "repos": {"sample-org/busy": {"stage": "build", "done": ["triage"], "label": "PASS", "level": "ok"},
           "sample-org/old": {"stage": "review", "done": ["triage", "build"], "failed": ["review"], "label": "CHECK", "level": "caution"}},
 "watch": [{"repo": "sample-org/busy", "number": 12, "title": "Sample issue 12"}]}
JSON
cat > "$dir/hellogitty.json" <<JSON
{"repos": ["sample-org/busy", "sample-org/quiet", "sample-org/old", "sample-org/empty", "sample-org/missing"],
 "listen": "127.0.0.1:$app_port", "interval": "60m", "ui": "react", "pipeline_command": ["cat", "pipeline.json"]}
JSON

# A program already on a port would answer the tests in place of ours.
for port in "$app_port" "$api_port"; do
  if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
    echo "port $port is in use" >&2
    exit 1
  fi
done

"$dir/fakegithub" -listen "127.0.0.1:$api_port" > "$dir/fake.log" 2>&1 &
pids+=($!)
for _ in $(seq 50); do
  curl --noproxy '*' -sf "http://127.0.0.1:$api_port/user" > /dev/null && break
  sleep 0.2
done
env -u GITHUB_TOKEN HELLOGITTY_GITHUB_API="http://127.0.0.1:$api_port" \
  "$dir/hellogitty" -config "$dir/hellogitty.json" > "$dir/app.log" 2>&1 &
pids+=($!)

# Ready means the first round of checks is over and the board is filled, not only that a page answers.
ready=""
for _ in $(seq 120); do
  kill -0 "${pids[1]}" 2>/dev/null || break
  if grep -q 'poll cycle done' "$dir/app.log" &&
    curl --noproxy '*' -sf "http://127.0.0.1:$app_port/app/api/work.json" | grep -q '"known":true'; then
    ready=1
    break
  fi
  sleep 0.5
done
if [ -z "$ready" ]; then
  echo "HelloGitty did not get ready:" >&2
  tail -20 "$dir/app.log" "$dir/fake.log" >&2
  exit 1
fi

code=0
cd "$root/frontend"
rm -f test-results/ci.json
HG_BASE_URL="http://127.0.0.1:$app_port" HG_APP_URL="http://127.0.0.1:$app_port" \
  pnpm exec playwright test -c playwright.ci.config.ts "$@" || code=$?
# A full run is judged by the summary, which knows the open issues' failures.
if [ $# -eq 0 ]; then
  code=0
  node e2e/ci-summary.mjs test-results/ci.json || code=1
fi

# The two logs say when something asked for another host, sent another token, or
# asked the made-up GitHub for something it doesn't know.
if grep -hE 'REFUSED|points to another server|LEAK|UNKNOWN' "$dir/app.log" "$dir/fake.log" | sort | uniq -c; then
  echo "the lines above must not appear" >&2
  code=1
fi
[ "$code" = 0 ] || tail -20 "$dir/app.log"
exit "$code"
