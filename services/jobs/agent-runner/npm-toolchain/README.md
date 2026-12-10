# Воспроизводимые npm-инструменты runner

`package.json` и `package-lock.json` закрепляют прежний набор CLI полного
runner. Зависимости устанавливаются через `npm ci --ignore-scripts`: install
hooks и загрузка отдельного браузера не выполняются. Playwright использует
системный Chromium через `PLAYWRIGHT_MCP_EXECUTABLE_PATH`.

Опубликованный npm 12.2.3 содержит встроенные зависимости, недоступные
для root overrides. `npm-source.json` закрепляет его официальный архив и SHA-512.
`install.mjs` проверяет архив и пути до записи и распаковывает исходники без
встроенных зависимостей и upstream lock/shrinkwrap. `npm ci --ignore-scripts`
восстанавливает отдельно закреплённое дерево из npm registry.

Дерево содержит `tar@8.1.7` для npm CLI, `pacote@22.0.2`, `libnpmdiff@9.0.5`
и опубликованного `node-gyp@13.2.0`. Установка проверяет точные версии и
единственную копию каждого из этих пакетов. Перед запуском нового npm
`install.mjs` применяет фиксированный `npm-tar8.patch`. Он переносит изменения
поддержки Web Streams и проверки целостности tarball из предложений upstream
с закреплёнными коммитами. Помощник проверяет SHA-256 патча, полный набор
целевых путей и SHA-256 каждого файла до и после применения. Перед публикацией
ссылок повторно проверяются итоговые файлы. Версии пакетов сохранены в
соответствии с исходными публикациями.

Патч ограничен файлами обработки tarball и диапазонами `tar` в двух зависимостях.
Источники изменений: [npm/cli #10404](https://github.com/npm/cli/issues/10404),
[предложение npm/cli](https://github.com/fabenejr/cli/commit/734655d743e61df7c40bf055bdbd02df309024bb),
[npm/pacote #549](https://github.com/npm/pacote/pull/549) и
[закреплённая редакция pacote](https://github.com/fabenejr/pacote/commit/cc569c92b726abc14f485fede4f954627d0ec95f).
[`node-gyp@13.2.0`](https://github.com/nodejs/node-gyp/releases/tag/v13.2.0)
включает официальную миграцию. Удалите патч после подтверждения выпущенного
вышестоящего дерева с tar 8 и прохождения проверок совместимости.

Перед публикацией относительных CLI/module symlinks проверяется фактическое
дерево обоих проектов, включая версии security-зависимостей. Прежний npm
удаляется штатным `npm uninstall --global npm --prefix /usr/local` новой CLI;
это отдельный image-build шаг, не операция над npm на хосте. Yarn и все
прежние CLI остаются доступны. Изменения всех входов входят в source fingerprint
runner, поскольку лежат внутри `services/jobs/agent-runner`.

Герметичная проверка без Docker, registry и кластера:

```sh
npm test --prefix services/jobs/agent-runner/npm-toolchain
```

Проверка собранной CLI использует одноразовый каталог и собственный
имитатор npm registry на loopback. Она покрывает install, ci, offline cache,
pack, diff, global bin, workspaces, запрет install hooks и проверку целостности.
Передайте входной JS-файл подготовленного npm:

```sh
KODEX_TEST_NPM_CLI=/opt/kodex/npm-toolchain/npm-cli/bin/npm-cli.js \
  node --test services/jobs/agent-runner/npm-toolchain/npm-compat.test.mjs
```

Для допуска образа применяются действующие проверки canonical inventory,
SBOM и vulnerability report.

Документы npm проверены через Context7 `/npm/cli`: root overrides, bundled
dependencies и ограничения `npm ci` для global установки. Источники:
[package.json](https://docs.npmjs.com/cli/v11/configuring-npm/package-json/),
[npm ci](https://docs.npmjs.com/cli/v11/commands/npm-ci/),
[официальный npm registry](https://registry.npmjs.org/npm/12.2.0).
