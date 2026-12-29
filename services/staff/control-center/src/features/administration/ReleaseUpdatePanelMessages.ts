export const installationMessages = {
  ru: {
    title: "Сверить снимок установки",
    help: "Выберите installation-release.json от оператора (до 8 КиБ). Браузер читает файлы только на этом устройстве. Он не обращается к кластеру и не подтверждает, что снимок актуален.",
    snapshot: "Снимок установки",
    inspect: "Прочитать снимок",
    compare: "Сравнить с релизом",
    cancel: "Отменить сверку",
    clear: "Очистить снимок",
    working: "Идёт локальная сверка…",
    loaded:
      "Прочитан локальный снимок. Для сравнения сначала проверьте три файла релиза выше.",
    tag: "Тег",
    unknown: "Неизвестен",
    profile: "Профиль",
    sha: "SHA-256 снимка",
    expected: "Ожидаемый SHA-256 снимка (необязательно)",
    expectedHint:
      "Скопируйте snapshotSHA256 из отдельного результата, который получил оператор при создании снимка.",
    matched: "SHA-256 снимка совпал с указанным значением.",
    release: "Релиз",
    label: "Параметр",
    table: "Профиль и схемы установки",
    offline: "Сравнить версии без выбора канала",
    offlineHint:
      "Сверка соответствует команде verify. Для предварительных выпусков вне RC порядок версий не определён. Квитанция подготовки не проверяется.",
    manualTagHint:
      "Чтобы проверить совместимость этого выпуска, выберите «С релиз-кандидатами» и отметьте выбор по точному тегу.",
    stable: "Стабильный",
    rc: "С релиз-кандидатами",
    channel: "Канал",
    exact: "Выпуск выбран по точному тегу",
    exactHint:
      "При таком выборе проверяются различие тегов и совместимость. Более новая версия не требуется.",
    stage: "Сверить квитанцию подготовки",
    stageHint:
      "Возьмите stage-receipt.json (до 8 КиБ) и две контрольные суммы из мастера установки или отдельного результата команды stage. Выберите тот же канал и способ выбора тега.",
    stageFile: "Квитанция подготовки",
    receiptDigest: "SHA-256 квитанции",
    lockDigest: "SHA-256 файла release-lock.json",
    staged:
      "Квитанция совпала с локальными файлами. Время проверки в квитанции — {time}.",
    report:
      "Сверены доступные поля отчёта. В нём нет контрольных сумм файлов и версий отдельных схем.",
    local: "Сверка выполнена без актуального отчёта о кандидате.",
    prepare:
      "Передайте оператору тег, коммит и SHA-256 файла release-lock.json. Для точного тега оператор сверяет актуальный снимок установки и выбирает «Выпуск» → «Подготовить обновление» в мастере на узле установки. Проверьте здесь квитанцию и файл verified-lock.json.",
    next: "Перед рендером оператор повторно сверяет снимок с установкой и запускает verify-stage. Эта проверка не выдаёт допуск и не создаёт файл для установки.",
    stop: "Подготовка этого обновления требует отдельного решения оператора. Проверьте снимок и согласуйте дальнейшие действия.",
    outcome: {
      PROFILE_MISMATCH: "Профиль релиза отличается от профиля установки.",
      INSTALLED_VERSION_UNKNOWN:
        "Версию установки нельзя сравнить автоматически.",
      SCHEMA_CHANGE_REQUIRES_PLAN:
        "Версии схем отличаются. Нужен план миграции.",
      SAME_SCHEMA_CANDIDATE: "Профиль и версии трёх схем совпадают.",
      NO_NEWER_RELEASE: "Выбранный выпуск совпадает с текущим или старше него.",
    },
    errors: {
      snapshot:
        "Проверьте имя и формат installation-release.json, профиль и версии всех трёх схем.",
      read: "Невозможно прочитать файлы или рассчитать SHA-256. Выберите файлы заново в защищённом браузере.",
      digest:
        "SHA-256 снимка отличается от ожидаемого. Проверьте файл и контрольную сумму у оператора.",
      changed: "Снимок изменился во время проверки. Выберите его заново.",
      channel:
        "Тег не соответствует каналу или режиму выбора. Сверьте параметры с оператором.",
      receipt:
        "Квитанция не прошла проверку. Сверьте её контрольную сумму, снимок, канал и комплект релиза.",
      lock: "Указанная контрольная сумма release-lock.json не совпадает с подписанным манифестом.",
      selection:
        "Для сверки квитанции нужны разные версии и совпадение профиля и схем. Сначала сравните релиз без квитанции.",
      report:
        "Снимок, параметры сравнения или время проверки расходятся с отчётом. Уточните данные у оператора.",
    },
  },
  en: {
    title: "Check installation snapshot",
    help: "Select installation-release.json from the operator (up to 8 KiB). Files stay on this device. The browser does not contact the cluster or confirm that the snapshot is current.",
    snapshot: "Installation snapshot",
    inspect: "Read snapshot",
    compare: "Compare with release",
    cancel: "Cancel comparison",
    clear: "Clear snapshot",
    working: "Checking local files…",
    loaded:
      "Local snapshot loaded. Verify the three release files above to compare them.",
    tag: "Tag",
    unknown: "Unknown",
    profile: "Profile",
    sha: "Snapshot SHA-256",
    expected: "Expected snapshot SHA-256 (optional)",
    expectedHint:
      "Copy snapshotSHA256 from the independent output received by the operator when capturing the snapshot.",
    matched: "The snapshot SHA-256 matches the supplied value.",
    release: "Release",
    label: "Setting",
    table: "Installation profile and schemas",
    offline: "Compare versions without selecting a channel",
    offlineHint:
      "This matches the verify command. Prereleases other than RCs have no defined version order. The staging receipt is not checked.",
    manualTagHint:
      "To check compatibility for this release, select “Including release candidates” and enable exact tag selection.",
    stable: "Stable",
    rc: "Including release candidates",
    channel: "Channel",
    exact: "The release was selected by exact tag",
    exactHint:
      "This checks that the tags differ and the release is compatible. A newer version is not required.",
    stage: "Check staging receipt",
    stageHint:
      "Use stage-receipt.json (up to 8 KiB) and two checksums from the installation wizard or the independent stage command output. Select the same channel and tag selection method.",
    stageFile: "Staging receipt",
    receiptDigest: "Receipt SHA-256",
    lockDigest: "SHA-256 of release-lock.json",
    staged:
      "Receipt matches the local files. Check time on the receipt — {time}.",
    report:
      "Compared the available report fields. The report contains no file checksums or individual schema versions.",
    local: "Compared without a current candidate report.",
    prepare:
      "Give the operator the tag, commit and SHA-256 of release-lock.json. For an exact tag, the operator checks the current installation snapshot and chooses Release → Prepare update in the installation wizard on the host. Check the receipt and verified-lock.json here.",
    next: "Before rendering, the operator must compare the snapshot with the installation again and run verify-stage. This check does not authorize an upgrade or write an installation file.",
    stop: "This update requires an operator decision. Review the snapshot and agree on the next step.",
    outcome: {
      PROFILE_MISMATCH:
        "The release profile differs from the installation profile.",
      INSTALLED_VERSION_UNKNOWN:
        "The installed version cannot be compared automatically.",
      SCHEMA_CHANGE_REQUIRES_PLAN:
        "Schema versions differ. A migration plan is required.",
      SAME_SCHEMA_CANDIDATE: "The profile and all three schema versions match.",
      NO_NEWER_RELEASE:
        "The selected release matches the current version or is older.",
    },
    errors: {
      snapshot:
        "Check the name and format of installation-release.json, the profile and all three schema versions.",
      read: "Could not read the files or calculate SHA-256. Select the files again in a secure browser.",
      digest:
        "The snapshot SHA-256 differs from the expected value. Check the file and checksum with the operator.",
      changed: "The snapshot changed during verification. Select it again.",
      channel:
        "The tag does not match the channel or selection method. Check the settings with the operator.",
      receipt:
        "Receipt verification failed. Check the receipt checksum, snapshot, channel and release bundle.",
      lock: "The supplied release-lock.json checksum differs from the signed manifest.",
      selection:
        "Receipt verification requires different versions and matching profiles and schemas. Compare the release without a receipt first.",
      report:
        "The snapshot, comparison settings or check time differ from the report. Ask the operator to confirm the details.",
    },
  },
};
