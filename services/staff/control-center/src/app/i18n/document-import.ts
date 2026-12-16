export const documentImportMessages = {
  ru: {
    title: "Прикрепить документ",
    hint: "Добавить файлы или извлечь текст из PDF, Word, Excel, PowerPoint и OpenDocument",
    disclosure:
      "Извлечение на устройстве, до 16 МиБ. Изображения и оформление не переносятся. Проверьте текст перед отправкой. После нажатия «Прикрепить TXT» загрузится только показанный текст.",
    unsupported:
      "Этот формат нельзя приложить к чату. Сохраните нужный текст в TXT.",
    needsText: "Для чата нужен текст. Извлеките его или уберите документ.",
    stored:
      "Загрузим точную версию на устройство. После подтверждения TXT заменит документ только в этом сообщении. Оригинал останется в хранилище.",
    access:
      "Нет доступа к файлам или версия документа изменилась. Уберите файл и проверьте доступ.",
    uploadAccess: "Не удалось подтвердить право на загрузку файлов.",
    verifying: "Проверяем доступ…",
    working:
      "Во время работы сотруднику доступны только TXT и Markdown. До 8 файлов общим объёмом до 64 КиБ.",
    extract: "Извлечь текст",
    attach: "Прикрепить TXT",
    loading: "Извлекаем текст…",
    invalid:
      "Не удалось прочитать документ. Проверьте его формат и защиту паролем.",
    empty:
      "В документе нет доступного текста. Для скана сначала распознайте текст.",
    restricted: "В этом PDF запрещено копирование текста.",
    large:
      "Документ слишком большой или сложный. Выберите файл до 16 МиБ или сохраните нужные страницы отдельно.",
    timeout:
      "Не удалось извлечь текст за 15 секунд. Попробуйте выбрать меньший файл.",
    missing:
      "Страниц без доступного текста — {count}. Текст на изображениях не распознаётся.",
    source: "Документ «{name}»",
    all: "Все части",
    page: "Страница {name}",
    sheet: "Лист «{name}»",
    section: "Часть {name}",
    slide: "Слайд {name}",
    part: "Что взять",
    from: "Со строки",
    to: "По строку",
    rangeError: "Выберите диапазон строк от 1 до {count}.",
    lines: "Строки {start}–{end} из {count}",
    fragment: "Символы {first}–{last} в диапазоне",
    preview: "Содержимое TXT",
    take: "Взять выделение",
    reset: "Вернуть все строки диапазона",
    bytes: "{size} из {limit} байт",
    noRoom: "Уберите другие вложения, чтобы добавить текст.",
    excess:
      "Текст не помещается. Сократите диапазон строк или выделите нужный фрагмент и нажмите «Взять выделение».",
  },
  en: {
    title: "Attach a document",
    hint: "Add files or extract text from PDF, Word, Excel, PowerPoint and OpenDocument",
    disclosure:
      "Text is extracted on your device from files up to 16 MiB. Images and formatting are omitted. Review the text before sending. Clicking “Attach TXT” uploads only the text shown.",
    unsupported:
      "This format is unavailable in chat. Save the relevant text as TXT.",
    needsText: "Chat requires text. Extract it or remove the document.",
    stored:
      "The selected revision will be downloaded to your device. Once confirmed, TXT replaces the document in this message only. The original stays in storage.",
    access:
      "File access is unavailable or the document revision changed. Remove the file and check access.",
    uploadAccess: "Unable to verify permission to upload files.",
    verifying: "Checking access…",
    working:
      "While the agent is working, you can send up to 8 TXT or Markdown files, 64 KiB in total.",
    extract: "Extract text",
    attach: "Attach TXT",
    loading: "Extracting text…",
    invalid:
      "Unable to read the document. Check the file format and password protection.",
    empty: "No readable text found. For scans, run text recognition first.",
    restricted: "This PDF does not allow copying text.",
    large:
      "This document is too large or complex. Choose a file up to 16 MiB or save the required pages separately.",
    timeout: "Text extraction timed out after 15 seconds. Try a smaller file.",
    missing:
      "Pages without readable text — {count}. Text in images is not recognized.",
    source: "Document “{name}”",
    all: "All parts",
    page: "Page {name}",
    sheet: "Sheet “{name}”",
    section: "Part {name}",
    slide: "Slide {name}",
    part: "Include",
    from: "From line",
    to: "Through line",
    rangeError: "Select a line range from 1 to {count}.",
    lines: "Lines {start}–{end} of {count}",
    fragment: "Characters {first}–{last} in range",
    preview: "TXT contents",
    take: "Use selection",
    reset: "Restore full line range",
    bytes: "{size} of {limit} bytes",
    noRoom: "Remove other attachments to add text.",
    excess:
      "Too much text. Shorten the line range or highlight a fragment and click “Use selection”.",
  },
};
