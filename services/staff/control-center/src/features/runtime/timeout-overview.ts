import {
  podStartupMessages,
  coldStartupAuthorizationSeconds,
} from "./pod-startup-messages";
import type {
  RuntimeEnvironmentSet,
  RuntimeEnvironmentReadiness,
} from "@/shared/api/generated/openapi/types.gen";
import {
  runtimeResourceBounds,
  type runtimeTimeoutFields,
} from "./environment-form";

type ResourceKey = (typeof runtimeTimeoutFields)[number];
export type TimeoutSnapshot = {
  environment: RuntimeEnvironmentSet;
  readiness: RuntimeEnvironmentReadiness;
};

export function matchesTimeoutSnapshot(
  environment: RuntimeEnvironmentSet,
  readiness?: RuntimeEnvironmentReadiness,
) {
  return (
    readiness?.environmentRef === environment.ref &&
    readiness.environmentVersion === environment.version &&
    !!environment.currentVersion.ref &&
    readiness.publishedVersionRef === environment.currentVersion.ref &&
    !!environment.currentVersion.digest &&
    readiness.publishedVersionDigest === environment.currentVersion.digest &&
    Number.isFinite(Date.parse(readiness.observedAt))
  );
}

// Длительность аренды возвращается в секундах. Срок завершения работы
// и число оставшихся продлений из неё вывести нельзя.
export function timeoutGroups(locale: string, snapshot?: TimeoutSnapshot) {
  const ru = locale.startsWith("ru");
  const startup = podStartupMessages[ru ? "ru" : "en"];
  const text = (ruText: string, enText: string) => (ru ? ruText : enText);
  const seconds = (value: number) =>
    new Intl.NumberFormat(locale).format(value) + text(" с", " s");
  const version = snapshot?.environment.currentVersion;
  const readiness = snapshot?.readiness;
  const unknown = text("Нет данных", "Unavailable");
  const configured = (key: ResourceKey) => {
    const value = version?.policy.resources[key];
    if (value !== undefined) {
      const { min, max } = runtimeResourceBounds[key];
      return Number.isInteger(value) && value >= min && value <= max
        ? seconds(value) +
            text(" · в версии окружения", " · environment version")
        : unknown;
    }
    if (!version) return text("Выберите окружение", "Select an environment");
    if (key === "imagePreparationSeconds") {
      const fallback = readiness?.defaultImagePreparationSeconds;
      if (fallback && Number.isSafeInteger(fallback) && fallback > 0)
        return (
          seconds(fallback) +
          text(" · по умолчанию на сервере", " · server default")
        );
    }
    return text("В окружении не задано", "Unset in this environment");
  };
  const lease = (value?: number) =>
    value && value > 0 && Number.isSafeInteger(value)
      ? seconds(value) + text(" · по данным сервера", " · server setting")
      : unknown;
  const baseline = (value: number) =>
    seconds(value) + text(" · базовый манифест", " · base manifest");
  const installationNote = text(
    " Действующее значение не передаётся. Проверьте параметр в ConfigMap компонента.",
    " The current value is unavailable. Check the component ConfigMap.",
  );
  const row = (
    title: string,
    value: string,
    help: string,
    source: string,
    setting?: ResourceKey,
  ) => ({
    setting,
    title,
    value,
    help,
    source,
  });
  return [
    {
      title: text("Сборка и доставка образа", "Image build and delivery"),
      rows: [
        row(
          text("Сборка", "Build"),
          lease(readiness?.imageBuildLeaseSeconds),
          text(
            "Сборщик продлевает аренду во время работы. Это срок одного захвата, общая сборка может идти дольше.",
            "The builder renews its lease during the build. A build may outlast one lease.",
          ),
          "control-plane · CONTROL_PLANE_IMAGE_BUILD_LEASE_DURATION",
        ),
        row(
          text("Продление аренды", "Lease renewal"),
          baseline(20),
          text(
            "Сборщик запрашивает продление до истечения текущей аренды.",
            "The builder requests renewal before the current lease expires.",
          ) + installationNote,
          "role-image-builder · ROLE_IMAGE_BUILDER_RENEW_INTERVAL",
        ),
        row(
          text("Проверка образа", "Admission"),
          lease(readiness?.imageAdmissionLeaseSeconds),
          text(
            "Срок служебной аренды для проверки одной попытки.",
            "Lease for one admission check.",
          ),
          "control-plane · CONTROL_PLANE_IMAGE_ADMISSION_CLAIM_TTL",
        ),
        row(
          text("Публикация образа", "Promotion"),
          lease(readiness?.imagePromotionLeaseSeconds),
          text(
            "Срок аренды для переноса проверенного образа в рабочий реестр.",
            "Lease for promoting a verified image to the runtime registry.",
          ),
          "control-plane · CONTROL_PLANE_IMAGE_PROMOTION_CLAIM_TTL",
        ),
      ],
    },
    {
      title: text("Очередь и запуск", "Queue and startup"),
      rows: [
        row(
          text("Ожидание ресурсов", "Resource queue"),
          text("До освобождения ресурсов", "Until capacity is available"),
          text(
            "Пока нет места, отдельный ход не начинается. При подтверждённой нехватке ресурсов отсчёт подготовки приостанавливается. Срок уже начатого процесса сохраняется.",
            "A standalone turn has not started yet. Confirmed capacity loss pauses image preparation. An active workflow keeps its deadline.",
          ),
          "control-plane · Run.queueReason",
        ),
        row(
          text(
            "Подготовка образов до запуска",
            "Image preparation before startup",
          ),
          configured("imagePreparationSeconds"),
          text(
            "На проверку и предварительную загрузку образов отведено общее время. Повторная попытка использует остаток. Настройка окружения заменяет значение платформы.",
            "One active budget across attempts. An explicit setting replaces the platform default.",
          ),
          "policy.resources.imagePreparationSeconds · control-plane · runtimeImagePreparationBudget",
          "imagePreparationSeconds",
        ),
        row(
          text("Отчёт о подготовке", "Preparation report"),
          lease(readiness?.imageReportLeaseSeconds),
          text(
            "Если контроллер пропал, после истечения аренды подготовку может подхватить другой контроллер.",
            "Another controller can take over when a lost controller’s lease expires.",
          ),
          "control-plane · runtimeImagePreparationClaimTTL",
        ),
        row(
          startup.podStartupSeconds,
          configured("podStartupSeconds"),
          startup.podStartupHelp,
          "policy.resources.podStartupSeconds · runtime-controller · runtime.trackPod",
          "podStartupSeconds",
        ),
        row(
          text("Допуск холодного запуска", "Cold start authorization"),
          text(
            `До ${String(coldStartupAuthorizationSeconds)} секунд после выдачи допуска · справочно`,
            `Up to ${String(coldStartupAuthorizationSeconds)} s after authorization · reference`,
          ),
          startup.coldStartupStages +
            text(
              " Точный срок конкретного запуска смотрите в чате.",
              " See the chat for the deadline of an individual run.",
            ),
          "control-plane · RenewExecution · secret-broker · projection.ExpiresAt · RUNTIME_STARTUP_TIMEOUT",
        ),
        row(
          text("Загрузка образа при запуске", "Image pull during startup"),
          text("В пределах запуска Pod", "Within Pod startup"),
          text(
            "Если узлу снова нужен образ, ожидание реестра расходует время запуска. При повторяющихся ошибках проверьте доступ к реестру с рабочего узла.",
            "A new pull on the worker node uses the startup budget. For repeated failures check registry access from the node.",
          ),
          "runtime-controller · podStartupProgress · WORKLOAD_WAITING_REGISTRY",
        ),
        row(
          text("Подготовка рабочей области", "Workspace initialization"),
          text("В пределах запуска Pod", "Within Pod startup"),
          text(
            "Ожидание тома и запуск контейнера подготовки входят в срок запуска. Одна блокировка рабочей области может ждать до 1 с.",
            "Waiting for a volume and starting the init container share the startup budget. A workspace lock may wait up to 1 s.",
          ),
          "runtime-controller · runtime.track · agent-runner · workspaceLockBudget",
        ),
      ],
    },
    {
      title: text("Ход и работа с инструментами", "Turn and tools"),
      rows: [
        row(
          text("Отдельный ход сотрудника", "Standalone employee turn"),
          configured("turnSeconds"),
          text(
            "Действует меньший срок из настроек окружения и контроллера. Сервер не сообщает предел контроллера. Отсчёт включает наблюдение за запуском Pod.",
            "The smaller environment or controller limit applies. The controller cap is unavailable here. Tracking includes Pod startup.",
          ),
          "policy.resources.turnSeconds · runtime-controller · RUNTIME_CONTROLLER_EXECUTION_TIMEOUT",
          "turnSeconds",
        ),
        row(
          text("Процесс и этап", "Workflow and step"),
          text("По версии процесса", "Workflow version"),
          text(
            "Используется ближайший срок процесса и этапа вместо срока отдельного хода. Ожидание решения может иметь собственный предел.",
            "The earliest workflow or step deadline replaces the standalone turn limit. An approval may also have its own timeout.",
          ),
          "Workflow.timeoutSeconds · WorkflowStep.timeoutSeconds · approvalTimeoutSeconds",
        ),
        row(
          text("Ответ модели", "Model response"),
          text("В пределах хода", "Within the turn"),
          text(
            "Раннюю остановку может вызвать сам провайдер. Отдельный срок ответа модели сервер не передаёт.",
            "The provider may stop sooner. No separate model response timeout is exposed.",
          ),
          "agent-runner · RunnerInput.BoundExecutionDeadline",
        ),
        row(
          text("Синхронный инструмент MCP", "Synchronous MCP tool"),
          text("До 60 с · предел в коде", "Up to 60 s · code limit"),
          text(
            "Верхняя граница одного вызова в управляемой рабочей области. Отмена хода может завершить его раньше.",
            "Upper bound for a single managed workspace call. Cancelling the turn may end it sooner.",
          ),
          "runtimecontract.MaximumSynchronousMCPToolTimeoutSeconds",
        ),
        row(
          text("Команда в рабочей области", "Workspace command"),
          text("1–45 с · диапазон в коде", "1–45 s · code range"),
          text(
            "Длительность задаётся при вызове команды внутри срока инструмента.",
            "The command sets its duration within the tool budget.",
          ),
          "agent-runner · timeout_seconds · managedworkspace.maximumCommandSeconds",
        ),
        row(
          text("Передача файлов", "File transfer"),
          baseline(120),
          text(
            "Отдельная настройка контроллера для передачи файлов.",
            "The controller has a separate limit for file transfer.",
          ) + installationNote,
          "runtime-controller · RUNTIME_CONTROLLER_FILE_TRANSFER_TIMEOUT",
        ),
      ],
    },
    {
      title: text("Остановка и сохранение", "Stop and save"),
      rows: [
        row(
          text("Остановка хода", "Stop request"),
          baseline(5),
          text(
            "Срок одного запроса контроллера на остановку. Время работы модели при этом не увеличивается.",
            "One controller request to stop the turn. It does not extend model execution.",
          ) + installationNote,
          "runtime-controller · RUNTIME_CONTROLLER_REQUEST_TIMEOUT",
        ),
        row(
          text("Контрольная точка OpenCode", "OpenCode checkpoint"),
          text("До 20 с · предел в коде", "Up to 20 s · code limit"),
          text(
            "После отмены исполнитель может сохранить локальное состояние без новых запросов к модели.",
            "After cancellation the runner may save offline state without further model requests.",
          ),
          "agent-runner · codex.nativeCheckpointTimeout",
        ),
        row(
          text("Ожидание итога", "Terminal report"),
          text("До 120 с · предел в коде", "Up to 120 s · code limit"),
          text(
            "После остановки контроллер ждёт подтверждения итогового состояния.",
            "The controller waits for a final status report after stopping.",
          ),
          "runtime-controller · defaultTerminalCallbackGrace",
        ),
      ],
    },
  ];
}

export function filterTimeoutGroups(
  groups: ReturnType<typeof timeoutGroups>,
  query: string,
  environmentOnly: boolean,
) {
  const terms = query.toLowerCase().trim().split(/\s+/).filter(Boolean);
  return groups
    .map(({ title, rows }) => ({
      title,
      rows: rows.filter((row) => {
        if (environmentOnly && !row.setting) return false;
        const fields = [title, row.title, row.help, row.value, row.source]
          .join(" ")
          .toLowerCase();
        return terms.every((term) => fields.includes(term));
      }),
    }))
    .filter((group) => group.rows.length > 0);
}
