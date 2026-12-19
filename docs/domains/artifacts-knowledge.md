---
id: DOM-MC-008
title: Файлы, результаты и знания
type: domain
status: approved
owner: architect
version: 1.4.1
updated: 2026-12-18
---

# Файлы, результаты и знания

## Граница ответственности при работе с файлами

**Данные обрабатывает сотрудник через OpenCode и выбранную модель.** Это правило
действует для первого задания, продолжения и досылки, включая помощников и шаги
процесса. Kodex доставляет доступную оригинальную версию, сообщает пути,
перечень доступных инструментов, ограничения и способ публикации результата.
Сотрудник выбирает программу, библиотеку, способ чтения, OCR, объём анализа
и формат ответа. Он должен сообщить, если не смог изучить материал полностью.

Платформа проверяет права, размер, целостность и антивирусный статус, сохраняет
оригинал и при наличии рабочей области готовит отдельную рабочую копию.
Инструкции и манифест содержат метаданные. Запрещены автоматическое извлечение
текста, выборка строк, OCR, преобразование в TXT, подбор парсера по модели
и скрытая подстановка содержимого вложений в запрос. Предпросмотр для
пользователя в интерфейсе существует отдельно от доставки сотруднику.

В строгом режиме действуют только явно разрешённые инструменты. Отсутствие
программы или полномочия требует понятного объяснения и настройки окружения.
Платформа не расширяет права автоматически и не анализирует файл за сотрудника.

### Изображения с открытых сайтов

Поиск, чтение страницы, сохранение файла и публикация требуют разных прав.
Разрешение на поиск не открывает сетевой доступ к найденным сайтам. При
настроенной интеграции чтения статических страниц сотрудник может получить
вместе с текстом до шести ссылок на изображения. Эти подсказки могут вести
на логотип, заглушку или другую позицию.
Для проверки соответствия сотруднику нужно сопоставить карточку с задачей и
указать источник. Совпадение ссылки с карточкой само по себе не подтверждает,
что на фотографии нужный товар.

При разрешённых записи в рабочий каталог и GET в режиме «Указанные домены ·
только чтение» доступен аргумент `source_url` инструмента
`workspace_write_workspace_file`. Включать свободное выполнение команд для
этого не нужно. Если сайт размещает картинки на другом домене, администратор
отдельно разрешает GET для него. Каждый переход проверяется через владельца
исполнения и шлюз исходящего трафика. Исполнитель не получает реквизитов
прокси. Внешнему сайту нельзя передавать приватные данные или токены.

Сотрудник выбирает прямую HTTPS-ссылку на JPEG, PNG, GIF или WebP, новый
путь в `work` с соответствующим расширением и `expected_sha256: ABSENT`.
Защитный предел для одного ответа внешнего сайта составляет 16 МиБ и
64 миллиона пикселей. Он не меняет лимит загрузки пользовательских вложений.
После проверки прав, формата, размера и SHA-256 исходные байты появляются
в рабочем каталоге. В вызове публикации сотрудник указывает `source_path`,
путь в `outbox` и пояснение. Пользователь получает результат после штатной
проверки и регистрации артефакта. Сохранение в `work` само по себе файл
в чат не отправляет.

## Агрегаты

### Artifact

`Artifact` принадлежит Organization и Project и является владельцем жизненного
цикла логического файла. Каждая `ArtifactVersion` неизменяема и хранит source,
provenance, media type, size, digest, scan status и retention. Filename является
недоверенным display metadata, не используется как storage key и не влияет на
authority.

Логический Artifact сохраняет стабильный ref. Его `ArtifactVersion`
материализуется как append-only `ArtifactRevision`; замена содержимого создаёт
следующую server-assigned revision и не переписывает старую. Native команда
`CREATE_PROJECT_FILE_REVISION` требует самостоятельную exact
`artifact.revision.create` authority, подтверждённую возможность помощника и
owner plan confirmation. Capability и filename не являются authority.

Тело подготавливается до durable plan в частном server-owned content ledger;
план хранит только bounded metadata/digest и exact prepared ref без body или
storage locator. Apply связывает receipt с новой immutable revision. Старые
FileBindings, AttachmentSets, skills, RuntimeRevision и download grants читают
свою точную revision/digest при свежей текущей eligibility, независимо от head
OCC. History metadata не расширяет выдачу: bytes разрешены только `CLEAN`.

При confirmed terminal purge удаляются content receipts и revision metadata,
а technical ledger очищается до terminal flag, opaque origin refs и safe
idempotency/deletion commitments. Они не позволяют восстановить тело или
повторить Put; immutable application receipt и lineage остаются неизменными.
Полная authority/context/storage lifecycle матрица задана в `ARCH-MC-008`.

Источники: Control Center upload, Agent result, Integration result, Knowledge
source и interaction attachment. Ни один источник не требует Mattermost
post/thread. Content-addressed object locator остаётся внутренним и не попадает
в browser, prompt, event или runtime manifest.

### Исходники для публикации Git

Типизированная публикация repository bundle имеет фиксированное назначение
`GIT_REPOSITORY_SOURCE_ONLY`. Сервер отдельно проверяет полный формат и точные
байты каждого decoded файла обязательным антивирусом до Human Gate. HTML, SVG,
XHTML и shebang-текст допустимы только в этом профиле; MZ/ELF и неподдержанные
двоичные форматы не допускаются. Чистый внешний JSON не удостоверяет его members.

Members не становятся отдельными обычными Artifact с разрешённым preview либо
исполнением. Upload, runtime capture и materialization сохраняют прежнюю политику;
caller не может выбрать ослабленный purpose. Immutable snapshot хранит версию
профиля и per-file receipts, старые снимки читаются по своей известной версии.
Полный контракт и возврат: [OPS-DOC-1859](../operations/repository-bundle-publication-1859.md).

### FileBinding

`FileBinding` — отдельный versioned aggregate, который связывает точную
`ArtifactVersion` с одним target и purpose. Закрытый реестр target kind включает
как минимум Project library, Knowledge source, Agent knowledge, Run input, Run
result, Session continuation и assistant conversation.

Binding не является источником полномочий. Чтение разрешается только при
одновременном доступе actor к Artifact и target. Binding всегда pin-ит version и
digest: переход на новую ArtifactVersion создаёт новую ревизию binding. Отзыв
binding не удаляет Artifact, а tombstone Artifact делает его bindings
непригодными для новых чтений и materialization.

### AttachmentSet

`AttachmentSet` группирует упорядоченные `FileBinding` одного пользовательского
или агентского сообщения. Он принадлежит Organization и Project, хранит origin,
target kind/ref, version и состояние `DRAFT` либо `SEALED`.

- В `DRAFT` bindings добавляются и удаляются с optimistic concurrency.
- Перед постановкой сообщения или Turn в очередь сервер переводит set в
  `SEALED`; после этого состав, порядок и pinned versions неизменяемы.
- Изменение уже отправленного набора создаёт новый `AttachmentSet`, а не меняет
  историю.
- Фиксированного продуктового лимита количества файлов нет. Применяются tenant
  quotas по суммарному размеру, количеству объектов и бюджету materialization;
  list/upload API поддерживают pagination и resumable обработку.

### MaterializationManifest

`MaterializationManifest` — назначаемый сервером неизменяемый снимок файлов,
которые разрешено выдать одному точному Session/Turn/Attempt. Manifest содержит
refs точных `ArtifactVersion`, digests, размеры, media types, безопасные
относительные workspace paths, единый input root и digest всего manifest. Он не
содержит storage locators и credentials.

Manifest создаётся только из `SEALED` AttachmentSet после повторной проверки
Project boundary, bindings, состояния `CLEAN` и отсутствия tombstone. Пути
назначаются сервером внутри отдельного каталога Turn, нормализуются и не могут
выйти за root. Одинаковые и Unicode filenames получают безопасные
детерминированные имена без перезаписи.

Materializer принимает только внутренний grant, связанный с organization,
Project, Session, Turn, Attempt, manifest id/digest и claim generation. Он
сверяет digest каждого объекта до публикации файла в workspace. Runtime не
может запросить Artifact, отсутствующий в manifest.

Проекция для prompt формируется из того же manifest и содержит `count`, `root`
и для каждого файла безопасные `name`, `path`, `mediaType`, `size` и `version`.
Если файлов много, системный envelope обязан как минимум сообщить root и count;
сырые байты, credentials и storage locators в prompt не включаются.

## Команды

- `BeginArtifactUpload`, `CompleteArtifactUpload` — создают Artifact и
  immutable version после проверки фактических size/digest и scan result.
- `CreateFileBinding`, `ReplaceFileBindingVersion`, `RevokeFileBinding` —
  управляют одной типизированной связью с exact target.
- `CreateAttachmentSet`, `AddAttachment`, `RemoveAttachment`,
  `SealAttachmentSet` — собирают и фиксируют набор одного сообщения.
- `CreateMaterializationManifest` — создаёт manifest для точного
  Session/Turn/Attempt; caller не назначает paths, digests или eligibility.
- `DeleteArtifact` — ставит tombstone и переносит Artifact в корзину на 30 дней.
- `RestoreArtifact` — снимает tombstone до purge, если content сохранён и actor
  по-прежнему имеет полномочие.
- `PurgeArtifact` — необратимо удаляет content из object storage и переводит
  metadata в terminal state `PURGED`.
- `EmptyProjectTrash` — bounded batch-команда, применяющая `PurgeArtifact` к
  доступным объектам и возвращающая per-item outcome.

Все state-changing команды требуют `idempotency_key`; update, delete, restore и
purge дополнительно требуют `expected_version`. Idempotency scope включает
organization, Project, actor, command kind и key. Повтор с тем же payload
возвращает прежний receipt, а повтор с другим payload закрыто отклоняется.
Version проверяется только после разрешения Artifact внутри авторитетной tenant
boundary.

## Жизненный цикл и корзина

Fresh baseline выполняет bounded inspection синхронно до фиксации upload и
сохраняет один из итоговых scan states: `CLEAN`, `QUARANTINED`, `FAILED`.
Transport-состояние ongoing upload отображает клиент, но не является
долговечным доменным переходом. `PENDING` и `SCANNING` зарезервированы для
будущего отдельного scanner adapter и не выдаются как успешная готовность без
фактического consumer. Runtime получает только `CLEAN` version. Upload повторно
сверяет declared size/digest с фактически прочитанным content.

Download использует короткоживущий one-time grant, связанный с User,
organization, Project, ArtifactVersion и purpose. Browser не получает storage
credential или внутренний locator. Preview поддерживает только allowlisted safe
media и никогда не исполняет активный контент.

`DeleteArtifact` атомарно ставит tombstone, фиксирует `deleted_at`,
`purge_after = deleted_at + 30 days`, actor и reason. После commit новые
bindings, AttachmentSet и manifests для Artifact запрещены. Draft set с
удалённым файлом нельзя seal-ить. Удаление не переписывает уже активный manifest
и не отзывает exact finalized input у уже созданного активного Run или Turn.
Такой Run может получить свою неизменяемую `RuntimeRevision` после soft delete и
завершить работу с закреплённой revision; обычные download, новые bindings и
новые независимые Turn при этом закрыто отклоняются. Физический purge блокируется
до terminal transition каждого активного Run, использующего exact revision.

`RestoreArtifact` допустим до `purge_after` и создаёт новую aggregate version.
Он не возобновляет отозванные bindings автоматически. Действующие bindings,
которые не отзывались отдельно, снова проходят обычную eligibility-проверку.

`PurgeArtifact` и автоматический purge после 30 дней запрещены, пока exact
version присутствует в manifest не terminal Turn. Purge помечается ожидающим и
повторяется после terminal transition. После purge content удаляется из bucket,
а metadata сохраняет минимальный terminal tombstone для audit и idempotency;
restore и повторная materialization невозможны. Очистка корзины не скрывает
per-item отказ и не выдаёт частично выполненный batch за полный успех.

## Knowledge

Knowledge source связывает immutable ArtifactVersions либо typed external
source с Agent/Project. Индекс и embeddings являются перестраиваемой проекцией и
не расширяют eligibility исходного документа. Проекция хранит source version,
content/model provenance и tenant/project scope. Ошибка projection не блокирует
авторитетное чтение доступного файла.

## Realtime и delivery

`artifact.available` содержит только safe metadata и ref; файл читается
отдельным HTTP API, не через WebSocket. Optional result mirror создаёт отдельный
DeliveryAttempt. Его outage не меняет Artifact availability и core Run outcome.

## Authority и события

Authority берётся из проверенного user/service context. Organization, Project,
owner, target и purpose не становятся доказанными из request. Upload, bind и
attach требуют полномочий на запись в Project и exact target; read, download и
materialize требуют отдельного полномочия чтения; delete, restore, purge и
очистка корзины являются разными permissions. Materializer не получает broad
Project read и действует только по exact manifest grant.

Каждый переход фиксирует business state, idempotency receipt, audit и outbox
event одной owner-транзакцией. Канонические события:

- `artifact.available` — одна CLEAN version стала доступна;
- `artifact.deleted`, `artifact.restored`, `artifact.purge_requested`,
  `artifact.purged` — переходы retention lifecycle;
- `file_binding.created`, `file_binding.version_replaced`,
  `file_binding.revoked` — переходы exact target binding;
- `attachment_set.sealed` — один set получил окончательный состав;
- `materialization_manifest.created` — создан immutable manifest ref/digest.

Events содержат aggregate ref/version, origin и condition, но не raw bytes,
prompt text, filenames, credentials или внутренние locators. Consumers обязаны
делать version-pinned readback; event не расширяет доступ.

## Инварианты terminal, retry и cancel

- Terminal Turn закрывает manifest grants и инициирует bounded cleanup
  materialized workspace; исторический manifest сохраняется как metadata.
- Cancel атомарно отзывает claim, lease и grant. Поздняя materialization или
  публикация результата со старым поколением отклоняется.
- Retry того же Turn создаёт новую Attempt с тем же immutable input snapshot и
  manifest digest. Если content уже `PURGED`, retry закрыто завершается
  предсказуемой ошибкой; подмена другим файлом запрещена.
- Новые или изменённые файлы после terminal/failure оформляются новым
  continuation Turn и новым AttachmentSet, а не retry прежнего input.
- Новый Turn не наследует доступ к Artifact из provider history, прежнего
  workspace или старого manifest.

## Критерии приёмки

- пользователь загружает input и скачивает generated result в web-only режиме;
- Unicode/повторяющиеся имена не перезаписывают content;
- foreign Project и expired/replayed grant закрыто отклоняются;
- Artifact со state, отличным от `CLEAN`, не materialize-ится в role Pod;
- удалённый Artifact не попадает в новый Turn, а старые workspace paths не
  используются как источник доступа;
- restore работает в течение 30 дней, purge необратим и очистка корзины удаляет
  object bytes без удаления минимального audit tombstone;
- sealed AttachmentSet и MaterializationManifest невозможно изменить;
- raw file bytes, provider payload и secret не попадают в events, logs или audit.
