import { releaseBundleMessages } from "./release-bundle-messages";

export const handoffMessages = {
  ru: {
    list: "Образы и входные данные выпуска ({total})",
    changes: "Различия между выпусками ({count} из {total})",
    compareHint:
      "Сравниваются ссылки на образы, их дайджесты и контрольные суммы входных данных ролей. Параметры сборки могут отличаться. Фактические образы на узлах проверяет оператор.",
    all: "Показать также совпадающие позиции",
    digestChanged: "Другой дайджест",
    refChanged: "Другой путь при том же дайджесте",
    inputsChanged: "Изменились контрольные суммы входных данных",
    unchanged: "Совпадает",
    before: "Предыдущий выпуск",
    after: "Выбранный выпуск",
    payload: "SHA-256 содержимого",
    source: "SHA-256 исходных данных",
    needTag:
      "Для сравнения образов запросите у оператора снимок с подтверждённым тегом и сохранённый комплект этого выпуска.",
    previousTitle: "Сравнить образы с предыдущим выпуском",
    previousHint:
      "Для тега {tag} выберите исходные release-manifest.json, release-manifest.sig и release-lock.json. Возьмите коммит и SHA-256 отдельно у оператора из сохранённой декларации установки.",
    previousFiles: "Три файла предыдущего выпуска",
    previousSource: "Коммит предыдущего выпуска",
    previousLock: "SHA-256 предыдущего release-lock.json",
    previousButton: "Проверить и сравнить образы",
    previousDone:
      "Подпись, коммит и контрольная сумма проверены. Тег, профиль и схемы предыдущего выпуска совпали со снимком.",
    outputTitle: "Сверить файл для рендера",
    outputHint:
      "Выберите файл (до 256 КиБ), который оператор получил в verify-stage с параметром --output-lock. Браузер сверяет содержимое. Происхождение файла и права доступа проверяет оператор на узле установки.",
    outputFile: "Файл, полученный в verify-stage",
    outputButton: "Сверить с подписанным выпуском",
    outputDone:
      "SHA-256 совпал с подписанным выпуском. Передайте оператору контрольную сумму для сверки при рендере. До применения нужно проверить план обновления.",
    clear: "Сбросить выбор",
    cancel: "Отменить сверку",
    busy: "Идёт локальная сверка…",
    errors: {
      ...releaseBundleMessages.ru.errors,
      previousPin:
        "Сверьте SHA-256 предыдущего release-lock.json с сохранённой декларацией установки.",
      previousSnapshot:
        "Профиль, тег или схемы предыдущего выпуска расходятся со снимком. Запросите актуальные данные у оператора.",
      sameTag:
        "За одним тегом закреплены разные наборы. Уточните источник выпуска у оператора.",
      outputSize: "Выберите непустой файл из verify-stage размером до 256 КиБ.",
      outputMismatch:
        "SHA-256 файла отличается от подписанного значения. Отложите рендер и попросите оператора перепроверить набор.",
    },
  },
  en: {
    list: "Release images and inputs ({total})",
    changes: "Differences between releases ({count} of {total})",
    compareHint:
      "This compares image references, digests and checksums of role inputs. Build settings may differ. The operator checks which images are running on the nodes.",
    all: "Include matching entries",
    digestChanged: "Different digest",
    refChanged: "Different path with the same digest",
    inputsChanged: "Input checksums changed",
    unchanged: "Matches",
    before: "Previous release",
    after: "Selected release",
    payload: "Payload SHA-256",
    source: "Source SHA-256",
    needTag:
      "To compare images, ask the operator for a snapshot with a verified tag and the saved bundle for that release.",
    previousTitle: "Compare images with the previous release",
    previousHint:
      "For tag {tag}, select the original release-manifest.json, release-manifest.sig and release-lock.json. Obtain the commit and SHA-256 separately from the operator's saved installation declaration.",
    previousFiles: "Three previous release files",
    previousSource: "Previous release commit",
    previousLock: "SHA-256 of the previous release-lock.json",
    previousButton: "Verify and compare images",
    previousDone:
      "Signature, commit and checksum verified. The previous tag, profile and schemas match the snapshot.",
    outputTitle: "Compare the file for rendering",
    outputHint:
      "Select the file (up to 256 KiB) the operator obtained with verify-stage --output-lock. The browser checks the contents. The operator verifies file provenance and permissions on the installation host.",
    outputFile: "File produced by verify-stage",
    outputButton: "Compare with the signed release",
    outputDone:
      "The SHA-256 matches the signed release. Give the operator the checksum to verify when rendering. Review the upgrade plan before applying it.",
    clear: "Clear selection",
    cancel: "Cancel check",
    busy: "Checking local files…",
    errors: {
      ...releaseBundleMessages.en.errors,
      previousPin:
        "Check the SHA-256 of the previous release-lock.json against the saved installation declaration.",
      previousSnapshot:
        "The previous profile, tag or schemas differ from the snapshot. Ask the operator for current data.",
      sameTag:
        "One tag refers to different bundles. Ask the operator to confirm the release source.",
      outputSize: "Select a non-empty verify-stage output file up to 256 KiB.",
      outputMismatch:
        "The file SHA-256 differs from the signed value. Pause rendering and ask the operator to recheck the bundle.",
    },
  },
};
