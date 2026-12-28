---
id: OPS-DOC-1150
title: Канонический bootstrap provider credential
type: operations
status: approved
owner: developer
version: 1.2.1
updated: 2026-12-29
---

# Канонический bootstrap provider credential

Refs #1150, #1154, #1148, #1031, #2108, #2531.
Общий исполнитель — `tools/install/provider-bootstrap.py`. Действующий
[порядок запуска OpenCode](opencode-native-sessions-2108.md#bootstrap-новой-установки-и-начальные-egress-проекции)
принимает только подключение `gateway-api-key` для заданного определения
`opencode-<provider_id>`. Старые команды авторизации через `dev.sh` удалены.

## Мастер до первого входа и при восстановлении

Для обычной работы с маршрутами и подключениями используйте Control Center.
До входа на новую установку либо при её восстановлении откройте мастер
`./install.sh --desktop` → «Маршруты» → «Начальная настройка провайдера».
Действия выполняет оператор на своём компьютере. Подключение Kubernetes и
ключ API в браузер не передаются. Выберите свой каталог с правами 0700.

1. В «Каталог и файл подключения» выберите файл каталога и нажмите
   «Проверить каталог». Проверьте поставщика и модель по умолчанию.
   Чтобы собрать новый каталог Z.ai Coding Plan, укажите ревизию Git из 40
   знаков, разрешённые адреса CIDR через пробел и модель. Без исходного
   каталога выбор «Сохранить текущую» соответствует `glm-5.3`. Для добавления
   другого маршрута нужны исходный каталог и описание регистрации JSON.
   Сверьте адреса и подтвердите создание отдельного `provider.json`.
   Уже существующий файл не заменяется. Добавление в файл не публикует
   маршрут и не подтверждает доступ к модели.
2. Выберите закрытый обычный файл ключа API (0600) без перевода строки.
   Нажмите «Подготовить файл подключения». Подтвердите выбранную модель и
   создание `model-provider-auth.json`. Мастер создаёт новый ключ пространства
   кэша и выбирает сохранённый файл для следующего этапа. Для выпуска
   штатная сборка вызывает `model-provider.py render`, а развёртывание —
   `check-installation`. Самостоятельное изменение работающих служб через
   эту форму не предусмотрено.
3. В «Первый запуск и восстановление» задайте точный контекст и закрытый
   доверенный kubeconfig со статическими учётными данными. Для новой
   установки после создания пространств имён и до появления владельца
   нажмите «Создать до запуска». Исполнитель определит учётную запись по
   файлу. Сверьте UID пространства `kodex-system`, контекст и учётную запись.
   Оператору нужны права чтения объектов установки, создания Secret в
   `kodex-runtime` и записи ConfigMap в `kodex-system`. Для установленной
   базы нужны права штатного оператора на запросы к PostgreSQL Control Plane.
4. После появления владельца нажмите «Восстановить текущее». Если нет
   метаданных, укажите стабильный ключ учётной записи из ведомости
   установки. Восстановление не читает старый файл подключения.
   При импорте по умолчанию сохраняется действующий ключ. Для адресной
   замены выберите «Заменить ключ» и «Импортировать». Проверьте версию
   учётной записи. Смена версии, назначения либо входного материала между
   просмотром и подтверждением требует нового плана. Не запускайте
   установщик и мастер одновременно.
5. Нажмите «Сверить подключение». С выбранным файлом результат дополнительно
   покажет совпадение материала. Снимите выбор файла для проверки только
   установленного состояния. Отсутствие метаданных без указанного ключа
   означает отложенную настройку. Ошибка доступа не считается отсутствием.

В каталоге остаются квитанции `operation-*.json` с действием, номером
версии и статусом. Если после `STARTED` нет `VERIFIED`, откройте мастер
снова и начните со сверки. Если прервалось создание до публикации метаданных,
снова выберите тот же файл и проверьте назначение. Исполнитель ищет
ранее созданный объект по точному имени до новой попытки записи.
Не удаляйте Secret и не меняйте ссылки вручную. Для сверки после импорта
проверяйте и статус, и совпадение файла. Доступность модели проверяется
отдельно.

## Сохранение и восстановление привязки

Первый installer `seed` связывает имя нового immutable Secret с UID namespace
`kodex-system` и digest выбранного приватного input. Уцелевший Secret прежнего
контура, включая фиксированное имя `runtime-provider-openai-default-r1`, не
подменяет этот input. Старые объекты не изменяются и не удаляются.

Свежий контур доказывается отсутствием CP Deployment и PostgreSQL
StatefulSet/Pod/PVC либо отсутствием CP Deployment и прочитанным пустым owner
state. Оставшийся PVC с недоступной DB, частичная схема или неизвестный state
закрыто останавливают materialization. Наличие metadata само по себе не доказывает
current: после прерванного fresh seed она сверяется с новым input и epoch.
Если DB содержит installation owner, installer восстанавливает его current через
`recover`, не читая старый input. Namespace epoch и owner state повторно
проверяются перед публикацией metadata и после её readback. Запуски установщика
должны оставаться последовательными; эти проверки не заменяют блокировку
параллельного оператора.

Seed позволяет CP создать installation owner и provider
account, но не доказывает готовность provider. После Ready control-plane и до
warm wait оба deploy entrypoint вызывают `recover`:

1. Оператор через existing Kubernetes context и PostgreSQL CP разрешает
   единственный account через installation owner и читает current descriptor.
2. Для переноса в новый immutable Secret разрешён только точный seed текущего
   пространства имён. Старый объект и действующие ревизии сохраняются.
3. Publisher `kodex-provider-bootstrap` устанавливает свой `bootstrap=v1`,
   actual accountRef и content digest; `auth.sha256` содержит ровно 64 ASCII байта.
4. SQL блокирует account, проверяет owner/state, account version и current ref.
   Один конкурирующий switch и audit фиксируются вместе; exact replay не увеличивает version.
   Ошибка CAS оставляет прежнюю привязку и созданный объект для разбора.
5. Независимый readback CP и Secret проверяет полный descriptor; default metadata
   обновляется с resourceVersion, без force. Равный readback не переписывает ConfigMap.

`recover` не принимает auth-file и сохраняет current credential, включая runtime
rotation. Явный `import` читает приватный обычный файл текущего пользователя без
symlink. С параметром `--preserve-current` файл нужен только при отсутствии
действующей привязки.

Credential bytes не попадают в argv, SQL или diagnostics. Operator SQL хранит
только descriptor; bootstrap transition не публикует отдельное domain event:
результат читается через protected account/current revision, а существующий
catalog worker наблюдает новые account/credential versions. Это не публичная
команда авторизации runtime.

POST/commit с неизвестным результатом внутри запуска не повторяется. Следующий
запуск сначала читает deterministic имя и actual owner state. Foreign account,
неизвестный publisher, canonical LF, mismatch UID/RV/hash и disabled/terminal
account закрыто отклоняются. Cleanup новой bootstrap credential проходит exact owner path с UID/RV
preconditions; generic discovery не получает право удалять bootstrap объекты.

Restart CP со старым exact историческим bootstrap pin требует companion #1151.
Сначала сливается #1151, затем #1150. Неизвестные конфигурационные descriptors
по-прежнему не разрешают rotation.

## Метод catalog после API-key bootstrap

Refs #2023, #1977. Bootstrap credential не создаёт фиктивную interactive
`provider_authorization_attempt`. При отсутствии сохранённого `AUTHORIZED`
метода scheduler выбирает `API_KEY` только для exact definition активного,
проверенного deployment model provider. Источник — immutable конфигурация
владельца, не endpoint/model prefix, prompt или содержимое Secret.

Сохранённая authorized attempt того же account/organization имеет приоритет.
Для остальных definitions сохраняется legacy `DEVICE_CODE`. Disabled definition,
неавторизованный account и неактуальная credential по-прежнему не допускаются.
Схема, credential material и права не меняются; existing completed observations
не переписываются. Следующий штатный опрос создаёт новую task и observation.

Путь: bootstrap current → scheduler owner transaction → immutable task method/
account/credential/digest → protected broker proof → bounded remote catalog →
matching `REMOTE_API` completion → runtime policy/warm. Уточнение метода не
подтверждает доступность модели: положительный remote observation обязателен.
Неверный source, чужой tuple, stale claim и изменённый replay отклоняются.
API-key inference не разрешает model/account fallback и не авторизует пользователя.

Возврат старого CP image сохраняет данные, но возвращает ошибку выбора метода;
`goose down` и ручная вставка authorization/catalog records не нужны. Применение
проверяется новым immutable CP image с теми же schema heads и exact component
profile; после rollout отдельно проверяются новый `REMOTE_API` observation,
warm и реальный turn/tool/resume. Ready CP не заменяет эту приёмку.

## Проверки и ручная приёмка

- `timeout 90s python3 -B -m unittest discover -s tools/install -p 'test_portable_provider.py'`
  проверяет подготовку файлов, отказ в доступе, отмену, смену версии и
  потерю ответа на синтетических объектах. Для проверки диалога нужен Tk
  с графическим дисплеем или Xvfb.
- Ручная проверка замены и восстановления выполняется только на выделенной
  установке. Сравните версию в результате сверки и существующую запись
  подключения в Control Center. При повторном импорте того же файла версия
  должна сохраниться. У оператора без доступа сверка должна завершиться
  отказом без вывода содержимого файлов.
- `make test-local-provider-account-persistence-contract`: publisher, replay,
  stale CAS, lost create ACK, разные inputs после reset, partial metadata,
  epoch/owner drift, сохранение current вместо старого файла.
- `make test-provider-bootstrap-postgres`: disposable PostgreSQL с полной схемой,
  actual SQL fresh/partial/current и first bind/replay/concurrency/foreign/rollback/retained/disabled.
- Broker tests получают manifest непосредственно из Python publisher и читают
  настоящим `ReadProviderCredentialExact`, включая отрицательные pins.
- `make test-secret-broker-drafts`, install/web-only-release и local render обоих
  profiles проверяют применимые consumers и deploy entrypoint.

Root выполняет штатный `up` из слитого exact source: проверяет повтор без новой
revision, успешный свежий catalog, pinned warm session и Ready нового warm Pod.
До отдельного live readback эти результаты NOT RUN; workspace/STT/browser этим
не заменяются. Rollback forward-only: не переписывать immutable material и не
возвращать старую credential автоматически. Секреты и приватные данные не раскрыты.

Context7: проверены `/kubernetes/website`, immutable Secrets и resourceVersion
optimistic concurrency; ограничения сохранены в publisher.

## Как проверить обработчик маршрутов

В мастере на вкладке «Установка» выберите приватный рабочий каталог,
контекст и kubeconfig нужной установки. Затем откройте «Маршруты» и
нажмите «Проверить состояние». До первого обхода очереди мастер показывает
ожидание. Подтверждение действительно менее пяти минут для текущего запуска
службы systemd и чистой ревизии Git, из которой открыт мастер.

После смены выпуска дождитесь завершения текущего действия, остановите
обработчик и включите публикацию из новой версии с тем же каталогом.
Повторно проверьте состояние и заявку в Control Center. Если подтверждения
нет, проверьте версию, соединение и права. Сохраните журнал. При прерывании
сначала сверьте состояние заявки, чтобы избежать повторной публикации.
