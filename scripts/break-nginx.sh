#!/usr/bin/env bash
# Demo: deploy a bad Nginx config INSIDE the demo container so vigild
# can restore the backup. Host Nginx and every other app on the VPS
# are never touched: no sudo, no /etc/nginx on the host, no systemctl.
set -euo pipefail
# Keep a pristine backup inside the container, created once. cp -n so a
# repeat break never overwrites the good backup with the broken config.
docker exec vigild-demo-app cp -n \
  /etc/nginx/conf.d/default.conf \
  /etc/nginx/conf.d/default.conf.vigild-backup
docker exec vigild-demo-app sh -c \
  'echo "this_is_not_valid_nginx;" >> /etc/nginx/conf.d/default.conf'
# Show the failure the watcher will see. HTTP still returns 200 here,
# because the running server keeps the old config. That is exactly why
# vigild health includes `nginx -t` in the container, not HTTP alone.
docker exec vigild-demo-app nginx -t || true
echo "broken: bad nginx config in vigild-demo-app only, watch vigild detect and heal"
