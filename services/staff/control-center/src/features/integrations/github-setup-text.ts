export function githubSetupText(locale: string) {
  return locale.startsWith("ru")
    ? {
        mode: "Режим подключения GitHub",
        discoverPages:
          "Во время выбора репозиториев прокрутка продолжит поиск. Каждая новая страница запускает проверку подключения GitHub.",

        personal: "Личный ключ инициатора",
        personalHelp: "Каждый инициатор использует собственный токен GitHub.",
        shared: "Общая сервисная учётная запись",
        sharedHelp:
          "Укажите сервисный аккаунт. Его токен можно добавить сейчас или в карточке подключения.",
        sharedScopeHelp:
          "Выберите все доступные сервисной учётной записи репозитории или ограничьте подключение выбранными. При сохранении выбранной области доступ проверяется заново.",
        continue: "Продолжить настройку GitHub",
        allConnections: "Все мои подключения",
        token: "Нужен токен",
        test: "Нужна проверка",
        repositories: "Выберите репозитории",
        ready: "Готово",
        currentScope: "Текущая область:",
        serviceIdentity: "Сервисная учётная запись",
        testing: "Проверяем токен…",
        refreshVerification: "Обновить результат проверки",
        allRepositories: "Все доступные токену репозитории",
        searchRepositories: "Найти по owner/repo",
        missingRepository:
          "В загруженных репозиториях совпадений нет. Загрузите следующую страницу, если она доступна.",
        credentialError:
          "Проверьте разрешения токена GitHub и повторите проверку этого подключения.",
      }
    : {
        mode: "GitHub authentication mode",
        discoverPages:
          "Scrolling continues the repository search while you choose repositories. Each new page runs a GitHub connection test.",

        personal: "Initiator’s personal token",
        personalHelp: "Each initiator uses their own GitHub token.",
        shared: "Shared service account",
        sharedHelp:
          "Enter the service account. Add its token now or from the connection details.",
        sharedScopeHelp:
          "Use all repositories accessible to the service account or limit the connection to selected repositories. Saving a selection verifies access again.",
        continue: "Continue GitHub setup",
        allConnections: "All my connections",
        token: "Token required",
        test: "Verification required",
        repositories: "Choose repositories",
        ready: "Ready",
        currentScope: "Current scope:",
        serviceIdentity: "Service account",
        testing: "Verifying token…",
        refreshVerification: "Refresh verification result",
        allRepositories: "All repositories accessible to the token",
        searchRepositories: "Find by owner/repo",
        missingRepository:
          "No match in the loaded repositories. Load the next page if one is available.",
        credentialError:
          "Check the GitHub token permissions and verify this connection again.",
      };
}
