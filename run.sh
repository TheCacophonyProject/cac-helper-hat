#!/bin/bash
# Cross compile, copy to a Pi and run it there. Usage: ./run.sh pi@<host>.local [cac-tool args...]
# With no extra args it runs the web interface/button service, stopping the packaged one first
# (it would already have port 80 and the HAT pins).
set -e

TARGET=$1
if [ -z "$TARGET" ]; then
    echo "usage: $0 <user@host> [cac-tool args...]"
    exit 1
fi
shift

GOOS=linux GOARCH=arm64 go build -o ./out/cac-tool ./cmd/cac-tool
scp ./out/cac-tool "$TARGET:/tmp/cac-tool"

if [ $# -eq 0 ]; then
    ssh -t "$TARGET" "sudo systemctl stop cac-tool 2>/dev/null; sudo /tmp/cac-tool"
else
    ssh -t "$TARGET" "sudo /tmp/cac-tool $*"
fi
