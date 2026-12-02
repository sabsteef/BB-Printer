#!/bin/sh
# Runs every gate a branch must pass before merge. Usage: scripts/check.sh [simulator name]
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
simulator=${1:-iPhone 17 Pro Max}

cd "$root/bridge"
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
	echo "gofmt needed:" >&2
	echo "$unformatted" >&2
	exit 1
fi
go vet ./...
go test -race ./...

cd "$root/ios"
xcodegen generate --quiet
xcodebuild -project PrintBridge.xcodeproj -scheme PrintBridge \
	-destination "platform=iOS Simulator,name=$simulator" \
	-derivedDataPath "${TMPDIR:-/tmp}/printbridge-check-dd" -quiet test
