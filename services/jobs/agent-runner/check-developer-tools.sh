#!/bin/sh
# Только синтетическая история Git и автономная сборка. Сетевой доступ и
# учётные данные не нужны. Удаляется только созданный здесь временный каталог.
set -eu
# Отдельная проверка не меняет расположение кеша и не удаляет чужие данные.
# Запускать в изолированном рабочем окружении с временным /tmp.
if test "${1-}" = --go-cache; then
    test "$(go env GOROOT)" = /usr/local/go
    test "$(go env GOCACHE)" = /tmp/go-cache
    test "$(go env GOMODCACHE)" = /tmp/go-mod
    test "$TMPDIR" = /tmp
    scratch=$(mktemp -d "$PWD/kodex-go.XXXXXXXX")
    trap 'rm -rf "$scratch"' EXIT
    cd "$scratch"
    go version
    printf 'module example.invalid/demo\n\ngo 1.26\n' >go.mod
    printf 'package main\nfunc answer() int {return 42}\nfunc main(){println(answer())}\n' >main.go
    printf 'package main\nimport "testing"\nfunc TestAnswer(t *testing.T){if answer()!=42{t.Fatal("answer")}}\n' >main_test.go
    go build -o demo .
    test "$(./demo 2>&1)" = 42
    for pass in 1 2; do
        go test -count=1 ./...
        go vet ./...
        printf 'pass=%s cache_KiB=' "$pass"
        du -sk "$GOCACHE" | cut -f1
    done
    if test "${2-}" = --race; then
        go test -race -count=1 ./...
        printf 'race_cache_KiB='
        du -sk "$GOCACHE" | cut -f1
    fi
    echo 'Go workspace check completed'
    exit 0
fi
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
