export const packageFileMessages = {
  ru: {
    indexHelp:
      "Для просмотра каталога введите полный коммит и SHA-256 файла kodex-catalog.v1.json из доверенного источника. Перед открытием пакета мастер проверит его ключ, версию и SHA-256.",
    indexDigest: "SHA-256 файла каталога",
    verifyIndex: "Проверить каталог",
    entry: "Пакет и версия",
    catalog: "Каталог из Git",
    gitlabProjectRequired:
      "Выберите подключение GitLab с доступом к одному проекту.",
    historicalCatalog: "Каталог на момент публикации",
    historicalHint:
      "Этот снимок доступен только для чтения. Чтобы установить другую версию, заново проверьте источник в отдельной конфигурации.",
    catalogReady: "Каталог проверен. Выберите пакет.",
    catalogHelp:
      "Укажите общее подключение, репозиторий и полный SHA коммита с файлом kodex-catalog.v1.json в корне. Настройка прав и публикация выполняются отдельно.",
    refreshCatalog: "Обновить каталог",
    cached:
      "Сохранённый каталог доступен для чтения. Перед выбором пакета повторите проверку источника.",
    previewEntry: "Проверить выбранный пакет",
    choose: "Выбрать package.json",
    restricted:
      "Подключение не видит репозиторий? Создайте отдельное определение из ZIP коммита без синхронизации.",
    openArchive: "Открыть новый редактор в другой вкладке",
    chooseArchive: "Выбрать ZIP из Git",
    help: "Если подключение Git не видит репозиторий, выберите ZIP коммита или отдельный JSON без секретов. Браузер проверит пакет на устройстве. Для автоматической синхронизации нужен доступ к репозиторию.",
    archiveTitle: "Пакет из архива Git",
    archiveHelp:
      "Выберите JSON пакета и введите обе суммы из доверенного источника. Метку коммита в ZIP можно подменить. Проверка не подтверждает авторство. В редактор попадёт только выбранный пакет под управлением UI.",
    selectPath: "Выберите файл пакета",
    commit: "Ожидаемый SHA коммита (40 или 64 символа)",
    digest: "Ожидаемый SHA-256 файла (64 символа)",
    wrongCommit:
      "SHA не совпадает с коммитом в ZIP. Проверьте ревизию и архив.",
    verify: "Проверить пакет",
    invalidArchive:
      "Выберите ZIP, созданный командой git archive --format=zip для коммита. Допускается до 8 МиБ и 2048 записей без ссылок. Нужен JSON размером до 256 КиБ.",
    preview: "Проверка пакета с устройства",
    compare:
      "Сверьте SHA-256 исходного файла с суммой из доверенного источника. Локальная проверка схемы не подтверждает авторство.",
    apply: "Заполнить редактор",
    steps:
      "Редактор создаст локальную копию с источником UI. Сохраните черновик, затем проверьте и опубликуйте его. Подключения и права доступа настраиваются отдельно.",
    invalid:
      "Не удалось прочитать пакет. Выберите файл IntegrationPackage в формате JSON до 256 КиБ в кодировке UTF-8. Проверьте структуру, адреса и повторяющиеся поля.",
    occupied:
      "Импорт доступен в пустом редакторе с форматом JSON. Введённые данные останутся в форме.",
    ready:
      "Пакет добавлен в редактор. Сохраните черновик, затем проверьте и опубликуйте его.",
  },
  en: {
    indexHelp:
      "Enter the full commit and the SHA-256 of kodex-catalog.v1.json from a trusted source. The wizard checks the package key, version and SHA-256 before opening it.",
    indexDigest: "Catalog file SHA-256",
    verifyIndex: "Verify catalog",
    entry: "Package and version",
    catalog: "Git catalog",
    gitlabProjectRequired: "Choose a GitLab connection scoped to one project.",
    historicalCatalog: "Catalog at publication",
    historicalHint:
      "This snapshot is read-only. To install another version, verify the source again in a separate configuration.",
    catalogReady: "Catalog verified. Choose a package.",
    catalogHelp:
      "Choose a shared connection and enter a repository and full commit SHA with kodex-catalog.v1.json at its root. Publishing and granting access are separate steps.",
    refreshCatalog: "Refresh catalog",
    cached:
      "Showing the last verified catalog. Check the source again before selecting a package.",
    previewEntry: "Review selected package",
    choose: "Choose package.json",
    restricted:
      "Cannot access the repository? Create a separate definition from a commit ZIP without sync.",
    openArchive: "Open a new editor in another tab",
    chooseArchive: "Choose Git ZIP",
    help: "If the Git connection cannot access the repository, choose a commit ZIP or an individual JSON file without secrets. Your browser checks the package locally. Automatic sync requires repository access.",
    archiveTitle: "Package from a Git archive",
    archiveHelp:
      "Choose a package JSON and enter both hashes from a trusted source. The commit label in a ZIP can be forged. Verification does not establish authorship. Only the selected package is copied to the UI editor.",
    selectPath: "Choose a package file",
    commit: "Expected commit SHA (40 or 64 characters)",
    digest: "Expected file SHA-256 (64 characters)",
    wrongCommit:
      "The SHA does not match the ZIP commit. Check the revision and archive.",
    verify: "Verify package",
    invalidArchive:
      "Choose a commit ZIP created with git archive --format=zip. Limit 8 MiB and 2048 entries without links. Include a JSON file up to 256 KiB.",
    preview: "Review package from this device",
    compare:
      "Compare the original file SHA-256 with a trusted source. Local schema validation does not establish authorship.",
    apply: "Fill editor",
    steps:
      "The editor will create a local copy with UI origin. Save the draft, validate it and publish it. Configure connections and access separately.",
    invalid:
      "Could not read the package. Choose a UTF-8 IntegrationPackage JSON file up to 256 KiB. Check the structure, addresses and duplicate fields.",
    occupied:
      "Import requires an empty JSON editor. Your edits remain in the form.",
    ready:
      "Package added to the editor. Save the draft, validate it and publish it.",
  },
};
