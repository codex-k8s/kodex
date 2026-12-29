---
id: OPS-NODE-RUNNER-CACHE-1977
title: Адресная очистка воспроизводимого runner cache узлов
type: operations
status: approved
owner: sre
version: 1.0.0
updated: 2026-11-17
---

# Граница операции

Issue #1977, связанная доступность личного контура #2145. Инструмент
`tools/dev/node-runner-cache.py` обслуживает только два узла `k3d-kodex`.
Оператор передаёт kubeconfig/context, ожидаемый cluster UID и exact helper
`tools/dev/installation-runtime` с SHA256 и clean VCS provenance того же source.
Данные, PVC, registry objects и контейнеры в удаление не входят.

Helper собирается из отдельного чистого checkout с `.git`-каталогом:
`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=true` в его module.
Перед plan проверяются `go version -m` (exact revision, modified=false) и
отсутствие ELF interpreter. Закреплённый Go не обнаруживает `.git`-файл worktree;
отсутствующая provenance закрыто отклоняется и не заменяется переданным SHA.

| Шаг | Проверки | Эффект |
| --- | --- | --- |
| Plan | Cluster/node UID, Docker container ID/cluster label, текущие workload refs и все aliases | Private план и временный проверенный helper; без image deletion |
| Export | Exact ref из плана, manifest/config/layer graph linux/amd64 | Новый owned0600 OCI, fsync файла/каталога и hash каждого blob |
| Apply | Тот же source/helper/target, план не старше2h, все archives проверены | Свежий inventory перед image, exact target deletion и durable intent/ABSENT journal |
| Lost ACK | Нет положительного ABSENT | Остановка, readback и новый plan; blind replay запрещён |

Helper проверяет образы всех существующих контейнеров через `Containers.ListStream`.
Удаление возможно после штатного окончания потока из не более 4096 записей.
Ошибка чтения или неполный список останавливают операцию до удаления. Отдельно защищены refs
нетерминальных Pods, Deployment/StatefulSet/DaemonSet, Jobs и
CronJobs, включая init/ephemeral spec и фактические imageID всех трёх статусов.
Factory/base pins сохраняются также по точным template annotations и двум
известным keys текущих подключённых image-admission ConfigMaps. Exact promoted
registry host выводится из `pullRegistryHost` только immutable Kodex-owned
system policy, подключённой текущим canonical control-plane Deployment в
`kodex-system`, и закрепляется в плане. Проектные ConfigMaps могут лишь
защищать digest; они не назначают deletion authority. Alias иного host сохраняет всю группу.
Canonical `:local-<sha256>` tag допускается только для того же exact target.
Env values и
полное содержимое ConfigMaps не читаются. Неизвестный alias сохраняет всю группу.
Атомарность Kubernetes create Pod и удаления image name не обещается:
containerd leases защищают занятый content; новый конкурентный consumer требует
обычного восстановления из registry/сохранённого archive.

Каждый режим получает `--kubectl`, `--kubeconfig`, `--context`, `--cluster-uid`,
`--helper`, `--helper-sha256`, `--plan`, `--archives`, `--journal`. После plan
оператор проверяет private bytes/SHA256; export/apply получают этот hash через
`--plan-sha256`. Каталог archives создаётся заранее с правами0700 и запасом
диска. Частичный archive не перезаписывается и не объявляется годным.

Возврат кеша: на выбранном узле выполнить `ctr -n k8s.io images import
--platform linux/amd64 --digests <archive>`, сверить manifest digest и вернуть
необходимые exact aliases из плана через `ctr images tag`. Это не rollback БД
и не supply-chain admission. Archives/journal сохраняются до installed приёмки;
global prune отсутствует.

`make test-node-runner-cache` использует synthetic OCI/metadata. Live export,
restore и DiskPressure recovery проверяются отдельно; unit PASS их не заменяет.
Context7 `/containerd/containerd/v2.2.1` подтверждает модель OCI descriptors;
flags дополнительно сверены с actual `ctr images export --help` containerd2.2.3.
Multi-platform index закрыто отклоняется: принимается полный linux/amd64 manifest.

## Мастер обслуживания узлов

В окне «Кэш исполнителя на узлах» укажите проверенный UID из записи
об установке, контекст, kubeconfig и новый личный каталог с правами 0700.
Мастер собирает проверяющую программу из чистой локальной ревизии без
скачивания зависимостей. Отсутствие зафиксированной ревизии останавливает шаг.

1. «Подготовить план» сначала вызывает `inspect` без установки программы.
   Сверьте оба UID и идентификаторы контейнеров. Только после подтверждения
   `plan` повторно проверяет отпечаток узлов, устанавливает программу и пишет
   `runner-cache.json` с отдельным отпечатком.
2. «Сохранить архивы OCI» показывает образы и проверяет отпечаток плана.
   После подтверждения дождитесь проверки новых архивов.
3. «Очистить кэш узлов» сначала проверяет архивы и наличие образов.
   Сверьте список перед подтверждением. Не удаляйте каталог после очистки.
4. После потери ответа откройте тот же этап и каталог, затем нажмите
   «Сверить результат». Режим `readback` проверяет программу, ссылки,
   дайджесты и, после экспорта, архивы. Он доступен и по окончании срока
   действия плана. Если сохранилась часть ссылок, составьте новый план
   в отдельном каталоге. Утрата программы или квитанции требует ручной
   сверки исходной установки.
