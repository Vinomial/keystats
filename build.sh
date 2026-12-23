#!/bin/sh
# ARM版とx64版のexeとzipを dist/ に作る.
set -eu
cd "$(dirname "$0")"
version=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
rm -rf dist
for arch in arm64 amd64; do
	name=KeyStats-arm64
	[ "$arch" = amd64 ] && name=KeyStats-x64
	dir=dist/$name/KeyStats
	mkdir -p "$dir"
	CGO_ENABLED=0 GOOS=windows GOARCH=$arch go build -trimpath \
		-ldflags "-s -w -H=windowsgui -X main.version=$version" -o "$dir/KeyStats.exe" .
	cp README.md "$dir/"
	(cd "dist/$name" && zip -qr "../$name.zip" KeyStats)
done
echo "$version"
ls -l dist/*.zip
