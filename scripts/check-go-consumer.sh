#!/usr/bin/env bash
# Run public API tests as a separate application with vendored dependencies.
set -euo pipefail
unset CDPATH

root=$(cd "$(dirname "$0")/.." && pwd)
consumer=$(mktemp -d)
consumer=$(cd "$consumer" && pwd)
trap 'rm -rf -- "$consumer"' EXIT
export GOWORK=off

cd "$consumer"
mkdir -p eep transport testdata
cp "$root/go.sum" .
cp "$root/eep/vectors_test.go" eep/
cp "$root/transport/conn_test.go" transport/
cp "$root/testdata/profiles.json" "$root/testdata/transmit.json" testdata/

# A relative path also keeps spaces in the checkout path out of vendor/modules.txt.
ln -s "$root" esp3
go mod init example.test/esp3-consumer
go mod edit -go=1.22 -require=github.com/yusufcanb/esp3@v0.0.0 \
    -replace=github.com/yusufcanb/esp3=./esp3
go mod tidy
go mod verify
go mod vendor

# Ensure that the module cache and network cannot supply files missing from vendor.
toolchain=$(go env GOROOT)
unlink esp3
GOMODCACHE="$consumer/empty-cache" GOPROXY=off GOTOOLCHAIN=local \
    "$toolchain/bin/go" test -mod=vendor -count=1 ./eep ./transport
