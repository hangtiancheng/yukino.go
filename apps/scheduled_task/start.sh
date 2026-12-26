#!/bin/sh
set -eu
cd "$(dirname "$0")"
mkdir -p bin
go build -o bin/scheduled_task ./cmd/scheduled_task
exec ./bin/scheduled_task "$@"
