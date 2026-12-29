export const releaseBundleMessages = {
  ru: {
    title: "Проверить файлы релиза",
    search:
      "Для поиска в Git откройте «Выпуск» → «Найти выпуск» в мастере на узле установки. Выбор тега здесь не подтверждает подпись релиза.",
    pick: "Выбрать старший тег из файла",
    tagsFile: "Список тегов (массив JSON до 1 МиБ)",
    tagsChannel: "Канал для списка тегов",
    tagsApply: "Подставить тег",
    tagsInvalid:
      "Проверьте размер и формат списка. Повтор подходящего тега недопустим.",
    tagsEmpty: "Для выбранного канала нет подходящих тегов.",
    intro:
      "Браузер сверит подпись издателя Kodex и состав набора на этом устройстве. Файлы останутся здесь. Установка не запустится.",
    reportTag: "Тег из отчёта",
    manualTag: "Ожидаемый тег",
    noReport:
      "Для сверки нет актуального отчёта с кандидатом. Для отдельной проверки укажите тег из доверенного репозитория.",
    source: "Коммит тега в codex-k8s/kodex",
    sourceHint:
      "Скопируйте 40 символов SHA из доверенного репозитория. Браузер сверит это значение с манифестом.",
    files: "Три файла релиза",
    filesHint:
      "Выберите вместе release-manifest.json (до 8 КиБ), release-manifest.sig (64 байта) и release-lock.json (до 256 КиБ).",
    verify: "Проверить подпись и файлы",
    busy: "Идёт проверка…",
    clear: "Сбросить",
    cancel: "Отменить",
    changed:
      "Отчёт изменился или устарел. Введите данные и выберите файлы заново.",
    matched:
      "Подпись и состав набора проверены. Тег совпал с отчётом, коммит совпал с указанным.",
    standalone:
      "Подпись и состав набора проверены. Тег и коммит совпали с указанными вручную. Сверка с отчётом не выполнялась.",
    next: "Передайте оператору эти три файла и контрольные суммы по доверенному каналу. Оператор отдельно проверит подпись Git-тега, актуальность релиза, совместимость со снимком установки, квитанцию подготовки и допуск образов.",
    blocked:
      "Локальная проверка не снимает ограничений из отчёта. Уточните версию, профиль и план изменения схем у оператора.",
    tag: "Тег релиза",
    checksums: "Контрольные суммы SHA-256",
    profile: "Профиль",
    images: "Компонентов поставки",
    schemas: "Версии схем",
    errors: {
      source:
        "Проверьте точное имя тега и SHA коммита из 40 строчных шестнадцатеричных символов.",
      files:
        "Проверьте имена, количество и размеры файлов. Выберите три файла одного релиза.",
      read: "Не удалось прочитать файлы. Выберите их заново.",
      crypto:
        "Проверка Ed25519 недоступна. Используйте поддерживаемый браузер через HTTPS или обратитесь к оператору.",
      signer:
        "Доверенный ключ издателя не подтверждён. Обратитесь к оператору.",
      signature:
        "Подпись издателя не подтверждена. Получите исходные файлы официального релиза заново.",
      manifest:
        "Манифест не соответствует формату релиза Kodex. Обратитесь к оператору.",
      mismatch:
        "Тег или коммит в манифесте не совпал с ожидаемым. Проверьте источник релиза.",
      digest:
        "Контрольная сумма release-lock.json не совпала с подписанным манифестом. Заново получите комплект релиза.",
      lock: "Профиль, версии схем или состав образов в release-lock.json не прошли проверку. Сверьте набор с оператором.",
    },
  },
  en: {
    title: "Verify release files",
    search:
      "For Git discovery, open Release → Find release in the installer on the installation host. Selecting a tag here does not verify the release signature.",
    pick: "Select the latest tag from a file",
    tagsFile: "Tag list (JSON array, up to 1 MiB)",
    tagsChannel: "Channel for tag selection",
    tagsApply: "Use tag",
    tagsInvalid:
      "Check the file size and list format. Matching tags must be unique.",
    tagsEmpty: "No tags match the selected channel.",
    intro:
      "The browser checks the Kodex publisher signature and the contents of the bundle on this device. The files stay here. No installation will start.",
    reportTag: "Tag from the report",
    manualTag: "Expected tag",
    noReport:
      "No candidate is available from a recent report. Enter a tag from a trusted repository for an independent check.",
    source: "Tag commit in codex-k8s/kodex",
    sourceHint:
      "Copy the 40-character commit SHA from a trusted source independent of the release files. The browser will compare it with the manifest.",
    files: "Three release files",
    filesHint:
      "Select release-manifest.json (up to 8 KiB), release-manifest.sig (64 bytes) and release-lock.json (up to 256 KiB) together.",
    verify: "Verify signature and files",
    busy: "Checking…",
    clear: "Reset",
    cancel: "Cancel",
    changed:
      "The report has changed or expired. Enter the details and select the files again.",
    matched:
      "Signature and bundle contents verified. The tag matches the report and the commit matches your input.",
    standalone:
      "Signature and bundle contents verified. The tag and commit match your input. No comparison with a report was made.",
    next: "Send these three files and their checksums to the operator over a trusted channel. The operator must independently verify the Git tag signature, release freshness, compatibility with the installation snapshot, staging receipt and image admission.",
    blocked:
      "Local verification does not remove any restrictions in the report. Review the installed version, profile and schema migration plan with the operator.",
    tag: "Release tag",
    checksums: "SHA-256 checksums",
    profile: "Profile",
    images: "Release components",
    schemas: "Schema versions",
    errors: {
      source:
        "Check the exact tag name and the 40 lowercase hexadecimal characters of the commit SHA.",
      files:
        "Check file names, count and sizes. Select three files from a single release.",
      read: "Unable to read the files. Select them again.",
      crypto:
        "Ed25519 verification is unavailable. Use a supported browser over HTTPS or contact the operator.",
      signer:
        "Could not confirm the trusted publisher key. Contact the operator.",
      signature:
        "Could not verify the publisher signature. Get the original files from the official release again.",
      manifest:
        "The manifest does not match the Kodex release format. Contact the operator.",
      mismatch:
        "The tag or commit in the manifest differs from the expected value. Check the release source.",
      digest:
        "The release-lock.json checksum differs from the signed manifest. Get a fresh copy of the release bundle.",
      lock: "The profile, schema versions or image list in release-lock.json failed verification. Review the bundle with the operator.",
    },
  },
};
