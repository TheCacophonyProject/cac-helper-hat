#!/bin/bash
set -e

mkdir -p /var/lib/cac-tool

# Don't stomp on a config that has been edited for this HAT.
if [ ! -f /etc/cacophony/cac-tool.yaml ]; then
    mkdir -p /etc/cacophony
    cp /etc/cacophony/cac-tool.yaml.example /etc/cacophony/cac-tool.yaml
fi

# The older programmer services use the same pins and UART, so make sure they aren't running.
for old in battery-programmer cacophony-programmer; do
    if systemctl list-unit-files "$old.service" >/dev/null 2>&1; then
        systemctl disable --now "$old.service" || true
    fi
done

systemctl daemon-reload
systemctl enable cac-tool.service
systemctl restart cac-tool.service
