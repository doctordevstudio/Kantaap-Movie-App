#!/usr/bin/env sh
# Run this on your computer (needs Go 1.22+): compiles, vets and tests everything.
set -e
go vet ./...
go build -o /tmp/kantaap-server .
go test ./... -race -count=1
echo "ALL CHECKS PASSED"
