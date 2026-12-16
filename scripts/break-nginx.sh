#!/usr/bin/env bash
# Demo: deploy a bad Nginx config so vigild can restore the backup.
# Run on the VPS only. Keeps a backup first.
set -euo pipefail
sudo cp /etc/nginx/nginx.conf /etc/nginx/nginx.conf.vigild-backup
echo "this_is_not_valid_nginx;" | sudo tee -a /etc/nginx/nginx.conf >/dev/null
sudo nginx -t || true
sudo systemctl reload nginx || true
echo "broken: bad nginx config deployed, watch vigild detect and heal"
