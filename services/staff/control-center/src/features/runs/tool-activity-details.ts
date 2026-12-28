import { isRecord } from "@/shared/lib/exact-object";
import type { RunToolCall } from "@/shared/api/generated/openapi/types.gen";
import {
  privateField,
  publicActivityAddress,
  publicWebError,
} from "./public-web-activity";
import { integrationToolPresentationState } from "./run-activity";

const privateValue =
  /\.env|\.ssh|\.netrc|\.pem|\.key|\.p12|id_rsa|id_ed25519|kubeconfig|\.npmrc|private|access[-_ ]?key|passwd|парол|секрет|токен|[0-9]{10,}|[\p{Cf}<>|$;&]/iu;
const engines = new Map([
  ["bing", "Bing"],
  ["bing images", "Bing Images"],
  ["yandex", "Yandex"],
  ["yandex images", "Yandex Images"],
  ["duckduckgo", "DuckDuckGo"],
  ["wikipedia", "Wikipedia"],
  ["braveapi", "Brave Search API"],
]);
const engineFailures = new Map<string, [string, string]>([
  ["CAPTCHA", ["Требуется проверка CAPTCHA", "CAPTCHA required"]],
  ["RATE_LIMITED", ["Достигнут лимит запросов", "Rate limit reached"]],
  ["ACCESS_DENIED", ["Источник отклонил запрос", "Access denied"]],
  ["TIMEOUT", ["Истекло время ожидания", "Timed out"]],
  ["PROXY_ERROR", ["Ошибка прокси", "Proxy error"]],
  ["UNAVAILABLE", ["Источник недоступен", "Source unavailable"]],
  ["PARSE_ERROR", ["Не удалось разобрать ответ", "Could not parse response"]],
]);
const workspaceNames = new Map<string, [string, string]>([
  ["run_workspace_tool", ["Работа в терминале", "Terminal action"]],
  ["create_workspace_directory", ["Создание папки", "Create directory"]],
  ["install_workspace_package", ["Установка пакета", "Install package"]],
  ["remove_workspace_entry", ["Удаление файла или папки", "Remove entry"]],
  ["list_workspace_files", ["Список файлов", "File list"]],
  ["read_workspace_file", ["Чтение файла", "Read file"]],
  ["write_workspace_file", ["Запись файла", "Write file"]],
  ["download_public_file", ["Загрузка файла", "Download file"]],
  ["checkout_repository", ["Получение репозитория", "Repository checkout"]],
]);
// Ключи из runtimecontract/search_activity.go определяют действие. Для старой
// квитанции они не подтверждают название пакета, поисковую систему или адрес.
export function integrationOperation(call: RunToolCall) {
  const key = call.capabilityRef;
  const params = call.safeParameters;
  if (
    call.tool !== "invoke_integration" ||
    typeof key !== "string" ||
    (Object.hasOwn(params, "capability_key") &&
      params.capability_key !== key) ||
    (Object.hasOwn(params, "operation") &&
      params.operation !== `openapi.${key}`)
  )
    return;
  if (key === "op.4561657f86a58366") return "search";
  if (key === "op.52f7ff1b17fb2b34") return "read";
}

export function workspaceToolLabel(call: RunToolCall, locale: string) {
  const params = call.safeParameters;
  if (
    call.tool !== "CODEX_DYNAMIC_TOOL" ||
    params.namespace !== "workspace" ||
    typeof params.tool !== "string"
  )
    return;
  return workspaceNames.get(params.tool)?.[locale.startsWith("ru") ? 0 : 1];
}

function readable(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    value.length <= 512 &&
    !privateField.test(value) &&
    !privateValue.test(value)
  );
}
function path(value: unknown) {
  return readable(value) &&
    /^(work|outbox)(\/[^/\\]+)*$/u.test(value) &&
    !value.split("/").some((part) => part === "." || part === "..")
    ? value
    : undefined;
}
function count(value: unknown, max = 32768): value is number {
  return (
    typeof value === "number" &&
    Number.isSafeInteger(value) &&
    value >= 0 &&
    value <= max
  );
}
function address(value: unknown) {
  const url = publicActivityAddress(value);
  if (!url || url.length > 320) return;
  const parsed = new URL(url);
  if (
    readable(parsed.hostname) &&
    readable(decodeURIComponent(parsed.pathname))
  )
    return url;
}
function engineName(name: string) {
  return engines.get(name) ?? "";
}
function formatLine(label: string, value: string | number) {
  return label + " · " + String(value);
}
function byteCount(value: number, ru: boolean) {
  return String(value) + (ru ? " байт" : " bytes");
}

// Если разбивка противоречит счётчикам или содержит неизвестные значения,
// показываем только общую сводку. Текст ответа сервиса не используется.
function engineFailureLines(detail: Record<string, unknown>, ru: boolean) {
  const failures = detail.engineFailures;
  if (
    !isRecord(failures) ||
    !count(detail.resultCount) ||
    !count(detail.unresponsiveCount) ||
    Object.hasOwn(detail, "error")
  )
    return [];
  const entries = Object.entries(failures);
  if (
    entries.length > detail.unresponsiveCount ||
    entries.length > engines.size
  )
    return [];
  const lines: string[] = [];
  for (const [name, code] of entries) {
    if (!engines.has(name) || typeof code !== "string") return [];
    const messages = engineFailures.get(code);
    if (!messages) return [];
    lines.push(formatLine(engineName(name), messages[ru ? 0 : 1]));
  }
  return lines;
}

// Только закрытые координаты из нового события. Из текста модели и старых
// квитанций не извлекаем команды, URL, имена сервисов или источники.
export function toolActivityDetails(
  call: RunToolCall,
  locale: string,
  serverMessage: (value: string) => string,
) {
  const ru = locale.startsWith("ru");
  const params = call.safeParameters;
  if (params.activityRestricted === true || params.activityRefreshing === true)
    return;
  const input: string[] = [];
  const output: string[] = [];
  let label: string;
  if (
    call.tool === "invoke_integration" &&
    isRecord(params.searchActivity) &&
    params.capability_key === call.capabilityRef
  ) {
    const detail = params.searchActivity;
    const state = integrationToolPresentationState(call);
    if (call.state === "SUCCEEDED" && !state) return;
    const operation = integrationOperation(call);
    if (operation === "search") {
      label = ru ? "Поиск через SearXNG" : "SearXNG search";
      if (readable(detail.search) && !/[\\/]/u.test(detail.search))
        input.push(detail.search);
      const options: string[] = [];
      if (
        typeof detail.engines === "string" &&
        detail.engines.length <= 100 &&
        detail.engines.split(",").every((name) => engines.has(name))
      )
        options.push(detail.engines.split(",").map(engineName).join(", "));
      if (
        typeof detail.language === "string" &&
        ["ru-RU", "ru", "en", "all"].includes(detail.language)
      )
        options.push(detail.language);
      if (count(detail.page, 10) && detail.page > 0)
        options.push((ru ? "Страница " : "Page ") + String(detail.page));
      if (detail.format === "json") options.push("JSON");
      if (options.length) input.push(options.join(" · "));
      if (state === "SUCCEEDED") {
        if (count(detail.resultCount))
          output.push(
            formatLine(ru ? "Результаты" : "Results", detail.resultCount),
          );
        if (count(detail.unresponsiveCount) && detail.unresponsiveCount > 0)
          output.push(
            formatLine(
              ru ? "Не ответили поисковые системы" : "Unresponsive engines",
              detail.unresponsiveCount,
            ),
          );
        if (
          count(detail.resultCount) &&
          count(detail.unresponsiveCount) &&
          !Object.hasOwn(detail, "error")
        ) {
          if (
            detail.searchStatus === "NO_MATCH" &&
            detail.resultCount === 0 &&
            detail.unresponsiveCount === 0
          )
            output.push(
              ru ? "Подходящих результатов нет" : "No matching results",
            );
          if (detail.searchStatus === "PARTIAL" && detail.unresponsiveCount > 0)
            output.push(
              ru ? "Ответили не все источники" : "Some sources did not respond",
            );
          if (
            detail.searchStatus === "UNAVAILABLE" &&
            detail.resultCount === 0 &&
            detail.unresponsiveCount > 0
          )
            output.push(ru ? "Источники недоступны" : "Sources unavailable");
        }
        output.push(...engineFailureLines(detail, ru));
        let visibleSources = 0;
        if (Array.isArray(detail.sources))
          for (const source of detail.sources.slice(0, 20)) {
            if (!isRecord(source)) continue;
            const url = address(source.url);
            if (!url) continue;
            visibleSources++;
            output.push(
              typeof source.engine === "string" && engines.has(source.engine)
                ? formatLine(engineName(source.engine), url)
                : url,
            );
          }
        if (count(detail.resultCount) && visibleSources < detail.resultCount)
          output.push(
            ru
              ? `Доступно ссылок: ${String(visibleSources)} из ${String(detail.resultCount)}`
              : `Links available: ${String(visibleSources)} of ${String(detail.resultCount)}`,
          );
      }
    } else if (operation === "read") {
      label = ru ? "Чтение страницы через Crawl4AI" : "Crawl4AI page read";
      const url = address(detail.url);
      if (url) input.push("GET " + url);
      else if (detail.format === "raw")
        input.push(
          ru
            ? "GET · Адрес недоступен в истории"
            : "GET · Address unavailable in history",
        );
      if (detail.format === "raw") input.push("Markdown · raw");
      if (state === "SUCCEEDED" && count(detail.bytes))
        output.push(formatLine("Markdown", byteCount(detail.bytes, ru)));
    } else return;
    if (
      state &&
      state !== "SUCCEEDED" &&
      typeof detail.error === "string" &&
      /^INTEGRATION_[A-Z_]{1,60}$/u.test(detail.error)
    )
      output.push(serverMessage("i18n:" + detail.error));
  } else if (
    call.tool === "CODEX_DYNAMIC_TOOL" &&
    params.namespace === "workspace" &&
    typeof params.tool === "string" &&
    isRecord(params.workspaceActivity)
  ) {
    const name = workspaceToolLabel(call, locale);
    if (!name) return;
    label = name;
    const detail = params.workspaceActivity;
    const terminal = call.state !== "RUNNING";
    if (params.tool === "run_workspace_tool") {
      if (
        readable(detail.command) &&
        /^[A-Za-z0-9][A-Za-z0-9._+-]{0,159}$/u.test(detail.command)
      ) {
        const argv = Array.isArray(detail.argv)
          ? detail.argv
              .slice(0, 64)
              .map((arg: unknown) =>
                readable(arg) &&
                arg.length <= 160 &&
                /^[\p{L}0-9_./+ -]+$/u.test(arg)
                  ? arg.includes(" ")
                    ? JSON.stringify(arg)
                    : arg
                  : "…",
              )
          : [];
        input.push([detail.command, ...argv].join(" "));
        if (argv.includes("…"))
          input.push(
            ru ? "Часть аргументов скрыта" : "Some arguments are hidden",
          );
      }
      const directory = path(detail.directory);
      if (directory)
        input.push(
          formatLine(ru ? "Рабочая папка" : "Working directory", directory),
        );
      if (count(detail.timeoutSeconds, 86400))
        input.push(
          formatLine(
            ru ? "Лимит времени" : "Timeout",
            String(detail.timeoutSeconds) + (ru ? " с" : " s"),
          ),
        );
      if (terminal) {
        switch (detail.commandOutcome) {
          case "POLICY_DENIED":
            output.push(
              ru
                ? "Запуск запрещён правилами окружения. Команда не выполнялась."
                : "Blocked by environment policy before start.",
            );
            break;
          case "ADMISSION_UNVERIFIED":
            output.push(
              ru
                ? "Не удалось подтвердить разрешение. Команда не выполнялась."
                : "Access could not be verified before start.",
            );
            break;
          case "EXECUTOR_UNAVAILABLE":
            output.push(
              ru
                ? "Нет связи с исполнителем. Команда не передана."
                : "Executor unavailable. Command was not sent.",
            );
            break;
          case "START_FAILED":
            output.push(
              ru
                ? "Программа не запущена. Проверьте программу и рабочую папку."
                : "Could not start. Check the program and working directory.",
            );
            break;
          case "RESULT_WITHHELD":
            output.push(
              ru
                ? "После запуска не удалось подтвердить доступ к результату. Сверьте изменения до повтора."
                : "Result access could not be verified after dispatch. Check effects before retrying.",
            );
            break;
          case "RESULT_UNCONFIRMED":
            output.push(
              ru
                ? "Результат команды неизвестен. Проверьте изменения перед повтором."
                : "Command outcome unknown. Check effects before retrying.",
            );
            break;
          case "PROCESS_EXIT":
            if (detail.status === "FAILED")
              output.push(
                ru
                  ? "Программа завершилась с ошибкой."
                  : "Program exited with an error.",
              );
            break;
        }
        if (detail.status === "TIMED_OUT")
          output.push(ru ? "Истёк лимит времени" : "Timed out");
        if (detail.status === "CANCELLED")
          output.push(ru ? "Команда отменена" : "Command cancelled");
        if (count(detail.exitCode, 255))
          output.push(
            formatLine(ru ? "Код завершения" : "Exit code", detail.exitCode),
          );
        if (count(detail.outputBytes, 65536))
          output.push(
            formatLine(
              ru ? "Вывод" : "Output",
              byteCount(detail.outputBytes, ru),
            ) +
              (detail.truncated === true
                ? ru
                  ? " · сокращён"
                  : " · truncated"
                : ""),
          );
      }
    } else {
      const target = path(detail.path);
      const source =
        params.tool === "write_workspace_file"
          ? path(detail.sourcePath)
          : undefined;
      if (target) input.push(source ? source + " → " + target : target);
      if (count(detail.offsetBytes, 1 << 20))
        input.push(
          formatLine(
            ru ? "Смещение" : "Offset",
            byteCount(detail.offsetBytes, ru),
          ),
        );
      if (count(detail.maximumBytes))
        input.push(
          formatLine(
            ru ? "Лимит чтения" : "Read limit",
            byteCount(detail.maximumBytes, ru),
          ),
        );
      if (call.state === "SUCCEEDED") {
        if (count(detail.files, 10000))
          output.push(formatLine(ru ? "Записи" : "Entries", detail.files));
        if (count(detail.bytes, Number.MAX_SAFE_INTEGER))
          output.push(byteCount(detail.bytes, ru));
        if (detail.more === true)
          output.push(ru ? "Есть продолжение" : "More available");
        if (detail.status === "STAGED")
          output.push(
            ru ? "Подготовлено к публикации" : "Staged for publication",
          );
      }
      if (
        call.state === "FAILED" &&
        params.tool === "list_workspace_files" &&
        target?.startsWith("outbox/") &&
        target.split("/").length > 2
      )
        output.push(
          ru
            ? "Просмотр вложенных папок в outbox недоступен. До публикации проверьте исходную папку в work. После публикации откройте результат в чате."
            : "Nested outbox folders cannot be listed. Check the source folder in work before publication or open the published result in chat.",
        );
      else if (call.state === "FAILED" && detail.error === "INVALID_RANGE")
        output.push(ru ? "Недопустимый диапазон чтения" : "Invalid read range");
    }
  } else return;
  return {
    label,
    input: input.join("\n"),
    output: output.join("\n"),
    summary: [input[0], output[0]].filter(Boolean).join(" · "),
  };
}

// Текст поступает из авторизованного чтения события. Не интерпретируем HTML,
// Markdown или ссылки и не пытаемся извлечь ответ из служебной квитанции.
export function userToolDetails(
  call: RunToolCall,
  locale: string,
  serverMessage: (value: string) => string,
) {
  const fields = call.safeParameters.userActivity;
  if (
    !isRecord(fields) ||
    call.safeParameters.activityRestricted === true ||
    call.safeParameters.activityRefreshing === true
  )
    return;
  const ru = locale.startsWith("ru");
  let masked = false;
  function text(value: unknown) {
    if (
      typeof value !== "string" ||
      value.length > 4096 ||
      /authorization|bearer\s|cookie|password|secret|token|api[-_ ]?key|private key|gh[pousr]_|github_pat_|sk-[a-zA-Z0-9_-]+|[\p{Cf}]/iu.test(
        value,
      )
    ) {
      if (typeof value === "string") masked = true;
      return;
    }
    if (value !== "•••" && value.includes("•••")) masked = true;
    return value;
  }
  const lines: string[] = [];
  if (call.state !== "RUNNING") {
    const response = text(fields.response);
    if (response !== undefined)
      lines.push(response || (ru ? "Пустой ответ" : "Empty response"));
    for (const stream of ["stdout", "stderr"]) {
      const content = text(fields[stream]);
      if (content !== undefined) {
        if (content === "•••") masked = true;
        lines.push(stream + "\n" + (content || (ru ? "Пусто" : "Empty")));
      }
    }
    const error = text(fields.error);
    if (error)
      lines.push(
        formatLine(
          ru ? "Ошибка" : "Error",
          activityError(error, ru, serverMessage),
        ),
      );
  }
  return {
    request: text(fields.request),
    size: count(fields.originalBytes, 1 << 30)
      ? formatLine(
          ru ? "Объём параметров и результата" : "Input and output size",
          byteCount(fields.originalBytes, ru),
        )
      : undefined,
    masked,
    output: lines.join("\n"),
    truncated: fields.truncated === true,
  };
}

function activityError(
  error: string,
  ru: boolean,
  serverMessage: (value: string) => string,
) {
  const code = error.replace(/^i18n:/u, "");
  const webMessage = publicWebError(code, ru);
  if (webMessage) return webMessage;
  if (/^[A-Z][A-Z_0-9]{2,100}$/u.test(code))
    return serverMessage("i18n:" + code);
  if (
    code === "control_permissiondenied" ||
    code === "managed workspace file operation denied"
  )
    return ru
      ? "Нет доступа к операции. Проверьте права сотрудника и путь."
      : "Access denied. Check the agent's permissions and path.";
  if (code === "managed workspace command is unavailable")
    return ru
      ? "Команда недоступна. Проверьте образ и режим команд окружения."
      : "Command unavailable. Check the image and command policy.";
  if (
    code ===
    "Installation failed. Some archive URLs were blocked. Check the additional archive domains and web permissions."
  )
    return ru
      ? "Пакет не установлен. Часть адресов архивов заблокирована. В окружении проверьте дополнительные домены архивов и правила доступа в интернет."
      : code;
  if (
    code ===
    "Installation failed. Check the package version, registry access and dependencies."
  )
    return ru
      ? "Пакет не установлен. Проверьте версию пакета, доступ к реестру и зависимости."
      : code;
  if (
    code === "The public download was denied. Check the environment web policy."
  )
    return ru
      ? "Загрузка запрещена. Проверьте сетевые правила окружения."
      : error;
  if (code === "Use a complete public file within the workspace quota.")
    return ru
      ? "Файл получен не полностью или превышает квоту рабочей области."
      : error;
  if (code.startsWith("Workspace read range is invalid:"))
    return ru
      ? "Неверно указаны смещение или размер фрагмента. Файл не изменён."
      : error;
  if (/^[a-z]+(?:_[a-z0-9]+)+$/u.test(code))
    return ru
      ? "Вызов не выполнен. Проверьте параметры и доступность инструмента."
      : "The call failed. Check the parameters and tool availability.";
  return error;
}
