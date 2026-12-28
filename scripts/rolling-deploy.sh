#!/bin/bash
# Zero-downtime / health-checked rolling deploy helper for Switchyard.
# Usage: bash scripts/rolling-deploy.sh /path/to/new/switchyard-binary [health_url]
set -euo pipefail

NEW_BIN="${1:?usage: rolling-deploy.sh <new-binary> [readyz-url]}"
READYZ_URL="${2:-http://127.0.0.1:8080/readyz}"
TARGET="/opt/switchyard/bin/switchyard"
BAK="${TARGET}.bak-rollback"

echo "== Backing up current binary -> ${BAK}"
cp -f "${TARGET}" "${BAK}"

echo "== Atomically installing new binary"
install -m 755 "${NEW_BIN}" "${TARGET}.new"
mv -f "${TARGET}.new" "${TARGET}"

echo "== Restarting switchyard.service"
systemctl restart switchyard

echo "== Polling ${READYZ_URL} (up to 90s)"
for i in $(seq 1 45); do
    CODE=$(curl -s -o /dev/null -w "%{http_code}" "${READYZ_URL}" || echo 000)
    if [ "${CODE}" = "200" ]; then
        echo "READY (HTTP 200) on attempt ${i}"
        exit 0
    fi
    sleep 2
done

echo "READYZ FAILED — rolling back to ${BAK}" >&2
cp -f "${BAK}" "${TARGET}.rollback"
mv -f "${TARGET}.rollback" "${TARGET}"
systemctl restart switchyard
exit 1
