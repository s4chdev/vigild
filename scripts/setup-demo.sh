#!/usr/bin/env bash
# Set up the isolated demo container and its pristine config backup.
# Safe to re-run: recreates only vigild-demo-app, bound to localhost.
set -euo pipefail
docker rm -f vigild-demo-app >/dev/null 2>&1 || true
docker run -d --name vigild-demo-app --restart=no \
  -p 127.0.0.1:18080:80 nginx:alpine >/dev/null
sleep 2
docker exec vigild-demo-app cp \
  /etc/nginx/conf.d/default.conf \
  /etc/nginx/conf.d/default.conf.vigild-backup
docker exec vigild-demo-app nginx -t
curl -s -o /dev/null -w "demo health: %{http_code}\n" http://127.0.0.1:18080/
echo "ready: vigild-demo-app on 127.0.0.1:18080, config backup inside container"
