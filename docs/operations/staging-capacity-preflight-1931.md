---
id: OPS-DOC-STAGING-CAPACITY-1931
title: Проверка фактической ёмкости staging перед работой
type: operations
status: approved
owner: sre
version: 1.2.1
updated: 2026-12-28
---

# Проверка фактической ёмкости staging перед работой

Задача [#1931](https://github.com/codex-k8s/kodex/issues/1931): не допускать
новые сборки или модельные прогоны на основании одного `df /`, если данные
k3d/containerd и общий Go cache находятся на другой файловой системе.
Сбой доступности, точная причина роста и полнота PDLC оцениваются отдельно.
Этот инструмент ничего не удаляет и не восстанавливает автоматически.

## Проверка в мастере (#2531)

Откройте `./install.sh --desktop` → «Вход и сеть» → «Диагностика k3d» на
доверенном узле. Укажите контекст `k3d-kodex` и личный kubeconfig с правами
`0600`. Для проверки свободного места выберите «Свободное место». Перенесите
четыре UID из независимой ведомости установки. Введите ожидаемый рост и
запас в байтах. Не уменьшайте запас ниже 5 ГиБ. Нажмите «Для восстановления»
либо «Для ограниченной проверки» по описанным ниже критериям. Мастер
сверяет узлы и показывает для каждой файловой системы доступное место,
порог и остаток сверх порога после затрат и резерва. Место не выделяется.

Для остановленного Deployment в профиле `hot-reload` с `trusted-cluster`
выберите «Процессы вытесненных Pod». Нужны права чтения Kubernetes и доступ
к локальному Docker. Укажите отдельный личный каталог `0700` вне поставки,
Deployment и его UID, точный селектор вида `ключ=значение,ключ=значение`
и личный JSON-файл `0600`. Файл содержит список объектов с полями `name`,
`uid` и `nodeName`, как в `prove-k3d-evicted-pods.py`. Нажмите «Проверить
процессы». Только после двух проверок обоих узлов и повторной сверки состава
мастер покажет список проверенных Pod. При отказе проверьте доступ, состав
узлов и полноту списка. Результат не заменяет свежие проверки при
[очистке записей другого профиля](evicted-pod-metadata-recovery-2033.md).

## Узкий профиль и наблюдение

`tools/dev/staging-capacity-preflight.py` по умолчанию использует профиль
`recovery` и обслуживает только context
`k3d-kodex`, namespace `kodex-system` и два узла
`k3d-kodex-server-0`/`k3d-kodex-agent-0`. Обязательны заранее проверенные
UID namespace `kube-system` (cluster identity pin), namespace приложения и
обоих Node. Это pins существующей среды, не присвоение ей полномочий.
Context name сам по себе не доказывает cluster identity.

Один запуск выполняет десять GET: namespace identity до/после, Node identity и
conditions до/после, по одному kubelet `configz` и `stats/summary` каждого узла.
Каждый запрос ограничен 5 s, дочерний процесс — 8 s, вся последовательность —
90 s. Повторов и polling нет. Нужные права чтения выдаёт оператор существующей
identity; инструмент не создаёт Role, grant, Job и не меняет kubeconfig.
Недоступный node proxy или 403 означает FAIL, а не пропуск проверки.

Проверяются свежие (не старше 120 s) `availableBytes`/`capacityBytes`
отдельно для `node.fs` и `node.runtime.imageFs`. Сигналы берутся из фактического
`kubeletconfig`, без подстановки Linux defaults:

```text
recoveryFloor = ceil(evictionHard) + ceil(evictionMinimumReclaim)
availableBytes - budgetBytes > recoveryFloor + reserveBytes
```

Проценты вычисляются от capacity соответствующего FS с округлением вверх.
Отсутствующий ключ minimum reclaim в существующей карте означает штатный 0;
отсутствующая карта или hard signal закрыто отклоняются. Поддерживаются
проценты, целые bytes и положительные decimal/binary SI quantities. Иные
формы отклоняются. Отдельный `containerfs.available` в effective hard policy
либо relevant soft signal `nodefs.available`, `imagefs.available` или
`containerfs.available` не поддерживается этим hard-only двух-FS профилем и
приводит к FAIL. Soft threshold не игнорируется ради положительного прогноза;
для другого профиля нужен отдельный доказанный расчёт, а не изменение kubelet.

Budget и reserve задаются явно в bytes. Reserve не может быть меньше 5 GiB.
Budget покрывает совокупный максимальный рост от всей одновременно разрешённой
работы, включая промежуточные outputs и кэши. Он консервативно вычитается из
каждого FS каждого узла: совпадение capacity не доказывает разные устройства,
а shared filesystem не получает повторного разрешения на тот же запас.
`--budget-bytes 0` допустим только для наблюдения recovery, не как доказательство
допуска положительного объёма будущей работы. Нехватка модели/памяти/inodes и
другие admission-проверки остаются отдельными.

PASS требует Ready=True и DiskPressure=False у обоих узлов. Missing/Unknown,
дубликат signal, повреждённый JSON, замена Node/namespace, недоступная или
устаревшая stat дают FAIL. Отчёт содержит только UID, conditions, числовые
FS-показатели и ограниченные policy-поля; pod/PV contents, credentials, raw
`configz`/summary/stderr не выводятся.

### Как оценить место для замены базового образа

При обновлении BuildKit учтите и [проверку готовности](../../deploy/k8s/base/image-supply-chain/buildkit.yaml).
Она собирает и отправляет служебный образ. Каталог `/var/lib/buildkit` создаётся
заново в `emptyDir` каждого Pod. Он может находиться на другом разделе, чем
образы containerd. У двух разных узлов k3d каталоги kubelet могут использовать
одну файловую систему хоста.

1. Сверьте фактические тома и точки монтирования kubelet, containerd и реестра.
2. Для каждой одновременно прогреваемой реплики учтите скачанные слои,
   распаковку, рабочий снимок, кеш и временные файлы экспорта. Учтите
   дополнительные реплики на время замены и повторный старт старой реплики,
   если она ещё входит в требуемый состав. Не вычитайте ожидаемое освобождение
   старого кеша до его фактического удаления.
3. Сложите пиковый рост с расходами сборки, реестра, импорта и других работ на
   том же диске. При неизвестной верхней границе отложите обновление.
4. После вытеснения остановите новые операции. Сверьте журнал и фактические
   версии ресурсов, дождитесь снятия DiskPressure на обоих узлах и заново
   измерьте запас. Проверьте готовность сборщика и всех потребителей
   базового образа до возобновления запусков.

## Действия оператора

Перед сборкой оператор получает pins авторитетным readback именно разрешённой
среды и оценивает будущий budget. Пример формы вызова (значения переменных —
несекретные metadata, не credentials):

```bash
python3 tools/dev/staging-capacity-preflight.py \
  --kubeconfig "$KODEX_KUBECONFIG_FILE" \
  --expected-cluster-uid "$EXPECTED_CLUSTER_UID" \
  --expected-namespace-uid "$EXPECTED_NAMESPACE_UID" \
  --expected-server-node-uid "$EXPECTED_SERVER_NODE_UID" \
  --expected-agent-node-uid "$EXPECTED_AGENT_NODE_UID" \
  --budget-bytes "$FUTURE_WORK_BUDGET_BYTES" \
  --reserve-bytes 5368709120
```

С `--kubeconfig` каждый дочерний запрос использует указанный файл и context
`k3d-kodex`. Путь к файлу исключён из отчёта. При отсутствии аргумента
действуют стандартные правила выбора kubeconfig в kubectl.
[Правила выбора файла и context](https://kubernetes.io/docs/concepts/configuration/organize-cluster-access-kubeconfig/#merging-kubeconfig-files).

Приватный отчёт сохраняется как новый файл0600 в каталоге0700. Повторное
использование старого PASS после другой записи/очистки или перед новой работой
не допускается. Это preflight snapshot, **не атомарная reservation**: оператор
координирует параллельные работы и повторяет чтение после изменения фактов.
Все существующие owner gates и release readback сохраняются. CLI не подключён
скрытым образом ко всем build entrypoints и сам ничего не запускает.

## Отдельный ограниченный профиль QA

Для небольшой итерации на уже устойчиво работающем staging предусмотрен явный
`--profile bounded-qa`. Его результат имеет отдельную schema
`kodex.dev/staging-capacity-preflight/bounded-qa/v1`, scope
`BOUNDED_QA_CAPACITY_OBSERVATION` и `coversRecovery=false`.
Проверка `recovery` и её строгая формула остаются исходными.

Различие расчётов основано на официальном
[контракте Kubernetes minimum eviction reclaim](https://kubernetes.io/docs/concepts/scheduling-eviction/node-pressure-eviction/#minimum-eviction-reclaim):
minimum reclaim применяется после обнаружения дефицита ресурса. Ограниченный
профиль проверяет небольшой будущий рост здорового узла до hard threshold;
он не объявляет достигнутой цель восстановления после DiskPressure.
Context7 для этой задачи вернул `Invalid API key`; использована официальная документация.

Допуск ограничен одновременно следующими условиями:

- Те же context/namespace/четыре UID, свежие nodefs/imagefs и десять GET.
- Ready=True и DiskPressure=False сохраняются минимум шесть часов на каждом
  узле, также выдержан effective evictionPressureTransitionPeriod. Время
  последнего перехода не меняется между двумя чтениями conditions. Heartbeat
  может обновляться; missing/future/unknown transition закрыто отклоняется.
- Budget строго положителен и не превышает 2 GiB; reserve не меньше 5 GiB.
  Budget покрывает совокупный рост всей планируемой итерации и одновременно
  выполняемой разрешённой работы. Нулевой budget не допускается.
- Для **каждого** nodefs/imagefs:
  `availableBytes - budgetBytes > ceil(evictionHard) + reserveBytes`.
- Relevant soft thresholds и отдельный containerfs по-прежнему закрыто
  отклоняются. Расчёт не подставляет defaults и не меняет kubelet.

В отчёте сохраняются recoveryFloor и фактический запас относительно него,
включая отрицательное значение, и отдельный `recoveryTargetMetAfterBudget`.
PASS этого профиля не является recovery PASS, разрешением неограниченной сборки
или резервированием диска. Отчёт не подходит потребителю schema обычного recovery.

Перед запуском оператор фиксирует состав итерации и верхнюю границу её роста.
Для сборок промежуточные source/build/cache/OCI outputs размещаются в
ограниченной RAM-области; дисковый budget включает публикацию и node image pull.
При модельной проверке budget включает рабочие деревья, checkpoint/restore,
артефакты и журналы; одновременные исполнения дополнительно ограничиваются
имеющимся доступным запасом. Если верхняя граница не доказана либо превышает
2 GiB, этот профиль не подходит. Лимиты аккаунтов и модельные бюджеты не меняются.
После итерации выполняется readback; перед следующей работой нужен новый preflight.

Штатный Dockerfile control-plane выполняет компиляцию двух бинарей в одном
`RUN --mount=type=tmpfs,target=/tmp,size=4294967296`. GOCACHE и GOTMPDIR
направлены в этот временный mount; `-p=1`, GOMAXPROCS=2 и GOMEMLIMIT=768MiB
ограничивают параллелизм и целевой Go heap во время компиляции. GOMEMLIMIT
не является жёстким лимитом контейнера: перед сборкой отдельно проверяется RAM,
а внешний watchdog следит за свободной памятью и ростом файловых систем.
У завершённого build step сохраняются `/out` и необходимые предыдущие слои.
Build ENV не переносится в финальный runtime stage. RAM-mount и файлы кэша
принадлежат одной сборке и не разделяются с runtime-репликами.

Тот же build-only профиль применяется к `runtime-controller`,
`control-api-gateway`, `integration-gateway` и `session-archive`. Три бинаря
архивного worker собираются в одном RUN с общим временным кэшем; состав
финального образа, runtime USER/ENTRYPOINT и флаги версий сохраняются.
Компиляция самого `agent-runner` использует тот же временный RAM-кэш;
независимые стадии закреплённых инструментов сохраняют прежние cache keys.
`tools/dev/build-local-runner.sh` передаёт в BuildKit приватный контекст только
tracked inputs `services/jobs/agent-runner` и `libs/go` чистого exact HEAD.
NUL-список Git с точными родительскими каталогами и tar без рекурсивного обхода
сохраняют mode исходных файлов и каталогов,
который входит в provenance и COPY cache key. Извлечение `git archive` под
приватным umask меняло эти modes и инвалидировало тяжёлую установку инструментов;
фактическая сборка была остановлена watchdog до получения образа.
Рабочие env, `.git` и неотслеживаемые файлы в контекст не входят. Проверка
бинарного provenance по-прежнему сверяет исходный чистый worktree и весь OCI
до импорта на узлы; cache hit не пересобирается и проверяется тем же verifier.
Проверка каждого штатного образа выполняется последовательно с новым
preflight; успех сборки control-plane не является успехом остальных образов.

К стандартному вызову с точными UID, reserve и budget добавляется только
`--profile bounded-qa`. Возврат к стандартной проверке — убрать этот аргумент
либо явно указать `--profile recovery`; инфраструктурного rollback нет,
поскольку инструмент выполняет только чтение.

При FAIL сначала сохраняются safe metadata и статус фактически обслуживаемых
приложений. Для cold reproducible Go outputs применяется существующий
`tools/dev/local-go-build-cache.py`, отдельным разрешённым операторским действием:

```bash
python3 tools/dev/local-go-build-cache.py audit --profile shared \
  --minimum-age-hours 72 --output-plan "$PRIVATE_NEW_AUDIT_PLAN"
# После проверки exact нового плана, его fingerprint и разрешённого объёма:
python3 tools/dev/local-go-build-cache.py prune --profile shared \
  --minimum-age-hours 72 --plan "$PRIVATE_NEW_AUDIT_PLAN" \
  --expected-fingerprint "$VERIFIED_AUDIT_FINGERPRINT"
```

Никаких рекурсивных удалений, `docker system prune`, удаления образов/PV/backups,
модулей или исходников. Existing cleaner сверяет inode/owner/mode/nlink и все
времена каждого файла, ограничивает возраст плана и закрыто отклоняет drift.
Неизвестный результат prune не повторяется вслепую с тем же планом; сначала
readback и новый audit. Выбор отдельного возраста 24 h возможен только через
существующий явный профиль и новый план, а не изменение guard.

Закрытый профиль `kodex-personal-2145` выбирает отдельный сборочный кеш личного
контура. Он проходит те же age/inode/fingerprint проверки и не выбирает общий
`shared` кеш. Перед применением оператор проверяет отсутствие активных сборок
с этим кешем; результаты, логи, исходники, module cache и данные платформы
в отбор не входят. Аргумент с произвольным путём по-прежнему запрещён.

Если сборки остановлены и нужно освободить весь доступный объём кеша этого
профиля, укажи `--drain-idle-personal` вместо `--minimum-age-hours` в обеих
командах, `audit` и `prune`, с `--profile kodex-personal-2145`. Режим требует
каталог владельца с правами `0700` и отдельный проверенный план. В план могут
попасть свежие воспроизводимые результаты Go. Перед `prune` повторно проверь,
что кеш простаивает. Файл с изменившимися после аудита атрибутами пропускается.

После очистки недостаточно пересечь hard threshold. Например, при фактических
5% hard и 10% reclaim recovery target равен 15% capacity, до добавления reserve
и будущего budget. Затем нужно наблюдать штатное снятие DiskPressure kubelet:
`evictionPressureTransitionPeriod` читается из configz (для исследованной среды
5 m), но само ожидание 5 m не гарантирует recovery. После False отдельно
проверяются PostgreSQL/NATS/CP readiness, вход/renew/reconnect и точные старые
файлы/граф. Preflight PASS не заменяет эти проверки и не доказывает availability.

## Воспроизводимая проверка без кластера

```bash
make test-staging-capacity-preflight
```

Stdlib Python fixtures подменяют все subprocess-вызовы. Проверяются фактические
FS вместо host-root, hard+reclaim+reserve+budget и строгая граница, проценты/bytes,
UID drift, pressure/Unknown, stale/missing stats, timeout/403, fixed GET/context
и отсутствие raw metadata в результате. Это unit PASS, не staging acceptance.

Документация Kubernetes проверена через Context7 app connector:
[Node-pressure Eviction](https://kubernetes.io/docs/concepts/scheduling-eviction/node-pressure-eviction/)
и [Summary API](https://kubernetes.io/docs/reference/instrumentation/understand-psi-metrics/).
Исторический отказ другого Context7 route в Issue не переносится на текущую
успешную проверку. Kubelet thresholds, topology, TLS и identity не изменяются;
rollback инструмента не возвращает удалённые cache outputs и не затрагивает PV.
