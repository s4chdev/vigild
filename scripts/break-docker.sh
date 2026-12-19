#!/usr/bin/env bash
# Demo: crash the demo container so vigild can heal it.
set -euo pipefail
docker kill vigild-demo-app || docker stop vigild-demo-app
echo "broken: vigild-demo-app is down, watch vigild detect and heal"
