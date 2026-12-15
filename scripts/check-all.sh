#!/bin/sh
# Everything a change has to survive before it is called done.
# Run from the repository root: ./scripts/check-all.sh
set -eu
cd "$(dirname "$0")/.."
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"

# gofmt -l and go fix -diff end with 0 even when they report something,
# so both are checked on empty output, not on the exit code.
echo "== gofmt"
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
	echo "unformatted files:"
	echo "$unformatted"
	exit 1
fi

echo "== go fix -diff"
if ! fixdiff=$(go fix -diff ./... 2>&1); then
	echo "$fixdiff"
	exit 1
fi
if [ -n "$fixdiff" ]; then
	echo "$fixdiff"
	exit 1
fi

echo "== go mod tidy"
if ! tidy=$(go mod tidy -diff 2>&1); then
	echo "$tidy"
	exit 1
fi
if [ -n "$tidy" ]; then
	echo "$tidy"
	exit 1
fi

echo "== go build"
go build ./...

echo "== windows build"
GOOS=windows GOARCH=amd64 go build ./...

echo "== go vet"
go vet ./...

echo "== go test"
go test -count=1 ./...

echo "== go test -race"
go test -race -count=1 ./...

echo "== staticcheck"
if ! sc=$(go run honnef.co/go/tools/cmd/staticcheck@latest ./... 2>&1); then
	echo "$sc"
	exit 1
fi
if [ -n "$sc" ]; then
	echo "$sc"
	exit 1
fi

echo "== govulncheck"
go run golang.org/x/vuln/cmd/govulncheck@latest ./...

echo "== third-party notices"
python3 ./scripts/third-party-notices.py --check

echo "== build binaries"
./scripts/build.sh

echo "== live battery"
./scripts/test-kronachd.sh ./khd

echo "all green"
