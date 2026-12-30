#!/bin/sh
# Только синтетическая история Git и автономная сборка. Сетевой доступ и
# учётные данные не нужны. Удаляется только созданный здесь временный каталог.
set -eu
test "$GOROOT" = /usr/local/go
test "$(go env GOROOT)" = /usr/local/go
test "$(go env GOVERSION)" = go1.26.12
scratch=$(mktemp -d "$PWD/kodex-development.XXXXXXXX")
trap 'rm -rf "$scratch"' EXIT
cd "$scratch"
export HOME="$scratch" GOCACHE="$scratch/build-cache"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_TERMINAL_PROMPT=0
git --version
gh --version
glab --version
go version
git init -q -b main --bare central.git
git init -q -b main source
cd source
printf 'package main\nfunc main(){}\n' >main.go
git add main.go
git -c user.name=Example -c user.email=fixture@example.invalid commit -qm initial
cd ..
git clone -q --no-local source developer
cd developer
git remote set-url origin ../central.git
git checkout -qb work/demo
printf 'package main\nfunc main(){println(42)}\n' >main.go
test "$(git diff --name-only)" = main.go
go build -o demo main.go
test "$(./demo 2>&1)" = 42
git -c user.name=Example -c user.email=fixture@example.invalid commit -qam second
git push -q origin work/demo
git fetch -q origin work/demo
test "$(git rev-parse HEAD)" = "$(git rev-parse FETCH_HEAD)"
test "$(git rev-list --count FETCH_HEAD)" = 2
echo 'Developer tools check completed'
