export const launchImageMessages = {
  ru: {
    pending: "При отправке образ ещё собирался. Запуск не создан.",
    review: "Для запуска нужна проверка образа. Запуск не создан.",
    draft: "Черновик остался в форме. Отправьте его вручную после проверки.",
    action:
      "Попросите администратора проверить сборку, допуск и применение образа к окружению.",
    checking: "Проверяем окружение…",
    unknown: "Готовность окружения пока не подтверждена.",
    session: "Сейчас эту сессию нельзя продолжить. Проверьте выбор сессии.",
    target: "Выбранный сотрудник или процесс сейчас недоступен.",
    revision:
      "Версия процесса изменилась. Выберите процесс заново и проверьте его параметры.",
    checked:
      "Предварительная проверка окружения пройдена. При отправке система проверит условия запуска ещё раз.",
    files:
      "Проверка образа пройдена, но сотрудник не может принимать файлы. Проверьте вложения.",
    blocked:
      "Окружение ещё не готово. Причина может быть и в других зависимостях.",
    refresh: "Проверить окружение",
    recipe: "Сборки и действия с образом сотрудника",
    catalog: "Образы проекта",
  },
  en: {
    pending: "An image build was pending at submission. No run was created.",
    review: "The image requires review. No run was created.",
    draft: "Your draft remains in the form. Submit it manually after checking.",
    action:
      "Ask an administrator to check the build, image approval and environment update.",
    checking: "Checking the environment…",
    unknown: "Environment readiness is unconfirmed.",
    session:
      "This session cannot be continued right now. Check your session selection.",
    target: "The selected agent or workflow is unavailable.",
    revision:
      "The workflow version changed. Select the workflow again and check its inputs.",
    checked:
      "The preliminary environment check passed. Run requirements will be checked again on submission.",
    files:
      "The image check passed, but the agent cannot accept files. Check your attachments.",
    blocked:
      "The environment is still unavailable. Other dependencies may also be blocking it.",
    refresh: "Check environment",
    recipe: "Agent image builds and actions",
    catalog: "Project images",
  },
};
