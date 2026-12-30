---
id: OPS-ARTIFACT-ANTIVIRUS-1814
title: Серверный антивирусный допуск точных байтов файла
type: operation-plan
status: approved
owner: manager
version: 1.2.2
updated: 2026-12-30
---

# Допуск файлов — Issue #1814

Источник: одобренный план `OPS-MVP-COMPLETION-20261016`, пункт допуска
файлов; <https://github.com/codex-k8s/kodex/issues/1814>.
Единица изменения — backend Control Plane с принадлежащей ему конфигурацией.

## Диагностика недоступности сканера

По [#2582](https://github.com/codex-k8s/kodex/issues/2582) общая готовность
Control Plane и очистка хранилища сохраняются при отказе сканера. Защищённая
операция при обязательной проверке получает `ARTIFACT_SCANNER_UNAVAILABLE`.
Убедитесь, что в административном представлении доступны оба показателя.

- `scannerStatus` выводится из VERSION работающего clamd. Через шесть суток
  `READY` сменяется на `EXPIRING`. Свыше семи суток устанавливается `STALE`,
  при отклонении более чем на сутки вперёд — `FUTURE`. Отсутствие корректного
  ответа даёт `UNAVAILABLE`.
- `updaterStatus` отражает последнюю попытку FreshClam. При `CDN_BLOCKED`
  проверьте время следующей попытки и список разрешённых зеркал. `FAILED`
  означает иную ошибку, `STALE` — завершение без свежих сигнатур. Защищённый
  снимок старой установки может отсутствовать, тогда состояние `UNKNOWN`.
  Значения `UPDATED` и `CURRENT` относятся к базе на томе. Дождитесь загрузки
  на всех репликах, сверьте фактические версии и повторите проверку потоков.
  Смена версии при проверке требует нового прогона.

Переход выполняется полным применением профиля, включая Deployment, шаблон
обновлятора и обе ConfigMap. Обновление одной конфигурации старого сканера
сохраняет прежнюю команду и probes. Существующая база остаётся на исходном
томе. [Матрица и локальная проверка](../acceptance/clamav-infrastructure-2582.md)
описывают задержку загрузки, начальный отказ и ограничения контейнера.

## Сквозной путь

Пользовательский upload/avatar проходит существующие endpoint, gateway, RPC,
principal и owner preflight. Runtime completion проходит проверенные workload,
lease/fence/generation и свежую owner-транзакцию. Подготовка файла помощником
сохраняет существующие profile/plan/version/lease pins и durable content ledger.
Ни один из этих путей не принимает результат сканирования от пользователя.

После preflight точный bounded reader передаётся локальному CP-owned clamd
через Unix INSTREAM. Сканер проверяет свежесть и неизменность версии базы,
вычисляет SHA-256 и размер. Ошибка, отмена, превышение лимита или несовпадение
байтов не дают допуска. Put проверяет тот же digest/size. Отчёт сохраняется
атомарно с immutable object receipt и артефактом либо prepared ledger.
Новые worker, endpoint и bearer grants для сканирования не создаются.

`artifact_revision_content` — единственный источник доказательства AV:
engine/database, policy, timestamp, verdict связаны с уже имеющимися exact
object key/version/ETag/digest/size. Это не отдельная конкурирующая модель
состояния. Исторический `CLEAN` без доказательства не даёт download/bind/runtime
materialization: публичные и привилегированные чтения используют одинаковую
эффективную eligibility-проекцию. История и байты не переписываются. Повторная
проверенная загрузка создаёт новый artifact обычным upload-путём: она не
снимает карантин прежнего artifact и не меняет его bindings. Нужные привязки
обновляются штатно владельцем.

## Жизненный цикл

| Переход | Владелец и результат |
| --- | --- |
| Новый upload | Preflight, bounded AV вне owner transaction, exact Put, свежая authority/OCC/idempotency и один commit receipt/audit/event |
| Повтор upload | Сначала текущая authority и idempotency receipt; повтор не выдаёт старый непроверенный CLEAN |
| Runtime complete | Scan/Put вне transaction; commit только при живой exact lease и разрешённом полном graph transition |
| Prepared content | Scan до durable stage; STAGED/adoption требуют persisted proof, exact object и прежние source pins |
| Отмена/expiry во время scan | Context закрывает соединение; owner recheck не допускает поздний эффект; существующий bounded cleanup убирает только собственный object |
| Retry | Новый действующий attempt/lease; исторический scan не назначает authority |
| Scanner unavailable/stale/limit | Закрытый отказ, не CLEAN; автоматического внешнего действия нет |
| Infection/формат запрещён | Upload остаётся QUARANTINED без bind/download; avatar/runtime/prepared content отклоняются |
| Delete/purge | Существующий owner lifecycle; AV proof удаляется вместе с exact content receipt, новый граф зависимостей не возникает |

## Выполнение

- [x] Потоковый AV-клиент с exact digest/size, timeout/cancel и проверкой базы.
- [x] Все upload/avatar/runtime/prepared producers и immutable evidence в коде.
- [x] Forward-only migration, единая eligibility, исторические UNKNOWN без допуска.
- [x] Clamd limits/AlertExceedsMax и приватный Unix transport в конфигурации.
- [x] Unit и disposable PostgreSQL, негативные границы и безопасный EICAR.
- [x] Scoped rollout, browser screenshot/Console/Network и журналы.

AV не доказывает отсутствие prompt injection. Семантический анализ HR-документов
и его отдельный серверный допуск не объявляются выполненными этой задачей.
Документы ClamAV проверены через Context7: официальный protocol INSTREAM и
`clamd.conf.sample`, включая AlertExceedsMax и AlertEncrypted.

## Порядок включения

1. Убедиться в отсутствии активных runtime executions и неподтверждённых
   отправок; сохранить текущие UID/source/image receipts и резервную копию.
   `tools/deploy/control-plane-pre-migration-backup.mjs --context k3d-kodex
   --kubeconfig <absolute-kubeconfig-path> --cluster-uid <kube-system-uid>
   --namespace-uid <kodex-system-uid> --output-directory <private-directory>` сохраняет read-only custom dump
   Control Plane с SHA-256, exact PostgreSQL instance и проверкой TOC. Доступ к
   БД идёт через явный локальный socket/port с очищенным окружением; system
   identifier и database OID проверяются до и после dump. `PGHOST`/`PGSERVICE`
   контейнера не могут перенаправить копирование на другой сервер.
   Это не резервная копия всей платформы и не доказательство restore:
   S3 и другие домены не копируются; restore остаётся отдельным этапом плана.
2. `tools/deploy/artifact-scanner-release.mjs plan|apply|readback` создаёт новую
   immutable ConfigMap и меняет только scanner config/tmp в CP с сохранением
   текущего числа реплик и стратегии. Прежняя ConfigMap не изменяется и не удаляется.
3. `tools/dev/probe-artifact-antivirus.mjs --context k3d-kodex` проверяет
   точную конфигурацию и безопасные clean/EICAR controls на всех работающих
   экземплярах. EICAR не входит в письма, пользовательские файлы или агента.
4. Существующий `tools/release/control-plane-migration.mjs` с профилем
   `artifact-antivirus-admission` запускает exact forward migration штатным
   migrator и читает подтверждение Goose версии `20261016000100`.
5. Source-релиз CP через существующий hot-reload deployment tool. До завершения
   смешанного rollout старый producer не сможет записать файл без evidence:
   временный отказ загрузки безопаснее ложного CLEAN. Чтение платформы не
   требует отключать публичный HTTPS/SSO. Внешние письма не отправляются.
6. Реальная загрузка безопасного файла, history/download/bind, Console/Network
   и журналы; повторная проверка всех экземпляров. Schema и AV eligibility не
   откатываются вниз; прежний код не должен обходить обязательный proof.

Все code-first этапы выполняются в существующем разрешённом локальном контуре.
До живого выполнения соответствующие пункты и EICAR остаются NOT RUN.

## Возобновление обновления сканера в локальном контуре

Оператор запускает шаг «Сканер артефактов» через мастер выпуска или напрямую
через CLI. Права даёт текущая учётная запись Kubernetes в контексте
`k3d-kodex`. Мастер не меняет эти права. Применяется только конфигурация
`kodex-system/control-plane`. У профиля web-only сверяются метки приложения
и окружения, селектор и ServiceAccount. Произвольные наборы меток не допускаются.
Операция поддерживает 2–16 реплик, числовой `maxUnavailable=0` и целый
положительный `maxSurge`. Она не масштабирует приложение.

| Действие | Состояние в Kubernetes | Что видит оператор и что разрешено дальше |
| --- | --- | --- |
| Подготовить план | Чтение UID кластера, готового Deployment и прежней ConfigMap | `PLANNED`. Сохранить план с правами 0600. Сверить ревизию, UID, версию ресурса и SHA-256 перед применением. |
| Сверить после обрыва до создания | Спецификация и версия ещё исходные, целевого объекта нет | `NOT_STARTED`. Разрешено применить подтверждённый план. |
| Сверить после создания | Прежний Deployment, целевая неизменяемая ConfigMap существует и проверена | `PREPARED`. Продолжать с тем же планом и `--prepared-configmap-uid` из квитанции. |
| Применить | Проверить предыдущую конфигурацию, создать отсутствующую новую один раз, прочитать её UID и содержимое. JSON Patch проверяет UID, resourceVersion и исходную спецификацию | При потере ответа сначала выполнить сверку. Повторный запуск при целевой спецификации ничего не записывает. |
| Сверить после замены | Целевая спецификация и ConfigMap совпадают | `RUNNING` до наблюдения актуального поколения и готовности всех реплик. `PASS` требует совпадения общего числа, обновлённых, готовых и доступных экземпляров без завершающихся Pod по статусу Deployment. |
| Отмена или расхождение | Удаление объекта, подмена закреплённого UID, изменение исходных данных или остановка обновления | Прервать изменения. Проверить состояние и устранить причину. Не удалять ConfigMap и не повторять запрос вслепую. |

Отдельного события в NATS нет. Мастер читает подтверждение CLI по фактическому
состоянию Kubernetes. Объекты не входят в общую транзакцию. Поэтому после
обновления Deployment обязательна повторная проверка целевой ConfigMap.
При подмене между проверками операция не подтверждается.
Семантика полей приведена в [описании Deployment](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/)
и [справочнике API](https://kubernetes.io/docs/reference/kubernetes-api/apps/deployment-v1/).

### Сбой при замене сканера

Для изолированной проверки понадобятся Docker, Node.js и локальный образ
K3s с поддержкой запуска на loopback. Проверена версия v1.35.5-k3s1.
Тест принимает только полный идентификатор уже загруженного образа.

```bash
export KODEX_SCANNER_TEST_IMAGE="$(docker image inspect rancher/k3s:v1.35.5-k3s1 --format '{{.Id}}')"
make test-scanner-rollout-api
```

[Тест](../../scripts/tests/scanner-rollout-api-test.mjs) использует отдельный
контейнер без доступа к сети хоста и без его kubeconfig. Работают API,
контроллеры Deployment и ReplicaSet. Вместо kubelet тест выставляет
[условия готовности](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/)
через [подресурс status](https://kubernetes.io/docs/reference/kubectl/generated/kubectl_patch/).
За время обновления отдельный клиент записывает счётчик, сверяет каждое чтение
и число доступных реплик. После создания ConfigMap и обновления Deployment теряется
ответ на каждую запись. Тест удаляет одну из новых реплик до готовности и проверяет, что
сохранились три прежние. Успех требует восстановления до трёх новых готовых
реплик, отказа при несовпадении UID и ровно одной записи каждого вида для
плана. Бюджет проверки 270 секунд. Трафик пользователей и фактическую проверку
файлов в clamd нужно проверять отдельно.

## Проверка исходников и исправления

Исходный checkpoint `c469d3da85b24a6377fd4bf4104ad42b9449faa9`
опубликован в Draft PR#1815 поверх PR#1811. Полный Go unit Control Plane,
адресные disposable PostgreSQL upload/avatar/prepared/immutable/preview и
применимые regression, fresh/repeated migration и оба release render прошли
локально. Синтетический scanner в component fixture не выдаётся за live AV.

Независимая проверка выявила три проблемы старых файлов: ложную доступность
preview, невозможность снять старую KNOWLEDGE binding после карантина и
сохранение format-only CLEAN в receipt/event при иной aggregate version.
Исправления сохраняют raw immutable историю, но повторно вычисляют допуск
точной revision; снятие существующей binding не разрешает новый bind или bytes.
Частичная VFS проекция получает действия из авторитетного snapshot, не
выдавая неполную entity за revision. Проверка VFS включает положительный DOWNLOAD.
Исправленный SHA и результаты повторной проверки фиксируются после commit.

На установленном контуре backup-controller отсутствует. Перед AV migration
необходим описанный локальный CP dump; полный platform backup/restore остаётся
незавершённым пунктом общего MVP checklist, а не неявным PASS.

Checkpoint `0f654603360910834dc4bc80766cc4ef094d9e6a`: полный CP Go unit,
26 Node tests и адресный disposable PostgreSQL контур PASS. Product и
architecture повторно проверили этот SHA без P0/P1/P2. Живые rollout, AV,
browser upload и backup ещё NOT RUN. Отдельный запуск direct-run/VFS
первоначально FAIL: fixture зависел от ранее выполненного наблюдения каталога
модели. Добавлен явный штатный seed только в test fixture; повтор direct-run,
VFS DOWNLOAD/изоляция и concurrent-lease reads PASS на исправленном дереве.

## 16.10: включено и проверено

Развёрнутый исходник `1772fe822813d53c1c415370a53302be4737baf2`:
два CP и два API gateway готовы, монтируют один read-only checkout;
точный digest AV-кода сверён в обоих CP, restart count0. Clamd image
`docker.io/clamav/clamav@sha256:0e31ce089574268aefa0b543767d66b70240ab51ed49eec53e07f18d5629d817`,
движок1.5.4, база28154 от15.10.2026. Обязательная Goose migration
`20261016000100` подтверждена exact Job UID/source/version.

- PASS: read-only CP dump374798793 bytes, SHA-256
  `806265cc1faaef050b6b6beb7e6dac04ce6ac4470c39ef59cc955094dc997e60`;
  archive TOC прочитан. Full-platform backup/restore этим не подтверждается.
- PASS: clean и безопасный EICAR на обоих scanner Unix endpoints до миграции
  и повторно на обоих новых экземплярах после source rollout. EICAR не
  загружался в пользовательские artifacts, письма или runtime агента.
- PASS: fresh trusted-cluster render. Найден и исправлен stale assertion
  RBAC архиватора: ожидание приведено к каноническим более узким правам;
  реальные Role/manifests не расширялись.
- PASS: браузерная загрузка42 bytes, CLEAN; скачаны те же bytes; replay
  вернул тот же ref; история содержит одну revision. Безопасный HTML control
  остался QUARANTINED, download403. Снимок1440×1000 проверен визуально.
  После штатного входа ошибки JavaScript/MIME и неожиданные5xx отсутствуют;
  начальные401 и намеренный403 не скрыты и ожидаемы.
- PASS: отдельный реальный краткий модельный запрос через UI завершился
  SUCCEEDED; это не полный dogfooding workflow и не отправка письма.
- PASS: полный поддерживаемый disposable PostgreSQL contour164.141s,
  затем отдельный avatar contour1.744s, worker/runner readback. Предыдущий
  запуск основного contour157.314s прошёл, но wrapper FAIL на отсутствующих
  isolated-avatar test env; wrapper исправлен. Project-assistant fixture
  теперь явно подключает синтетический scanner. Production policy не менялась.

Последние изменения оснастки после развёрнутого SHA не меняют рабочий код.
Архитектурная, продуктовая и security проверки развёрнутого SHA — без
P0/P1/P2. Итоговая проверка финального commit фиксируется в том же PR#1815.
Полная HR semantic-admission цепочка, full backup/restore и итоговая ручная
приёмка MVP не объявляются выполненными этим журналом.

## Явный профиль обычных файлов без AV (#2086)

`required` остаётся default и сохраняет все AV controls этого документа.
Отдельный `--artifact-antivirus-mode disabled` допускает только обычные файлы с состоянием
`NOT_SCANNED` и immutable `artifact-format-only-v1` receipt. Это не выполнение критерия
реальной антивирусной проверки #1814. Формат/размер/хеш, owner/tenant, exact revision,
ObjectStorage receipt, cancellation и idempotency сохраняются. Skills, avatars,
executable repository bundles и структурированные workflow review/QA evidence требуют CLEAN.
Оператор отвечает за явный выбор риска; ошибка scanner никогда не включает этот режим.

Путь: deployment input → CP startup validation/composition → producer format checks →
exact-byte hash либо real AV → immutable receipt/scan state + существующая owner transaction →
API/event/read projection → UI warning и owner-checked download/runtime materialization.
Root actor, current lease/fence и файловая capability остаются серверными.

NOT_SCANNED не превращается в CLEAN после повторного apply или возврата required.
Terminal/cancel/lease expiry не дают нового доступа к файлу; прежние bytes и история сохраняются
по существующему retention. Новый event kind не добавляется: используется ARTIFACT_CHANGED
с текущим exact revision и явным scan state. Lifecycle остальных агрегатов не меняется.


VFS list/search передают существующий `NOT_SCANNED` без подмены на CLEAN.
HTTP boundary признаёт ровно опубликованные scan states; неизвестное состояние
по-прежнему закрыто отклоняется. Доступность выбора и действия DOWNLOAD/DELETE
сохраняются из owner descriptor и не выводятся локально из scan state.
Regression проходит полную сериализацию обоих HTTP endpoints: одного успешного
прямого artifact download недостаточно для доказательства работоспособности VFS.


Прямая ссылка на разрешённый файл открывает отдельно прочитанную карточку даже
при пустом текущем разделе коллекции. Empty-state списка не скрывает детали.
Проверки project, lifecycle и owner-context сохранены; regression проверяет
отрендеренный HTML карточки результата, а не только selected state компонента.
