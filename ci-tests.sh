#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_DIR"

node_version="$(<.nvmrc)"
nvm_node_dir="${NVM_DIR:-$HOME/.nvm}/versions/node/v${node_version}/bin"
if [[ "$(node --version 2>/dev/null || true)" != "v${node_version}" && -x "$nvm_node_dir/node" ]]; then
  export PATH="$nvm_node_dir:$PATH"
fi
if [[ "$(node --version 2>/dev/null || true)" != "v${node_version}" ]]; then
  printf 'Node.js %s is required; install or select the version in .nvmrc.\n' "$node_version" >&2
  exit 1
fi

# Limit concurrent plugin checks to avoid exhausting CPU and memory.
jobs="${CI_JOBS:-3}"
if [[ ! "$jobs" =~ ^[1-9][0-9]*$ ]]; then
  printf 'CI_JOBS must be a positive integer.\n' >&2
  exit 1
fi

printf 'Installing webapp dependencies...\n'
npm ci --prefix webapp

printf '\nRunning root CI checks...\n'
npm run test-ci --prefix webapp
npm run lint --prefix webapp -- --no-cache
npm run check-types --prefix webapp
go test -race ./...
go vet ./...

plugins=(
  statistics
  translator
  digest
  general
  moderation
  notifications
  fohseriet
  bot-settings
  google-groups
  keycloak
  default-channels
  admin-dashboard
)

run_plugin_checks() {
  local plugin="$1"
  if [[ "$plugin" != admin-dashboard ]]; then
    go test -race "./plugins/$plugin/server/..."
  fi

  npm test --prefix webapp -- --runInBand "../plugins/$plugin/webapp/src/index.test.js"
  make -C "plugins/$plugin" dist
}

log_dir="$(mktemp -d)"
trap 'rm -rf "$log_dir"' EXIT

is_tty=0
if [[ -t 1 ]]; then is_tty=1; fi
drawn=0

last_line() {
  local line
  line="$(tail -n 20 "$1" 2>/dev/null | tr '\r' '\n' | sed $'s/\x1b\\[[0-9;?]*[A-Za-z]//g' | grep -v '^[[:space:]]*$' | tail -n 1 || true)"
  printf '%s' "$line"
}

clip() {
  local cols="${COLUMNS:-$(tput cols 2>/dev/null || echo 100)}"
  printf '%s' "${1:0:$((cols - 1))}"
}

# Redraws a tqdm-like block: a progress bar plus the tail of each running plugin.
render_status() {
  [[ "$is_tty" -eq 1 ]] || return 0
  local total=${#plugins[@]} width=30 filled i out=()
  filled=$((done_count * width / total))
  local bar
  bar="$(printf '%*s' "$filled" '' | tr ' ' '#')$(printf '%*s' "$((width - filled))" '')"
  out+=("$(clip "Plugins [${bar}] ${done_count}/${total} (failed: ${failed_count})")")
  for i in "${!plugins[@]}"; do
    if [[ "${state[$i]:-}" == running ]]; then
      out+=("$(clip "  ${plugins[$i]}: $(last_line "$log_dir/${plugins[$i]}.log")")")
    fi
  done
  if [[ "$drawn" -gt 0 ]]; then printf '\033[%dA' "$drawn"; fi
  local line
  for line in "${out[@]}"; do printf '\033[2K%s\n' "$line"; done
  # Clear leftover lines from a previously taller block.
  local extra=$((drawn - ${#out[@]}))
  while [[ "$extra" -gt 0 ]]; do printf '\033[2K\n'; extra=$((extra - 1)); done
  if [[ "$drawn" -gt ${#out[@]} ]]; then printf '\033[%dA' "$((drawn - ${#out[@]}))"; fi
  drawn=${#out[@]}
}

clear_status() {
  if [[ "$is_tty" -eq 1 && "$drawn" -gt 0 ]]; then
    printf '\033[%dA' "$drawn"
    local i
    for ((i = 0; i < drawn; i++)); do printf '\033[2K\n'; done
    printf '\033[%dA' "$drawn"
    drawn=0
  fi
}

# Prints the full log only for failures; warnings are surfaced for passes.
finish_plugin() {
  local i="$1" log="$log_dir/${plugins[$1]}.log"
  clear_status
  if wait "${pids[$i]}"; then
    state[$i]=passed
    printf 'PASS %s\n' "${plugins[$i]}"
    local warnings
    warnings="$(grep -iE 'warn' "$log" | head -n 20 || true)"
    if [[ -n "$warnings" ]]; then
      printf '%s\n' "$warnings" | sed 's/^/  /'
    fi
  else
    state[$i]=failed
    failed_count=$((failed_count + 1))
    printf 'FAIL %s\n' "${plugins[$i]}" >&2
    sed 's/^/  | /' "$log" >&2
  fi
  done_count=$((done_count + 1))
  running=$((running - 1))
}

pids=()
state=()
next=0
running=0
done_count=0
failed_count=0
printf '\nRunning extracted-plugin CI checks (%s at a time)...\n' "$jobs"
while [[ "$done_count" -lt "${#plugins[@]}" ]]; do
  while [[ "$running" -lt "$jobs" && "$next" -lt "${#plugins[@]}" ]]; do
    plugin="${plugins[$next]}"
    (set -e; run_plugin_checks "$plugin") >"$log_dir/$plugin.log" 2>&1 &
    pids[$next]="$!"
    state[$next]=running
    next=$((next + 1))
    running=$((running + 1))
  done
  for i in "${!plugins[@]}"; do
    if [[ "${state[$i]:-}" == running ]] && ! kill -0 "${pids[$i]}" 2>/dev/null; then
      finish_plugin "$i"
    fi
  done
  render_status
  sleep 0.5
done
clear_status
failed=$failed_count

if [[ "$failed" -ne 0 ]]; then
  exit 1
fi

printf '\nTesting packaged plugin chunk loading...\n'
npm run test:plugin-bundles --prefix webapp

printf '\nAll CI checks passed.\n'
