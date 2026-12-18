import type { SearchServiceStatus } from "@/shared/api/generated/openapi/types.gen";

// Действие выводится только из полного ответа владельца. Отсутствие сведений
// о репликах не считается ни остановкой, ни разрешением на запуск.
export function searchServiceAction(
  item: SearchServiceStatus,
): "start" | "stop" | undefined {
  if (
    !item.version ||
    !Number.isSafeInteger(item.version) ||
    item.version < 1 ||
    !item.revision ||
    !/^[a-f0-9]{64}$/.test(item.revision)
  )
    return;
  if (item.state === "STOPPED") return "start";
  if (["READY", "STARTING", "FAILED"].includes(item.state)) return "stop";
}

export const searchServicesMessages = {
  ru: {
    title: "Службы веб-поиска",
    profile: "Подготовить настройки SearXNG",
    profileHelp:
      "Поиск по страницам и по изображениям включается отдельно. При применении файла через Helm список источников будет заменён. Останутся только выбранные здесь. Wikipedia отключится, её контактный адрес будет удалён из настроек. Передайте файл оператору для проверки доступа и применения.",
    sources: "Источники поиска",
    choose: "Выберите хотя бы один источник.",
    language: "Язык по умолчанию",
    market: "Регион Bing",
    auto: "Автоматически",
    all: "Все языки",
    operator:
      "Brave API может быть платным. Согласуйте доступ с оператором. Укажите только номер версии выделенного Secret. Ключ хранится в Kubernetes в поле api-key.",
    secretRevision: "Версия Secret для Brave API (1–999999)",
    download: "Скачать настройки для Helm",
    purpose:
      "Настройки действуют для всей установки Kodex. Запуск создаёт Pod в Kubernetes. Для доступа сотрудника отдельно настройте подключение и разрешения.",
    setup:
      "Попросите оператора подготовить управляемый профиль поиска в kodex-integrations и проверить права control-plane, фильтрующий прокси, сертификаты и реквизиты.",
    instructions:
      "Для каждой службы создайте копию пакета OpenAPI / MCP, опубликуйте проверенную ревизию из Git и привяжите её к подключению с указанным адресом. Добавьте отдельный токен и проверьте подключение.",
    check:
      "Готовность Pod не подтверждает доступ к сайтам. Проверьте поисковые источники отдельно.",
    shutdown:
      "Остановка прервёт работу службы для всех проектов. Подключения и разрешения сохранятся. Для отзыва доступа отключите их отдельно.",
    searxng: "Поиск по открытым источникам",
    crawl4ai: "Чтение страниц в Markdown",
    start: "Запустить",
    stop: "Остановить",
    refresh: "Обновить состояние",
    loading: "Проверяем службы…",
    state: {
      UNAVAILABLE: "Не установлена или нет доступа",
      UNMANAGED: "Профиль не поддерживает управление",
      STOPPED: "Остановлена",
      STARTING: "Запускается",
      READY: "Готова",
      STOPPING: "Останавливается",
      FAILED: "Ошибка запуска. Проверьте события Pod в Kubernetes.",
    },
  },
  en: {
    title: "Web search services",
    profile: "Prepare SearXNG settings",
    profileHelp:
      "Enable web and image search separately. Applying this file with Helm replaces the list of sources. Only the sources selected here will remain. Wikipedia will be disabled and its contact URL cleared. Ask the operator to verify access and apply the file.",
    sources: "Search engines",
    choose: "Select at least one source.",
    language: "Default language",
    market: "Bing region",
    auto: "Automatic",
    all: "All languages",
    operator:
      "Brave API may incur charges. Agree on access with the operator and enter only the dedicated Secret version number. Store the key in the Kubernetes api-key field.",
    secretRevision: "Brave API Secret version (1–999999)",
    download: "Download Helm settings",
    purpose:
      "These settings affect the entire Kodex installation. Starting a service creates a Kubernetes Pod. Configure the connection and agent permissions separately.",
    setup:
      "Ask the operator to provision managed search in kodex-integrations and verify control-plane permissions, the filtering proxy, certificates and credentials.",
    instructions:
      "For each service, copy the OpenAPI / MCP package, publish a verified Git revision and bind it to a connection using the address shown. Add a dedicated token and test the connection.",
    check:
      "Pod readiness does not confirm website access. Test search providers separately.",
    shutdown:
      "Stopping this service affects all projects. Connections and grants persist. Disable them separately to revoke access.",
    searxng: "Search public sources",
    crawl4ai: "Read web pages as Markdown",
    start: "Start",
    stop: "Stop",
    refresh: "Refresh status",
    loading: "Checking services…",
    state: {
      UNAVAILABLE: "Not installed or inaccessible",
      UNMANAGED: "Unsupported deployment profile",
      STOPPED: "Stopped",
      STARTING: "Starting",
      READY: "Ready",
      STOPPING: "Stopping",
      FAILED: "Startup failed. Check Kubernetes Pod events.",
    },
  },
};
