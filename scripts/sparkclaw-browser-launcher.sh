#!/usr/bin/env bash
set -Eeuo pipefail

mode="${1:-serve}"
if [[ $# -gt 0 ]]; then shift; fi
config_path="${SPARKCLAW_BROWSER_CONFIG:-${XDG_CONFIG_HOME:-$HOME/.config}/sparkclaw/browser.json}"
resolver="${SPARKCLAW_BROWSER_DISPLAY_RESOLVER:-}"

case "$mode" in
  serve) [[ $# -eq 0 ]] || { printf 'serve does not accept URLs\n' >&2; exit 2; } ;;
  open|new-window) [[ $# -le 1 ]] || { printf '%s accepts one URL\n' "$mode" >&2; exit 2; } ;;
  *) printf 'usage: sparkclaw-browser-launcher [serve|open|new-window [http(s) URL]]\n' >&2; exit 2 ;;
esac
url="${1:-}"
if [[ -n "$url" && "$url" != http://* && "$url" != https://* ]]; then
  printf 'SparkClaw browser accepts only HTTP(S) URLs\n' >&2
  exit 2
fi

[[ -r "$config_path" ]] || { printf 'SparkClaw browser config is unavailable: %s\n' "$config_path" >&2; exit 1; }
mapfile -t browser_values < <(python3 - "$config_path" <<'PY'
import json
from pathlib import Path
import sys

value = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))
required = {"version", "executable", "profileDir", "bridgeDir", "browserVersion", "bridgeVersion"}
if set(value) != required or value.get("version") != 1:
    raise SystemExit("SparkClaw browser config is invalid")
for key in ("executable", "profileDir", "bridgeDir"):
    item = value.get(key)
    if not isinstance(item, str) or not item.startswith("/"):
        raise SystemExit("SparkClaw browser config is invalid")
print(value["executable"])
print(value["profileDir"])
print(value["bridgeDir"])
PY
)
(( ${#browser_values[@]} == 3 )) || exit 1
browser_executable="${browser_values[0]}"
profile_dir="${browser_values[1]}"
bridge_dir="${browser_values[2]}"
[[ -x "$browser_executable" && -d "$profile_dir" && -d "$bridge_dir" ]] || {
  printf 'SparkClaw browser installation is incomplete\n' >&2
  exit 1
}

if [[ -z "$resolver" ]]; then
  resolver="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/resolve-browser-display.sh"
fi
[[ -r "$resolver" ]] || { printf 'SparkClaw display resolver is unavailable\n' >&2; exit 1; }
display_info="$(bash "$resolver")" || exit 1
display="${display_info%%$'\n'*}"
xauthority="${display_info#*$'\n'}"
browser_sandbox="$(dirname "$browser_executable")/chrome-sandbox"
# Google Chrome ignores --load-extension: the profile keeps the extensions that
# the owner loaded once. A missing one is reported, and the browser still opens so
# that it can be loaded.
python3 "$(dirname "${BASH_SOURCE[0]}")/browser_extensions.py" "$config_path" "$bridge_dir" "$profile_dir" >/dev/null || true

# The mail tabs are driven by page scripts while nobody looks at them: keep
# their timers and renderers running at full rate (Chrome otherwise stretches
# background timers to one wake-up a minute after five hidden minutes).
browser_args=(
  --ozone-platform=x11
  --class=sparkclaw-browser
  --force-renderer-accessibility
  --silent-debugger-extension-api
  --disable-background-timer-throttling
  --disable-renderer-backgrounding
  --disable-backgrounding-occluded-windows
  --disable-features=IntensiveWakeUpThrottling
  --user-data-dir="$profile_dir"
)

if [[ "$mode" == "open" || "$mode" == "new-window" ]]; then
  systemctl --user start sparkclaw-browser.service
  for _ in $(seq 1 50); do
    systemctl --user is-active --quiet sparkclaw-browser.service && break
    sleep 0.1
  done
  systemctl --user is-active --quiet sparkclaw-browser.service || {
    printf 'SparkClaw browser service did not start\n' >&2
    exit 1
  }
  browser_pid="$(systemctl --user show --property MainPID --value sparkclaw-browser.service)"
  focus_helper="$(dirname "${BASH_SOURCE[0]}")/browser-window-focus.py"
  [[ "$browser_pid" =~ ^[1-9][0-9]*$ && -r "$focus_helper" ]] || {
    printf 'SparkClaw browser window focus helper is unavailable\n' >&2
    exit 1
  }
  for _ in $(seq 1 50); do
    if env DISPLAY="$display" XAUTHORITY="$xauthority" python3 "$focus_helper" "$browser_pid"; then
      if [[ "$mode" == "new-window" || -n "$url" ]]; then
        owner_args=(--user-data-dir="$profile_dir" --class=sparkclaw-browser --new-window)
        if [[ -n "$url" ]]; then owner_args+=("$url"); fi
        env DISPLAY="$display" XAUTHORITY="$xauthority" CHROME_DEVEL_SANDBOX="$browser_sandbox" \
          "$browser_executable" "${owner_args[@]}"
      fi
      exit 0
    fi
    sleep 0.1
  done
  printf 'SparkClaw browser window is unavailable\n' >&2
  exit 1
fi

exec env DISPLAY="$display" XAUTHORITY="$xauthority" CHROME_DEVEL_SANDBOX="$browser_sandbox" \
  "$browser_executable" "${browser_args[@]}"
