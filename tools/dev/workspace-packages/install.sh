#!/bin/sh
# Запуск из проверенного каталога в свежей изолированной папке.
set -eu
test "$#" = 1
case "$1" in /*) ;; *) exit 1 ;; esac
target=$1
sha256sum -c SHA256SUMS
scratch=$(mktemp -d)
trap 'rm -r -- "$scratch"' EXIT
export HOME="$scratch" PIP_CONFIG_FILE=/dev/null NPM_CONFIG_CACHE="$scratch/npm"
if test -f requirements.txt; then
    python3 -m venv --symlinks "$target/venv"
    "$target/venv/bin/python" -m pip --isolated --disable-pip-version-check install \
        --no-index --no-cache-dir --no-deps --only-binary=:all: --require-hashes --find-links=. -r requirements.txt
    "$target/venv/bin/python" -m pip --isolated --disable-pip-version-check check
fi
if test -f package-lock.json; then
    mkdir "$target/node"
    cp package.json package-lock.json ./*.tgz "$target/node/"
    cd "$target/node"
    npm ci --offline --ignore-scripts --no-bin-links --no-audit --no-fund --no-update-notifier
    node -e 'const fs=require("node:fs"), lock=require("./package-lock.json");
        for (const [path, entry] of Object.entries(lock.packages)) {
            if (!path) continue;
            const pkg=JSON.parse(fs.readFileSync(path+"/package.json","utf8"));
            if ("node_modules/"+pkg.name!==path || pkg.version!==entry.version) process.exit(1);
        }'
    npm ls --all --offline --ignore-scripts --no-update-notifier >/dev/null
    rm -- ./*.tgz
fi
