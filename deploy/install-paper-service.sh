#!/usr/bin/env bash
set -euo pipefail
project_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
unit_root="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
unit_path="$unit_root/quant-openbot-paper.service"
if [[ "$project_root" == *$'\n'* || "$project_root" == *'"'* || "$project_root" == *'%'* ]]; then
  echo 'Unsupported project path for systemd unit' >&2
  exit 1
fi
mkdir -p -- "$unit_root"
if [[ -e "$unit_path" ]] && ! head -1 "$unit_path" | command grep -q '^# Managed by Quant OpenBot$'; then
  echo 'Existing unmanaged service; refusing to overwrite' >&2
  exit 1
fi
cat > "$unit_path" <<UNIT
# Managed by Quant OpenBot
[Unit]
Description=Quant OpenBot paper engine
After=network-online.target

[Service]
Type=simple
WorkingDirectory=$project_root
ExecStart="$project_root/bin/quant-engine"
Environment=DB_PATH=./quant.db
Restart=on-failure
RestartSec=5
TimeoutStopSec=15
NoNewPrivileges=true
UMask=0077

[Install]
WantedBy=default.target
UNIT
systemd-analyze --user verify "$unit_path"
systemctl --user daemon-reload
systemctl --user enable quant-openbot-paper.service
systemctl --user restart quant-openbot-paper.service
ready=false
for attempt in {1..15}; do
  if systemctl --user is-active --quiet quant-openbot-paper.service && "$project_root/bin/quant-cli" snapshot >/dev/null 2>&1; then
    ready=true
    break
  fi
  sleep 1
done
if [[ "$ready" != true ]]; then
  echo 'Paper service did not expose its API within 15 seconds' >&2
  exit 1
fi
printf '%s\n' 'paper service verification passed'
