export const packageFileMessages = {
  ru: {
    choose: "Выбрать package.json",
    help: "Скачайте файл пакета из проверенного коммита Git. Выберите JSON без паролей и токенов. Браузер прочитает его на устройстве. Для синхронизации с Git после сохранения выберите доверенное подключение и закрепите коммит.",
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
    choose: "Choose package.json",
    help: "Download the package file from a trusted Git commit. Choose JSON without passwords or tokens. The browser reads it on this device. To sync with Git after saving, select a trusted connection and pin the commit.",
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
