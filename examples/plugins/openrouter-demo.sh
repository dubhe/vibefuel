#!/usr/bin/env bash
# VibeFuel External Plugin Protocol v1 — Reference Example
# Usage in ~/.config/vibefuel/config.yaml:
#   external_providers:
#     - id: openrouter
#       title: "OpenRouter Credits"
#       menu_key: "OR"
#       command: ["~/.config/vibefuel/plugins/openrouter-demo.sh"]
#       interval_sec: 60

set -euo pipefail

ACTION="quota"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --action) ACTION="${2:-quota}"; shift 2 ;;
    --since)  SHIFT_SINCE="${2:-0}"; shift 2 ;;
    *) shift ;;
  esac
done

if [[ "$ACTION" == "quota" ]]; then
  cat <<'EOF'
[
  {
    "id": "openrouter-credits",
    "title": "OpenRouter Prepaid",
    "subtitle": "External Plugin Protocol Demo",
    "status": "ok",
    "status_text": "$32.50 / $50.00 left",
    "windows": [
      {
        "id": "or-monthly",
        "label": "Prepaid Balance",
        "used_pct": 35.0,
        "remaining_pct": 65.0,
        "primary": true
      }
    ]
  }
]
EOF
elif [[ "$ACTION" == "events" ]]; then
  # Emit JSONL lines (ts, session_id, title, model, input_tokens, cache_read, cache_write, output_tokens, cost_usd)
  : "${SHIFT_SINCE:=0}"
fi
