---
id: OPS-IMAGE-UPGRADE-2067
title: Обновление immutable images без повторного bootstrap
type: runbook
status: approved
owner: developer
version: 1.11.0
updated: 2026-12-23
---

# Обновление immutable images без повторного bootstrap

Контракт #2067 применяется, когда source/images изменились, а все три schema
heads остаются прежними. Это отдельный опциональный профиль; прежний
`kodex.bootstrap-upgrade/v1` по-прежнему означает forward migration. Профиль
не ослабляет image admission, bootstrap completion, native schema proof или
кластерную identity и не делает обновление автоматически совместимым.

В `kodex.bootstrap-upgrade/v2` обязательны:

- `upgrade_kind: SAME_SCHEMA_IMAGES`, `managed_by: git`;
- `previous_source_sha`, `target_source_sha`: разные exact40hex SHA;
- `previous_render_sha256`, `target_render_sha256`: exact64hex исходных bytes;
- `from_schema_heads`, `to_schema_heads`: одинаковый полный набор
  `control-plane`, `internal-rpc-authority`, `email-bridge`;
- `schema_profile: plain|backup`: явный профиль native proof.

Допускаются только schema heads, для которых установщик содержит точный
native catalog verifier. Unknown schema и дополнительные поля отклоняются.
Для schema051 (`20261121000200`) доступен профиль `backup`. Он выполняет
штатную проверку каталога PostgreSQL в транзакции READ ONLY и требует, чтобы
в истории Goose были подтверждены ART050 и schema051, а права backup-reader
соответствовали каноническому профилю.

Для схемы `20261204000300` поддержаны `plain` и `backup`. Проверка читает
каталог PostgreSQL 18.3 и упорядоченную историю Goose в одной транзакции
`REPEATABLE READ READ ONLY`. Отпечаток каталога включает схему, RLS,
функции и фактические ACL. Проверка также сверяет identity sequence таблицы
Goose. Вариант `backup` соответствует штатным правам роли резервного
копирования. Вариант `plain` соответствует свежему bootstrap схемы до
применения этих прав. Профиль выбирается по фактической конфигурации БД.
Новая квитанция сохраняет отпечаток чтения. Перед apply установщик повторяет
чтение и требует тот же отпечаток.

Предыдущий render и completion receipt хранятся как защищённые operator files,
вне Git, с явными SHA256. Их нельзя восстанавливать из предположения об успехе.

Подготовленный render с Job `release-materializer-<40hex>` в `kodex-system`
не является входом новой установки. Оба установочных entrypoint отклоняют его
в режиме `apply` до inventory и изменений Kubernetes; проверка и последующее
исполнение используют один приватный снимок render. Обновление выполняется
через `upgrade` с проверенной completion receipt. Режим `plan` остаётся чтением.

## Имена тегов и публикация в GitHub

Номер следует [Semantic Versioning](https://semver.org/). В имени Git-тега
используется префикс `v`, номер предварительной сборки `N` начинается с 1.

| Назначение | Формат | Пример | Обнаружение обновлений |
| --- | --- | --- | --- |
| Ранняя отметка исходного кода | `vX.Y.Z-prealpha.N` | `v0.1.0-prealpha.1` | За пределами `stable` и `rc` |
| Кандидат в релиз | `vX.Y.Z-rc.N` | `v0.1.0-rc.1` | Канал `rc` |
| Стабильный релиз | `vX.Y.Z` | `v0.1.0` | Каналы `stable` и `rc` |

Издатель выбирает проверенный коммит в `main`, создаёт подписанный
аннотированный тег командой `git tag -s`, проверяет его через `git tag -v`
и отправляет точную ссылку `refs/tags/<имя>`. Подписанный тег закрепляет
коммит. Повторная сборка получает новый номер `N`.
[GitHub Docs — подпись тегов](https://docs.github.com/en/authentication/managing-commit-signature-verification/signing-tags).

В GitHub оформление выпуска находится в **Releases → Draft a new release**.
В **Choose a tag** выбирают уже опубликованный тег. Для prealpha и RC
используют **Set as a pre-release**. В GitHub CLI соответствующие параметры
`--verify-tag` и `--prerelease`. Текст выпуска пишут в форме GitHub Release.
Чтобы настроить категории и исключения автоматически создаваемых заметок,
добавьте `.github/release.yml`. Имена тегов закреплены в таблице выше.
[GitHub Docs — создание выпуска](https://docs.github.com/en/repositories/releasing-projects-on-github/managing-releases-in-a-repository),
[настройка автозаметок](https://docs.github.com/en/repositories/releasing-projects-on-github/automatically-generated-release-notes).

Администратор управляет созданием, изменением и удалением тегов через
**Settings → Rules → Rulesets → New tag ruleset**. В **Target tags** можно
выбрать шаблон `v*` и ограничить изменение и удаление выпускных тегов.
Форматы `stable` и `rc` дополнительно проверяет установщик. Сборка и рендер
production в этом репозитории запускаются отдельным `workflow_dispatch`
с точным SHA и правилами соответствующего окружения.
[GitHub Docs — правила тегов](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/creating-rulesets-for-a-repository).

Подпись Git-тега проверяет исходный коммит. Установщик дополнительно
проверяет Ed25519-подпись манифеста обновления и точный `release-lock.json`
по закреплённому ключу выпуска, как описано ниже.

### Проверка первого тега prealpha

Тег `v0.1.0-prealpha.1` закрепляет коммит `44f883d99c2fd56c0471d690d35973dbee65f39c`.
Для проверки SSH-подписи используйте публичный ключ с отпечатком
`SHA256:aKQzL/K6MuP9YkEYO97lF8nWjQr7knGl9vIOHHNb8sQ`. Этот ключ предназначен
для Git-подписи prealpha. Для отметки **Verified** у SSH-подписи публичный
ключ должен быть зарегистрирован в аккаунте подписанта через
**Settings → SSH and GPG keys → New SSH key → Signing Key**.
[GitHub Docs — ключ подписи](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/adding-a-new-ssh-key-to-your-github-account).

```bash
verification_dir=$(mktemp -d)
printf '%s\n' 'kodex-prealpha namespaces="git" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINJpOAzGtnppYK8lPnCWcifqz1bgOidaiddLBrrZMBYe' > "$verification_dir/allowed-signers"
git fetch origin tag v0.1.0-prealpha.1
git -c gpg.ssh.allowedSignersFile="$verification_dir/allowed-signers" tag -v v0.1.0-prealpha.1
```

[Тег на GitHub](https://github.com/codex-k8s/kodex/tree/v0.1.0-prealpha.1).

## Проверка релиза по тегу

Для первого шага #2257 доступна проверка тега из публичного репозитория и
проверка полученного релиза в режиме чтения. Канал `stable` выбирает
`vX.Y.Z`, канал `rc` включает также `vX.Y.Z-rc.N`. Для одинаковой версии
полный релиз старше своего RC.

```bash
node tools/release/check-update.mjs discover --channel stable
node tools/release/check-update.mjs discover --channel rc
```

Команда возвращает тег и SHA его целевого объекта либо `NO_RELEASE_TAGS`.
Выпуск связывает этот тег с источником сборки и `release-lock.json` в
манифесте `kodex.update-manifest/v1`. Поля манифеста включают `repository`,
`tag`, `sourceSHA`, `profile`, `schemaHeads` и `releaseLockSHA256`.
Подписываются точные байты компактного UTF-8 JSON. Отделённая подпись Ed25519
передаётся в виде 64 байт. Публичный ключ издателя поставляется в
`tools/release/publisher-key.pem`. Проверяющий код закрепляет SHA-256 его
SPKI DER и сверяет отпечаток перед проверкой подписи. Используйте доверенный
дистрибутив установщика из официального репозитория. Пользователю достаточно
доступа на чтение к публичному выпуску и его реестру образов. Для частного
издателя передайте пару `--public-key` и `--signer-sha256`, полученную из
доверенной конфигурации своей организации.

```bash
node tools/release/check-update.mjs verify \
  --tag "$release_tag" --source-sha "$release_source" \
  --manifest release-manifest.json --signature release-manifest.sig \
  --release-lock release-lock.json --installed installation-release.json
```

Для прямой проверки опубликованного релиза используется `poll`. Команда
загружает три артефакта с указанными выше именами из GitHub Release,
ограничивает объём загрузки, перечитывает текущий tag/commit после скачивания
и проверяет подпись и lock.

```bash
node tools/release/check-update.mjs poll --channel stable \
  --installed installation-release.json
```

Установочный снимок содержит действующие `profile`, `schemaHeads` и
подтверждённый `tag`, если он известен. При неизвестном теге можно проверить
подпись и lock. Результат сравнения версии будет `INSTALLED_VERSION_UNKNOWN`.
Смена схемы даёт `SCHEMA_CHANGE_REQUIRES_PLAN`. Подтверждённый кандидат с той
же схемой проходит остальные проверки подготовки ниже.

Воспроизводимая проверка на синтетических релизах доступна через
`make test-release-update-discovery`.

### Получение выпуска для чистой установки

Запустите получение с точным тегом. Установленный кластер и аккаунт GitHub
для этого шага не требуются. Кандидаты, включая prealpha, выбираются явно.

```bash
release_output_dir=$(mktemp -d)
./install.sh --signed-release --tag "$release_tag" --output-parent "$release_output_dir"
```

При результате `RELEASE_ACQUIRED` используйте `directory` как каталог
проверенного комплекта, а `releaseLockSHA256` передайте рендереру
`tools/release/render-web-only.sh` через `--lock-sha256`. Передайте `--lock`
с путём к `release-lock.json` из этого каталога. Выполняйте рендер в чистом
checkout коммита `sourceSHA`, с `--profile` из результата получения и с
`--deployment-profile` целевого кластера. Профиль установки формирует
декларацию с закреплёнными источником, lock и версиями схем. Подготовка
профиля и параметры рендера описаны в [инструкции переносимой установки](../runbooks/portable-install.md#render-и-применение).

Для первой установки с новой базой передайте renderer файл
`--authority-registry-configuration` с начальной ревизией каталога
полномочий `{"schema":"kodex.authority-registry/v1","source_revision":1}`.
Сохраните этот вход вместе с профилем установки для будущих обновлений.
Перед `apply` подготовьте конфигурацию выбранного провайдера моделей и
материализуйте его начальный доступ с `--provider-mode configured`.
Если этих метаданных нет, `apply` останавливается после предварительной
проверки. Установка без заданного провайдера отслеживается в
[#2264](https://github.com/codex-k8s/kodex/issues/2264).

Для preflight и установки добавьте к штатной команде `--portable-release`
параметры `--signed-tag "$release_tag" --signed-bundle "$release_bundle"`,
где `release_bundle` содержит абсолютный путь из `directory`. Установщик
перепроверит подпись, точную ссылку тега, совпадение источника, lock, версий
схем и закреплённых образов в снимке рендера до записи в Kubernetes.
Установочные параметры и зависимости кластера задаёт его оператор.

### Официальные образы и сборки форков

Официальный выпуск публикует образы под `ghcr.io/codex-k8s/kodex/`
и проверяет анонимное чтение каждого дайджеста до публикации манифеста.
Подписанный манифест закрепляет байты `release-lock.json`. Для установки
с зеркала настройте перенаправление чтения образов по исходным ссылкам
с сохранением дайджестов и доверия TLS. Подписанный lock остаётся побайтно
прежним.

Публикацию в официальный GHCR выполняет workflow
[Публикация официальных образов в GHCR](../../.github/workflows/publish-official-oci.yml)
из `main` в окружении `production-build`. Запускайте его от имени владельца,
зарегистрированного в `KODEX_BUILD_OWNER_ACTOR_ID`. Токен workflow получает
право записи в пакеты на время выполнения. Ключ подписи остаётся у издателя.
Заранее подготовьте отдельный черновик GitHub Release на подписанном
аннотированном теге и OCI layouts с локальным тегом `pinned` по одному
подкаталогу на образ. Lock должен закреплять точный исходный коммит, полный
набор образов и конечные ссылки GHCR.

```bash
python3 -B tools/release/publish-official-oci.py prepare --tag "$release_tag" \
  --oci-root "$oci_layout_root" --regctl "$regctl" --lock "$ghcr_lock" \
  --output "$staging_directory"
gh release upload "$release_tag" "$staging_directory"/oci-staging-* --repo codex-k8s/kodex
```

Передайте в workflow точные тег, ID черновика и SHA-256 файла
`oci-staging-index.json` из результата подготовки. При частичном переносе
повторите запуск с тем же входом. Уже опубликованные дайджесты перечитываются,
а несовпадение блокирует запись под существующим тегом. После успешного
запуска проверьте публичную видимость пакетов и анонимное чтение образов.
Удалите только временные `oci-staging-*` из черновика, приложите три проверенных
подписанных файла и опубликуйте выпуск.

Организация может поддерживать собственный форк и собирать его в своём CI.
Проверьте исходный тег Kodex, перенесите изменения, проверьте сборку и подпишите
собственный неизменяемый тег. Запускайте `tools/release/build-release.sh`
на точном коммите этого тега. Передайте адрес записи в реестр через
`--registry-push`, адрес чтения для узлов через `--node-pull` и префикс
репозиториев образов через `--repository-prefix`. CI хранит закрытый ключ и
доступ на запись у себя. Для обнаружения и проверки выпусков форка в Kodex
нужны настраиваемый источник и доверенный ключ этой организации, см.
[#2480](https://github.com/codex-k8s/kodex/issues/2480).

### Профиль установки при обновлении

Готовьте рендер нового выпуска из сохранённых входов действующей установки.
Используйте прежний `--deployment-profile` и операторские параметры входа,
OIDC, ingress, сети и хранилища. Предыдущий подтверждённый рендер и его
квитанция остаются исходными данными процедуры подготовки. Новый Git-тег
закрепляет выпуск. Параметры инсталляции остаются в профиле оператора.

Способы настройки OIDC и TLS выбираются независимо. Для внешнего OIDC
сохраните issuer, ссылки на JWKS и endpoints, audience, параметры подключения
и доверенную CA. При TLS на внешнем прокси сохраните HTTPS origin для
браузера, цепочку точных trusted proxy CIDR и доступ прокси к HTTP-входу
установки. При управляемом TLS сохраните настройки ingress, issuer
сертификатов и используемые имена. Дополнительное имя для восстановления
TLS в `--control-tls-recovery-host` добавляется в сертификат. Два самостоятельных
адреса входа с собственными OAuth callback отслеживаются в
[#2264](https://github.com/codex-k8s/kodex/issues/2264).

Сохраните выбранные профили хранилища и антивирусной проверки, подключение
моделей, наблюдаемость и штатные источники секретов. Сверьте эти параметры
в новом рендере перед включением обслуживания. После применения проверьте
вход через используемые адреса и, если работа ждала в очереди, её продолжение
после снятия обслуживания.

### Доступ к публичному реестру образов

Для выпуска, образы которого доступны без учётной записи, при подготовке
материалов установки передайте `--release-registry-anonymous` в
`tools/install/generate-material.sh`. Установщик подготовит `{"auths":{}}`
для `config.json` секрета `release-artifact-materializer-source`. Если реестр
требует входа, передайте `--release-registry-username-file` и
`--release-registry-password-file` для точного хоста источника из release
lock. Отсутствующий файл или неверная запись приводят к отказу.

В обоих случаях задача читает образы по закреплённым дайджестам через HTTPS и
сверяет результат копирования во внутреннем реестре. Для записи во внутренний
реестр по-прежнему требуются его учётные данные и mTLS.
Если в release lock задан `ghcr.io`, рендер также разрешает точный HTTPS-хост
`pkg-containers.githubusercontent.com`, на который GHCR перенаправляет
скачивание слоёв.

### Подготовка артефактов издателем

Для выпуска, который меняет образ издателя полномочий, добавьте к штатной
команде `tools/release/build-release.sh` параметр
`--authority-build-directory "$authority_build_directory"`. Укажите новый
абсолютный путь, `--repository-prefix kodex` и `--node-pull registry.local.kodex`
или `--node-pull kodex-image-registry-pull.kodex-system.svc.cluster.local`.
Выбранный адрес должен отвечать на узлах установки.

Сборка выгружает `internal-rpc-authority.oci.tar` и `build.json` из того же
графа BuildKit, из которого публикуется образ в реестре выпуска. Перед выдачей
`release-lock.json` скрипт проверяет OCI-архив штатным проверяющим инструментом
с дайджестом образа из BuildKit. Несовпадение закрывает сборку выпуска. Записи
о допуске, публикации для штатной процедуры издателя и проверке образа на узлах
появляются только в самой процедуре. Перед применением обновления передайте
полученную пару файлов в штатный порядок допуска образа издателя. [Процедура доставки](model-discovery-authority-delivery-2139.md). Подготовленный render должен
закреплять образ с тем же точным адресом и дайджестом.

На рабочем месте издателя выполните команду в доверенном клоне Kodex,
где есть точный локальный тег версии. Используйте `release-lock.json` от
сборки этого коммита и сохранённый SHA-256 lock. Закрытый ключ Ed25519 в
формате PEM хранится в отдельном файле с правами `0600`. Укажите SHA-256
публичного ключа SPKI DER из доверенной конфигурации издателя.

```bash
node tools/release/check-update.mjs prepare --tag v0.1.0-rc.1 \
  --release-lock release-lock.json --release-lock-sha256 "$release_lock_sha" \
  --private-key "$release_signer_key_path" --signer-sha256 "$release_signer_sha" \
  --output-parent "$release_output_dir"
```

Создайте выходной родительский каталог с правами `0700` заранее. При
результате `RELEASE_ASSETS_PREPARED` поле `directory` указывает на новый
подкаталог с `release-manifest.json`, `release-manifest.sig` и точной копией
`release-lock.json`. Команда сверяет версии схемы с миграциями в дереве
коммита, проверяет три файла штатным читателем и перечитывает ссылку тега.
Повтор создаёт отдельный
каталог. Для выпуска приложите все три файла к GitHub Release с этим тегом.
Закрытый ключ остаётся у издателя. Храните резервную копию ключа в защищённом
хранилище издателя. Для плановой смены ключа сначала доставьте обновлённый
установщик с новым закреплённым открытым ключом, затем публикуйте выпуски с
новой подписью. Ключ из скачанного комплекта сам по себе не является
источником доверия.

## Периодическое обнаружение релиза

Команда `record` использует тот же источник и валидатор, что `poll`.
Она публикует результат в `update-check-status.json` в отдельном локальном
каталоге с правами `0700`. Установка, переключение канала на платформе и
допуск изменений выполняются отдельными командами. Для текущей проверки
нужны Node.js, Git, `flock` из util-linux и штатный валидатор release lock.

### Подтверждение установленной версии

Если точный тег установки ещё неизвестен, снимите профиль и текущие версии
трёх схем штатной командой чтения. Для этого используется отдельный kubeconfig
оператора установки с доступом к готовым компонентам и локальным PostgreSQL
socket. У пользователя расписания остаётся доступ только к снимку и своей
проекции результата.

```bash
snapshot_dir=$(mktemp -d)
installation_snapshot="$snapshot_dir/installation-release.json"
python3 -B tools/install/capture_release_installation.py \
  --kubeconfig "$installation_kubeconfig" --context "$installation_context" \
  --cluster-uid "$cluster_uid" --namespace-uid "$namespace_uid" \
  --output "$installation_snapshot"
```

Команда подтверждает готовность и одинаковый профиль компонентов, дважды
сверяет головы схем и проверяет те же UID и ревизии объектов. Снимок получает
фактические версии из PostgreSQL и `tag: null`. Повтор с совпадающими
байтами использует тот же файл. При неизвестном установленном теге статус
кандидата будет `INSTALLED_VERSION_UNKNOWN`.

Для сохранения подтверждённого тега выполните штатное чтение результата
установки или обновления и подготовьте приватный JSON-файл с правами `0600`.
Укажите точный тег, каталог с тремя исходными подписанными артефактами,
публичный ключ с доверенным SHA-256 и сохранённый рендер с его SHA-256.
Поддерживаются подписанные выпуски с точным тегом Git.

```json
{
  "tag": "v0.1.0-rc.1",
  "directory": "/path/to/verified-release-assets",
  "publicKey": "/path/to/release-key.pem",
  "signerSHA256": "<sha256-публичного-ключа-SPKI>",
  "render": "/path/to/installed-render.yaml",
  "renderSHA256": "<sha256-рендера>"
}
```

Повторите команду снятия состояния с `--release-evidence "$evidence_file"`
и новым `--output`. Если прежнее штатное чтение использует bootstrap-квитанцию,
передайте те же `--bootstrap-completion-receipt`,
`--bootstrap-completion-sha256` и при необходимости
`--allow-reconciled-bootstrap-completion`. Команда проверяет подпись и lock,
совпадение рендера с действующей установкой, готовые образы и актуальные схемы.
При расхождении подтверждённый тег не записывается. Такой случай возможен
после отдельного обновления компонента. Для проверки релизов можно использовать
обычный снимок с фактическими схемами и неизвестным тегом. После подтверждения
нового снимка укажите его путь в конфигурации расписания.

### Запуск проверки релизов

```bash
node tools/release/check-update.mjs record --channel stable \
  --public-key release-key.pem --signer-sha256 "$release_signer_sha" \
  --installed "$installation_snapshot" --state-dir "$update_state_dir"

node tools/release/check-update.mjs status --channel stable \
  --signer-sha256 "$release_signer_sha" \
  --installed "$installation_snapshot" --state-dir "$update_state_dir"
```

Файл сохраняет время последней завершённой проверки, установленный тег
и, при успешной проверке, точный тег кандидата, его source SHA и SHA-256
релизного lock. Ошибка проверки записывается безопасным кодом, команда
возвращает ненулевой статус. При смене канала, ключа или установочного снимка
чтение возвращает `CONFIGURATION_CHANGED`. После двух часов без результата
выдаётся `STALE_CHECK`. Неудачная, устаревшая или относящаяся к прежней
конфигурации проверка не показывает кандидата. Параллельный запуск в том же
каталоге отклоняется до запроса к GitHub, чтение доступно во время проверки.

Для Linux с пользовательским менеджером systemd в комплект входят
`tools/release/systemd/kodex-update-check.service` и
`tools/release/systemd/kodex-update-check.timer`. Таймер запускается
раз в час со случайной задержкой до пяти минут и выполняет пропущенную
проверку при следующей активации. Если пользовательский менеджер останавливается
после выхода пользователя, проверки возобновятся при его следующем запуске.
[Документация systemd.timer](https://www.freedesktop.org/software/systemd/man/latest/systemd.timer.html)

Для настройки на узле оператора подготовить каталог статуса и положить
юниты в `~/.config/systemd/user/`. Файл `~/.config/kodex/release-update.env`
содержит абсолютные пути и параметры конкретной установки.
Для официального источника в `KODEX_UPDATE_PUBLIC_KEY` укажите файл
`tools/release/publisher-key.pem` из доверенной поставки. Его отпечаток для
`KODEX_UPDATE_SIGNER_SHA256` вычисляется командой
`openssl pkey -pubin -in tools/release/publisher-key.pem -outform DER | sha256sum`.

```dotenv
KODEX_UPDATE_NODE=/usr/bin/node
KODEX_UPDATE_SCRIPT=/opt/kodex/tools/release/check-update.mjs
KODEX_UPDATE_CHANNEL=stable
KODEX_UPDATE_PUBLIC_KEY=/path/to/release-key.pem
KODEX_UPDATE_SIGNER_SHA256=<sha256-публичного-ключа-SPKI>
KODEX_UPDATE_INSTALLED=/path/to/installation-release.json
KODEX_UPDATE_STATE_DIR=/path/to/private-status-directory
```

После размещения файлов проверить расписание командой
`systemctl --user list-timers kodex-update-check.timer` и выполнить
первую проверку вручную.

```bash
systemctl --user daemon-reload
systemctl --user enable --now kodex-update-check.timer
systemctl --user list-timers kodex-update-check.timer
systemctl --user start kodex-update-check.service
```

Команда `status` позволяет проверить результат первой и последующих
проверок без нового запроса к GitHub. Чтобы остановить опрос и сохранить
результат, использовать `systemctl --user disable --now kodex-update-check.timer`.

### Раздел «Обновления» в администрировании

Для показа результата в браузере включите публикацию на той же установке,
где работает расписание. В `kodex-system` создайте именованный ConfigMap
и узкую роль из `tools/release/kubernetes/release-update-status.yaml`.
Привяжите роль к выделенной идентичности оператора проверки.

```bash
kubectl --kubeconfig "$operator_kubeconfig" --context "$installation_context" \
  apply -f tools/release/kubernetes/release-update-status.yaml
kubectl --kubeconfig "$operator_kubeconfig" --context "$installation_context" \
  -n kodex-system create rolebinding kodex-release-update-observer \
  --role kodex-release-update-observer --user "$release_check_identity"
kubectl --kubeconfig "$operator_kubeconfig" --context "$installation_context" \
  -n kodex-system get configmap kodex-release-update-status -o jsonpath='{.metadata.uid}'
```

Создайте файл цели с режимом `0600` от имени пользователя расписания. Укажите его абсолютный путь
в `KODEX_UPDATE_STATUS_TARGET` файла `release-update.env`. Контекст относится
к отдельному kubeconfig для идентичности проверки. Запись разрешена только
в привязанный объект. Реквизиты остаются в kubeconfig.

```json
{
  "kubeconfig": "/path/to/release-check.kubeconfig",
  "context": "kodex-installation",
  "configMapUID": "<uid-existing-configmap>"
}
```

Откройте «Администрирование» и запустите
`systemctl --user start kodex-update-check.service`. Карточка обновится в
открытом браузерном сеансе после того, как проекция ConfigMap станет
доступна в обслуживающем Control Plane. Время зависит от доставки тома
Kubernetes и очередной сверки WebSocket. Повтор одинакового результата
сохраняет текущую карточку без дополнительных браузерных запросов.
[Обновляемые монтирования ConfigMap](https://kubernetes.io/docs/concepts/configuration/configmap/#mounted-configmaps-are-updated-automatically)

При открытии страницы используется `GET /api/v1/administration`.
Далее gateway запрашивает узкое наблюдение тем же
`PlatformQueryService.GetAdministration` в проверенном контексте сессии.
Наблюдение работает только пока открыто «Администрирование».
Control Plane возвращает проекцию лишь после проверки
`organization.manage` для организации без ограничения отдельным проектом.
В объёме чтения только отметка времени, канал, две версии и код результата.
Kubernetes не вызывается из этого запроса. Для чтения авторитетен свежий
снимок файла, доменное событие не создаётся.

| Переход | Состояние в интерфейсе |
|---|---|
| Проверка ещё не публиковалась | Результата пока нет |
| Канал пуст или установленная версия актуальна | Подтверждённое состояние без кандидата |
| Проверен более новый релиз | Тег и результат сравнения профиля и схемы |
| Проверка источника завершилась ошибкой | Код состояния без кандидата |
| Файл повреждён либо недоступен | Результат недоступен |
| Результату больше двух часов или время впереди часов сервиса | Нужен свежий результат, прежние версии скрыты |

Публикация сравнивает UID, resourceVersion и время предыдущего наблюдения.
При успешном чтении источника команда повторно сверяет точные байты
установочного снимка. Смена снимка во время проверки скрывает сведения
о версиях до следующего результата.
При спорном ответе выполняется адресное чтение с проверкой опубликованных
байтов. Повторения записи после потерянного ответа нет. При удалении
ConfigMap новый UID нужно отдельно закрепить в файле цели. Для остановки
снимите расписание либо удалите настройку публикации, а для удаления
наблюдения уберите выделенный ConfigMap. Показ результата не включает
обслуживание и не запускает обновление.

### Локальная сверка релиза, снимка установки и квитанции

В разделе «Администрирование → Обновления» откройте «Проверить файлы релиза».
Карточка доступна с правом `organization.manage` на всю организацию.
Браузер читает выбранные файлы на устройстве пользователя. Для этой проверки
не нужны ключи оператора, доступ к кластеру и отправка файлов на сервер.

1. Сверьте тег из свежего отчёта. Если в отчёте нет кандидата или отчёт
   устарел, укажите ожидаемый тег вручную. Возьмите тег и полный SHA коммита
   из доверенного репозитория `codex-k8s/kodex`. Для аннотированного тега
   нужен SHA коммита, на который он указывает.
2. Укажите SHA коммита и выберите вместе `release-manifest.json` (до 8 КиБ),
   `release-manifest.sig` (64 байта) и `release-lock.json` (до 256 КиБ).
   Нажмите «Проверить подпись и файлы». Браузер проверит подпись Ed25519
   по закреплённому ключу издателя Kodex, тег, коммит, SHA-256 и состав
   файла `release-lock.json`. Если Web Crypto не поддерживает Ed25519,
   проверка завершится отказом.
3. Откройте «Сверить снимок установки» и выберите `installation-release.json`
   от оператора (до 8 КиБ). Снимок можно прочитать и отдельно, без комплекта
   релиза. Для сверки целостности укажите ожидаемый SHA-256 из отдельного
   результата `capture_release_installation.py` (поле `snapshotSHA256`).
   Без этого значения карточка покажет вычисленный SHA-256. Сверьте текущий
   тег, профиль и версии трёх схем.
4. После проверки подписи выберите канал, если его не задал свежий отчёт.
   В режиме автоматического выбора браузер сравнит номера версий для каналов
   `stable` и `rc`. Отметьте «Выпуск выбран по точному тегу» только для
   выбора с `--tag`. В этом режиме возможна и более старая версия. Нажмите
   «Сравнить с релизом». При различиях в профиле или схемах обратитесь
   к оператору за планом перехода.
5. Если оператор уже выполнил `stage`, отметьте «Сверить квитанцию подготовки».
   Выберите `stage-receipt.json` (до 8 КиБ), возьмите `receiptSHA256` и
   `releaseLockSHA256` из отдельно сохранённого результата `stage` и
   повторите сравнение. Для совпадения нужны те же канал, способ выбора,
   издатель, снимок установки и файлы релиза.

Свежий отчёт о кандидате позволяет сопоставить канал, теги и результат
сравнения, а для квитанции также время проверки. В отчёте нет хешей файлов
и версий отдельных схем. При изменении отчёта или истечении срока сведений
о кандидате выберите файлы заново. Сворачивание карточки проверки
очищает её локальные данные.

Браузер не сверяет актуальность снимка с работающей установкой, подпись
Git-тега, доступность образов и права на их применение. Совпадение данных
не разрешает обновление. Перед рендером оператор повторяет проверку
`verify-stage` в своём защищённом каталоге и получает проверенный файл
для рендера в порядке, описанном ниже.

### Сравнение образов и проверка файла для рендера

После проверки подписи откройте «Образы и входные данные выпуска».
В карточке видны точные ссылки с дайджестами всех компонентов,
`admission-tools` и `role-image-inputs`. Для входных данных ролей
приведены также SHA-256 исходных данных и содержимого.

Если у снимка установки подтверждён тег, откройте «Сравнить образы
с предыдущим выпуском». Выберите три исходных файла этого выпуска.
Из сохранённой у оператора декларации установки возьмите `source.sha`
и `release-lock.sha256`. Введите только эти два значения. Загружать
в браузер рендер, декларацию или ключи не требуется.

Нажмите «Проверить и сравнить образы». Карточка проверит подпись
предыдущего выпуска, тег, коммит, SHA-256 файла `release-lock.json`,
профиль и схемы. Раскройте изменившиеся позиции и сверьте обе ссылки.
Отдельно отмечаются смена пути при прежнем дайджесте и различия
в контрольных суммах входных данных ролей. Сравнение двух наборов
не подтверждает фактическую версию образов на узлах. После отдельного
обновления компонента запросите у оператора проверку текущей установки.

После совпадения квитанции подготовки доступно действие
«Сверить файл для рендера». Выберите выходной файл `verify-stage`
и нажмите «Сверить с подписанным выпуском». Карточка сверит SHA-256
точных байтов с подписанным значением. При расхождении отложите рендер.
Факт запуска команды, права доступа и соответствие файла рабочему пути
проверяет оператор. Порядок подготовки и применения остаётся прежним.

## Подготовка выбранного релиза оператором

После `status` со значением `SAME_SCHEMA_CANDIDATE` возьмите из его
`candidate` точные `tag`, `sourceSHA` и `releaseLockSHA256`. Подготовьте
личный выходной каталог с правами `0700` и выполните:

```bash
node tools/release/check-update.mjs stage --channel stable \
  --public-key release-key.pem --signer-sha256 "$release_signer_sha" \
  --installed installation-release.json --state-dir "$update_state_dir" \
  --candidate-tag "$release_tag" --candidate-source-sha "$release_source" \
  --candidate-lock-sha256 "$release_lock_sha" --output-parent "$release_output_dir"
```

Для выбранного RC укажите канал `rc`. Команда сверяет свежий отчёт с
прежними байтами установочного снимка, дважды читает старший тег канала
и проверяет скачанный манифест, подпись, совместимость и состав lock.
При смене выбранного релиза, профиля или установочного снимка повторите
`record` и выберите кандидата заново.

Успешный `UPDATE_CANDIDATE_STAGED` возвращает путь к новому приватному
каталогу с тремя исходными артефактами, файл `stage-receipt.json` и его
`receiptSHA256`. Сохраните этот SHA вместе с выбранным тегом, коммитом
и SHA релизного lock.
Квитанция закрепляет канал, ключ, установленную версию, дайджест входного
снимка, кандидата и дайджесты манифеста и подписи. Используйте только набор
с целой квитанцией и совпадающими дайджестами. При прерывании до фиксации
квитанции оставшийся каталог можно убрать. Повтор создаёт отдельный набор.

Перед рендером независимо перепроверьте выбранный набор. Возьмите
`staged_directory` и `stage_receipt_sha` из результата `stage`. Для
`verified_lock` укажите новый путь в принадлежащем оператору каталоге
с правами `0700`.

```bash
node tools/release/check-update.mjs verify-stage --channel stable \
  --public-key release-key.pem --signer-sha256 "$release_signer_sha" \
  --installed installation-release.json --directory "$staged_directory" \
  --stage-sha256 "$stage_receipt_sha" --candidate-tag "$release_tag" \
  --candidate-source-sha "$release_source" --candidate-lock-sha256 "$release_lock_sha" \
  --output-lock "$verified_lock"
```

Для RC повторите канал `rc`. Команда работает с локальными файлами,
проверяет исходный снимок установки, выбранный канал и версию,
подпись манифеста и дайджесты трёх артефактов. При `UPDATE_STAGE_VERIFIED`
используйте `--lock "$verified_lock" --lock-sha256 "$release_lock_sha"`
в штатном рендере. Для повторной проверки укажите новый выходной файл,
а тот же подготовленный рендер проверяйте по его собственному SHA.
Изменившийся установочный снимок требует новой проверки `record` и
нового `stage`. Проверки кластера и фактическое применение выполняются
по разделу «Порядок». Проверка stable, RC и отклонённых кандидатов
входит в `make test-release-update-discovery`.

## Установка по точному тегу

Тег вида `vX.Y.Z` отображается как стабильный релиз. Остальные Git-теги
отображаются как кандидаты. Для выбора произвольного опубликованного тега
укажите полное имя через `--tag`. Для проверки кандидатов
используется канал `rc`. Плановая проверка без `--tag` по-прежнему выбирает
старший stable или RC по номеру версии.

```bash
node tools/release/check-update.mjs discover --channel rc --tag="$release_tag"
```

Передайте те же `--tag` и `--channel` в команды `record`, `status`, `stage`
и `verify-stage` из предыдущего раздела. Используйте отдельный приватный
каталог состояния для ручной проверки, чтобы сохранить результат расписания.
Укажите выбранный тег также через `--candidate-tag="$release_tag"`, а коммит
и SHA lock скопируйте из результата проверки.

Если файлы обновления переданы оператору отдельно, укажите `--bundle`
в командах `record` и `stage`. В приватном каталоге должны находиться
`release-manifest.json`, `release-manifest.sig` и `release-lock.json` от
сборки того же Git-тега. Установщик сверяет публичный Git ref до чтения
артефактов и после него. Подпись манифеста проверяется ключом из доверенной
конфигурации установки.

Ручной выбор допускает старший или младший тег при совпадении профиля
и голов схем. Если текущая версия неизвестна, решение о совместимости
опирается на снятый установочный снимок. Фактическое применение выполняет
штатный установщик по неизменённому порядку ниже, включая проверку каталога
PostgreSQL, режима обслуживания, закреплённой очереди и готовности.

## Порядок

1. Собрать полный совместимый release lock, сохранить текущие render/receipt,
   preimage и применимые backups. Подготовить новый render обычным renderer и
   явный profile с точными pins. Проверить plan до mutations.
2. Выполнить локальный `bootstrap_upgrade.py prepare --profile ...
   --previous-render ... --target-render ... --output ...` в private0700
   каталоге. Он сохраняет все пять прежних Job specs, включая старые image refs.
   Различия bootstrap command/args/env/volumes/identity отклоняются. Единственная
   нормализация — уже поддержанные значения migration backoff0/2 при сравнении;
   в выходе остаётся исходный spec, а не изменённый Job.
   Prepare также создаёт декларации Job `release-materializer-<source-sha>`
   и immutable ConfigMap его скрипта. Recipe SHA256 закрепляет release lock,
   Job и скрипт. SHA источника совпадает с областью promotion tags.
3. До rollout выполнить `bootstrap_upgrade.py capture --render ...
   --previous-render ... --target-render ... --previous-receipt ...
   --previous-receipt-sha256 ... --kubeconfig ... --context ... --output ...`. Capture проверяет
   точные байты выхода prepare, заново материализует его из тех же двух
   исходных render и записывает SHA256 подготовленного render. Затем сверяет
   прежний receipt, cluster/namespace UID, Job identities/spec, schema heads,
   native catalog proof и повторное чтение. Он не создаёт Job/Pod и не исполняет
   `up`. Job, удалённый по TTL, допускается только по подлинному pinned receipt.
4. Использовать stock `deploy-platform.sh --mode upgrade` с подготовленным
   render и новым `--bootstrap-completion-receipt`, точным
   `--bootstrap-completion-sha256`, явным
   `--allow-reconciled-bootstrap-completion` и остальными параметрами установки.
   `verify-apply` заново проверяет receipt, SHA256 всего подготовленного render
   и native schema до первой mutation. Если передана квитанция, подготовка
   admission, apply, resume и readback используют тот же приватный снимок
   render, который проверила их точка входа.
   Registry и Deployment publisher сверяются с этим снимком до записи.
   Смена образа publisher выполняется штатной процедурой
   `tools/release/authority-publisher-image.mjs`. Подготовленный render
   должен закреплять уже действующие registry data, rotation markers и spec
   publisher.
   До записи rollout и непосредственно перед запуском проверяются выбранный
   Job, его script ConfigMap и завершение прежних materializer writers.
   Повтор одного release использует прежний Job. Другая recipe для того же SHA,
   конфликт script ConfigMap или неподтверждённое завершение прежнего writer
   закрывают допуск. Прежний Job и его скрипт остаются в истории.
   Сохраняйте Job и его script ConfigMap, пока используется соответствующий
   release source. Если Job удалён вне установщика, перед повтором вручную
   сверьте публикацию артефактов в registry.
   Все пять bootstrap Jobs пропускаются; штатный materializer и остальные
   rollout/readback gates остаются обязательными.
5. Проверить actual CRI digests, readiness, данные и функции. Сохранить новый
   render/receipt для следующего обновления; повторный readback не выдаёт
   нового migration Job UID и не пересоздаёт завершённые effects.

## Обновление с ожидающей очередью

Для подготовленного обновления образов с той же схемой в «Администрировании»
включите режим обслуживания. Дождитесь завершения активных запусков и открытых
согласований. Скопируйте число из поля «Версия режима для сверки очереди».
При автоматизации это поле `maintenance.version` в авторизованном
`GET /api/v1/administration`. Возьмите версию схемы Control Plane из
закреплённого снимка установки.
Подготовьте приватный каталог с правами `0700` для квитанции. В качестве
`prepared_sha` используйте SHA-256 подготовленного рендера из шага 2.

```bash
python3 tools/install/installation_parked_queue.py capture \
  --context "$context" --kubeconfig "$kubeconfig" \
  --cluster-uid "$cluster_uid" --namespace-uid "$namespace_uid" \
  --schema-head "$schema_head" --maintenance-version "$maintenance_version" \
  --render-sha256 "$prepared_sha" --receipt "$queue_receipt"
```

Сохраните `receiptSHA256` как `queue_sha`. При штатном
`portable-release.sh --mode upgrade` из «Порядка» передайте закреплённые
`--kubeconfig "$kubeconfig" --context "$context"`,
`--expected-cluster-uid "$cluster_uid" --expected-installation-namespace "$namespace_uid"`
и `--parked-queue-receipt "$queue_receipt" --parked-queue-sha256 "$queue_sha"`.
Установщик сохраняет квитанцию и её SHA в каталоге preimage, проверяет версию
режима и очередь перед каждой фазой и повторяет проверку после готовности.
Квитанция содержит число ожидающих запусков и дайджест их графа. Содержимое
задач и сообщений остаётся в PostgreSQL.

Дождитесь `PARKED_QUEUE_VERIFIED` после итоговой готовности и выключите режим
обслуживания из администрирования. В ожидающем запуске должна продолжиться
первая попытка. Если установка прервалась, оставьте обслуживание включённым
и проверьте готовность из сохранённой попытки. Используйте тот же каталог
preimage, исходный SHA подготовленного рендера, kubeconfig и обе UID:

```bash
./install.sh --portable-release --mode readback \
  --readback-upgrade-from "$preimage" --render-sha256 "$prepared_sha" \
  --context "$context" --kubeconfig "$kubeconfig" \
  --expected-cluster-uid "$cluster_uid" --expected-installation-namespace "$namespace_uid"
```

Для проверки используются сохранённые render, bootstrap-квитанция и
квитанция очереди со своими SHA-256. Сохраните параметры вспомогательных
профилей, если они были явно переданы при применении. Файл
`upgrade-started.sha256` означает, что запись могла начаться. Успех требует
фактической готовности выбранного релиза и той же очереди в том же режиме
обслуживания. Операция чтения не создаёт установочные Job. Если сохранённая
попытка относится к прежнему формату без `bootstrap-completion-input.sha256`,
передайте прежние render, bootstrap-квитанцию и квитанцию очереди обычными
аргументами режима `readback` с их исходными SHA-256.

Ошибка готовности либо расхождение очереди оставляют режим обслуживания
включённым. Уточните фактическое состояние перед новым применением. Для смены
схемы действует отдельный порядок forward-миграции.

## Жизненный цикл и границы

| Переход | Полномочия и authoritative source | Результат / отказ |
| --- | --- | --- |
| prepare | Operator + Git-managed exact profile и два render | Новый render сохраняет пять прежних effects; mismatch закрыто отклоняется, API вызовов нет |
| capture | Оба исходных render + прежний pinned completion + текущие Kubernetes UID/spec и native SQL catalog | Новый `SAME_SCHEMA_IMAGE_UPGRADE` receipt сохраняет исходные Job UID/timestamps и закрепляет подготовленный render; только чтение |
| verify/apply | Stock operator lifecycle + новый receipt/profile, свежий native proof и точная пара registry/publisher | Bootstrap не повторяется; пара authority остаётся в области записи штатной ротации |
| materializer | Release source, immutable recipe и текущие Job/Pod identities | Точный Job запускается либо используется повторно. Прежний незавершённый writer или конфликт того же source останавливают rollout |
| TTL / повтор / второе обновление | Прежняя цепочка receipt, original cluster/namespace и fingerprints | Сохраняются те же effects; отсутствие доказательств не заменяется успехом |
| Drift / crash / неизвестный исход apply | Actual readback и сохранённый operation journal | Нет автоматического повторного apply либо новых bootstrap effects |

Для схемы `20261204000300` ручная проверка в одноразовой установке проходит
шаги prepare → capture → verify-apply с одинаковыми schema heads. Оба профиля
ACL проверяются после штатного bootstrap. Измените в одноразовой БД форму
схемы, права backup reader, состав последовательностей либо историю Goose
при прежнем head и повторите verify-apply. Ожидается отказ до rollout.

Квитанция закрепляет предыдущие receipt/render, текущие profile и подготовленный
render, а также native schema proof. Исходные Job UID сохраняются. Для квитанции
смены образов без `prepared_render_sha256` повторите capture из сохранённых
исходных render и предшествующей квитанции. Эта операция выполняется только
чтением. Forward migration сохраняет собственный формат квитанции.
Для старого подготовленного image upgrade с фиксированным именем materializer
повторите prepare и capture по исходным pins. Прежние квитанции bootstrap и
завершённые Jobs сохраняются. Fresh и forward профили используют фиксированное
имя своего materializer.

## Проверка и возврат

Для сверки уже завершённой schema051 используется операторский read-only
вход. Передайте приватные планы и журналы migration и API restore. После
каждого файла укажите SHA256 из сохранённой записи операции.

```sh
node tools/release/component-migration-archive.mjs CONTEXT /path/to/kubeconfig \
  /path/to/migration.json MIGRATION_PLAN_SHA256 \
  /path/to/migration.jsonl MIGRATION_JOURNAL_SHA256 \
  /path/to/api-restore.json RESTORE_PLAN_SHA256 \
  /path/to/api-restore.jsonl RESTORE_JOURNAL_SHA256
```

Сверка связывает исторический Job/Pod через ранее принятый terminal API
restore, текущие UID и spec Job/Service/Deployment, а также живой каталог
PostgreSQL. Замена PostgreSQL Pod допускается при прежних StatefulSet и
backend identity. Новый Pod фиксируется на всё чтение. Текущий Job должен
ещё присутствовать в Kubernetes. Выход сохраняется в приватный файл и служит
исходным доказательством для отдельного допуска мигрированной установки.
Штатные apply и resume по-прежнему проверяют собственные квитанции и гейты.

Сводное наблюдение для установки, обновлявшейся отдельными миграциями,
выполняет `tools/release/component-migration-adoption.mjs CONTEXT KUBECONFIG
DOSSIER_PATH DOSSIER_SHA256`. В dossier с типом
`kodex.component-migration-adoption-inputs/v1` входят пары `path/sha256`
для `migrationPlan`, `migrationJournal`, `restorePlan`, `restoreJournal`,
`rotationPlan`, `rotationJournal` и `storageContext`. Все входы читаются
как приватные operator files. Сверка заново наблюдает три schema heads,
authority110, привязку к PVC/PV до инцидента и право artifact-retention.
Выход хранит отдельно декларацию текущего installation ConfigMap и живые
schema heads, а также точные исторические Job/Pod, источник миграции и
terminal hashes. Storage proof относится к data-томам PostgreSQL control-plane.
Приём bootstrap-квитанций сохраняет исходные пять строк отдельно от этой
сверки. Разрешение rollout выдаётся штатными гейтами установки.

```sh
python3 -B tools/install/bootstrap_migration_custody.py \
  --context CONTEXT --kubeconfig /path/to/kubeconfig \
  --previous-render /path/to/original.yaml --previous-render-sha256 ORIGINAL_RENDER_SHA256 \
  --previous-receipt /path/to/original.json --previous-receipt-sha256 ORIGINAL_RECEIPT_SHA256 \
  --dossier /path/to/dossier.json --dossier-sha256 DOSSIER_SHA256 \
  --output /private/custody.json
```

Команда создаёт новый файл в приватном каталоге. Сохраняются прежние Job UID,
архивная декларация, текущая декларация и наблюдённые schema heads. Формат
`kodex.bootstrap-migration-custody/v2` предназначен для проверяемого
предобраза. В нём записаны отдельные дайджесты каталога БД и устойчивой
идентичности authority. Последний сохраняет связи с owner, registry, publisher
и backend БД и позволяет сравнивать повторно наблюдённое состояние при изменении
времени наблюдения и числа уже ответивших optional readers. Для повторной
сверки укажите `--expected-custody` и `--expected-custody-sha256` прежнего
снимка, а в `--output` новый файл.
Перед подачей rollout установщик запрашивает собственный допуск.

Для read-only проверки конкретного нового релиза запустите
`tools/install/bootstrap_migration_adoption.py` с точными `--context` и
`--kubeconfig`. Передайте файлы `--archive-render`, `--archive-receipt`,
`--expected-custody`, `--target-render` и `--dossier` вместе с их SHA256.
Укажите в `--release-lock` полный lock нового OpenCode-релиза. Команда
проверяет его хеш из манифеста, schema heads и digest образа materializer
штатным валидатором поставки.
Команда сверит три фактические схемы, пять исторических Job, действующую
authority и materializer нового релиза. В приватном `--output` будут хеш
подготовленного манифеста и хеши декларации установки до и после перехода.
План имеет `apply_granted=false` и предназначен для проверки перед rollout.

Для подготовки к обновлению повторите команду с теми же закреплёнными входами
и укажите `--verified-plan`, `--verified-plan-sha256` и новый приватный
`--capsule-directory`. Записываются `render.yaml` и `receipt.json`. Квитанция
содержит пять исходных Job, хеш полного render и привязку к архиву миграции.
Команда повторно читает фактическую схему и текущий стенд до выдачи файлов.

Передайте файлы и объявленные SHA256 в штатный запуск
`portable-release.sh --mode upgrade`. Укажите `--bootstrap-completion-receipt`,
`--bootstrap-completion-sha256`, `--allow-reconciled-bootstrap-completion` и
`--migration-adoption-dossier`. Для этого перехода обязательны явные
`--context` и `--kubeconfig`.

| Переход | Live preconditions | Результат |
| --- | --- | --- |
| Begin | Исходные UID установки, API Service и Deployment, прежний либо точный целевой spec каждого объекта, прежние schema/authority/storage и все пять bootstrap-квитанций | Допуск штатных этапов rollout. Неизвестное состояние закрывает допуск |
| Commit | После чтения БД и архива подтверждены готовность всех controllers, завершение materializer, UID и resourceVersion прежней установки | Один JSON CAS обновляет декларацию установки |
| После потерянного ответа | Повторно проверены новая декларация, весь render, API readiness и источники сохранности | Фиксируется подтверждённый результат либо закрытый отказ для сверки |
| Повтор завершённого обновления | Фактическая декларация и обслуживающий API соответствуют целевому релизу | Выполняется readback без повторной подачи Job |

Сверка PostgreSQL закрепляет базу, StatefulSet и том. Замена Pod того же
StatefulSet допустима при том же backend и неизменном каталоге. Отдельный
readback сравнивает текущие Service и Deployment с закреплёнными состояниями и
проверяет происхождение миграционного Job. Перед продолжением после дрейфа
объекта за пределы двух состояний нужен авторитетный readback.

`python3 -B tools/install/test_bootstrap_image_upgrade.py` проверяет сохранение
всех пяти identities, TTL, два последовательных обновления, native proof,
подмену render/spec/receipt/UID/schema/source и late replacement. Проверка schema051
вызывает штатный JS-валидатор и отклоняет неподтверждённый ART050 и дрейф
каталога или прав backup-reader. Контур включён в
`make test-web-only-release`; прежние forward/fresh suites сохраняются.

Локальный synthetic контракт не доказывает успешного установленного обновления.
Старый image безопасен для возврата только после отдельной проверки API/schema/
data compatibility. Этот профиль не выполняет downgrade БД, не выдаёт restore
acceptance и не заменяет functional smoke нового immutable release.
