#!/bin/sh
# Downloads go-legacy-win7 (Go patched to build programs that run on Windows
# 7, 8 and 8.1; github.com/thongtech/go-legacy-win7), checks its SHA-256 and
# puts its go command in LEGACY_GO for GoReleaser (.goreleaser.yaml).
# Keep the version on the same Go line as GO_VERSION in ci.yml.
set -eu
version=1.26.11-1
sha256=b3aaa2206a79a62d0552485d60240e512555cec701edd4fc0b5ff45644e0c21f
file="go-legacy-win7-${version}.linux_amd64.tar.gz"
dir="${RUNNER_TEMP:-/tmp}/go-legacy-win7"
mkdir -p "$dir"
curl -fsSL -o "$dir/$file" "https://github.com/thongtech/go-legacy-win7/releases/download/v${version}/${file}"
echo "${sha256}  $dir/$file" | sha256sum -c -
tar -xzf "$dir/$file" -C "$dir"
go=$(find "$dir" -path '*/bin/go' -type f | head -1)
[ -x "$go" ] || { echo "go command not found in $file" >&2; exit 1; }
"$go" version
if [ -n "${GITHUB_ENV:-}" ]; then
	echo "LEGACY_GO=$go" >>"$GITHUB_ENV"
else
	echo "LEGACY_GO=$go"
fi
