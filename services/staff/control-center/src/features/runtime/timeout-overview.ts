import { durationDays } from "./runtime-duration";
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
  const configured = (key: ResourceKey, defaultValue?: string) => {
    const value = version?.policy.resources[key];
    if (value !== undefined) {
      const { min, max } = runtimeResourceBounds[key];
      return Number.isInteger(value) && value >= min && value <= max
        ? seconds(value) +
            durationDays(value, locale) +
            text(" · в версии окружения", " · environment version")
        : unknown;
    }
    if (defaultValue !== undefined) return defaultValue;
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
  const modelDefault = (value: number) =>
    seconds(value) + text(" · по умолчанию", " · default");
  const modelWaitNote = text(
    " Ожидание ограничено оставшимся временем запроса и хода.",
    " The remaining request and turn time cap the wait.",
  );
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
          configured(
            "imagePullSeconds",
            text("В пределах запуска Pod", "Within Pod startup"),
          ),
          text(
            "При ошибках загрузки на узле отсчёт начинается с первого сообщения Pod об ожидании реестра. До этого действует общий срок запуска.",
            "The limit starts when the Pod first reports a registry pull failure. The overall startup deadline applies before then.",
          ),
          "policy.resources.imagePullSeconds · runtime-controller · podStartupProgress · WORKLOAD_WAITING_REGISTRY",
          "imagePullSeconds",
        ),
        row(
          text("Подготовка рабочей области", "Workspace initialization"),
          configured(
            "workspaceInitSeconds",
            text("В пределах запуска Pod", "Within Pod startup"),
          ),
          text(
            "Отдельный срок действует, пока работает контейнер подготовки. Ожидание тома входит в общий срок запуска.",
            "The limit applies while the workspace init container runs. The startup budget includes waiting for the volume.",
          ),
          "policy.resources.workspaceInitSeconds · runtime-controller · runtime.track · agent-runner · workspaceLockBudget",
          "workspaceInitSeconds",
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
            "Срок окружения до 7 суток заменяет значение контроллера по умолчанию. Отсчёт включает наблюдение за запуском Pod.",
            "A setting of up to 7 days overrides the controller default. Tracking includes Pod startup.",
          ),
          "policy.resources.turnSeconds · runtime-controller · RUNTIME_CONTROLLER_EXECUTION_TIMEOUT",
          "turnSeconds",
        ),
        row(
          text("Процесс и этап", "Workflow and step"),
          text("По версии процесса", "Workflow version"),
          text(
            "Вместо срока отдельного хода действует ближайший из сроков процесса и этапа. На время согласования отсчёт для процесса и ожидающего этапа приостанавливается. Параллельные этапы без согласования продолжают расходовать своё время. У согласования может быть свой срок.",
            "The earlier workflow or step deadline replaces the standalone turn limit. During approval, the workflow and waiting step timers pause. Timers for other active steps keep running. Approval can have its own deadline.",
          ),
          "Workflow.timeoutSeconds · WorkflowStep.timeoutSeconds · approvalTimeoutSeconds",
        ),
        row(
          text("Одно обращение к модели", "One model request"),
          configured("modelRequestSeconds", modelDefault(900)),
          text(
            "Общий срок запроса ограничен оставшимся временем хода. Поступление фрагментов не продлевает запрос.",
            "The remaining turn time limits the whole request. Incoming fragments do not extend it.",
          ),
          "policy.resources.modelRequestSeconds · agent-runner · modelRequestLimits · RunnerInput.BoundExecutionDeadline",
          "modelRequestSeconds",
        ),
        row(
          text("Ожидание первого фрагмента", "Wait for the first fragment"),
          configured("modelFirstDeltaSeconds", modelDefault(180)),
          text(
            "Первый фрагмент текста, рассуждения или аргументов инструмента завершает ожидание. Заголовки и служебные сообщения не учитываются.",
            "The first text, reasoning or tool argument fragment ends the wait. Headers and keepalives do not count.",
          ) + modelWaitNote,
          "policy.resources.modelFirstDeltaSeconds · agent-runner · modelRequestLimits",
          "modelFirstDeltaSeconds",
        ),
        row(
          text("Пауза между фрагментами", "Pause between fragments"),
          configured("modelIdleSeconds", modelDefault(120)),
          text(
            "После каждого фрагмента текста, рассуждения или аргументов инструмента отсчёт начинается заново. Служебные сообщения его не меняют.",
            "Each text, reasoning or tool argument fragment restarts this timer. Keepalives do not affect it.",
          ) + modelWaitNote,
          "policy.resources.modelIdleSeconds · agent-runner · modelRequestLimits",
          "modelIdleSeconds",
        ),
        row(
          text("Синхронный инструмент MCP", "Synchronous MCP tool"),
          configured(
            "toolSeconds",
            text("До 60 с · предел в коде", "Up to 60 s · code limit"),
          ),
          text(
            "Верхняя граница одного вызова в управляемой рабочей области. Отмена хода может завершить его раньше.",
            "Upper bound for a single managed workspace call. Cancelling the turn may end it sooner.",
          ),
          "policy.resources.toolSeconds · runtimecontract.MaximumSynchronousMCPToolTimeoutSeconds",
          "toolSeconds",
        ),
        row(
          text("Команда в рабочей области", "Workspace command"),
          configured(
            "commandSeconds",
            text("1–45 с · диапазон в коде", "1–45 s · code range"),
          ),
          text(
            "Действует меньший из сроков команды и инструмента с резервом в одну секунду на возврат результата.",
            "The command is limited by its own timeout and the tool budget minus one second for output.",
          ),
          "policy.resources.commandSeconds · agent-runner · timeout_seconds · managedworkspace.maximumCommandSeconds",
          "commandSeconds",
        ),
        row(
          text("Передача входных файлов", "Input file transfer"),
          baseline(120),
          text(
            "Отдельная настройка контроллера для передачи файлов.",
            "The controller has a separate limit for file transfer.",
          ) + installationNote,
          "runtime-controller · RUNTIME_CONTROLLER_FILE_TRANSFER_TIMEOUT",
        ),
        row(
          text("Передача результатов", "Result transfer"),
          configured(
            "resultTransferSeconds",
            text(
              "До 120 с на попытку, до 180 с с повторами",
              "Up to 120 s per attempt, 180 s including retries",
            ),
          ),
          text(
            "Указанный в окружении срок включает передачу файлов и все повторы до подтверждения публикации.",
            "File transfer and retries share a single deadline until publication is acknowledged.",
          ),
          "policy.resources.resultTransferSeconds · runtimecontract.CompletionStreamTimeout · callbackDeliveryTimeout",
          "resultTransferSeconds",
        ),
      ],
    },
    {
      title: text("Остановка и сохранение", "Stop and save"),
      rows: [
        row(
          text("Остановка хода", "Stop request"),
          configured("stopSeconds", baseline(5)),
          text(
            "Срок одного запроса контроллера на остановку. Время работы модели при этом не увеличивается.",
            "One controller request to stop the turn. It does not extend model execution.",
          ) + installationNote,
          "policy.resources.stopSeconds · runtime-controller · RUNTIME_CONTROLLER_REQUEST_TIMEOUT",
          "stopSeconds",
        ),
        row(
          text("Контрольная точка OpenCode", "OpenCode checkpoint"),
          configured(
            "checkpointSeconds",
            text("До 20 с · предел в коде", "Up to 20 s · code limit"),
          ),
          text(
            "После отмены исполнитель может сохранить локальное состояние без новых запросов к модели.",
            "After cancellation the runner may save offline state without further model requests.",
          ),
          "policy.resources.checkpointSeconds · agent-runner · codex.nativeCheckpointTimeout",
          "checkpointSeconds",
        ),
        row(
          text("Ожидание итога", "Terminal report"),
          configured(
            "terminalReportSeconds",
            text("До 120 с · предел в коде", "Up to 120 s · code limit"),
          ),
          text(
            "После остановки контроллер ждёт подтверждения итогового состояния.",
            "The controller waits for a final status report after stopping.",
          ),
          "policy.resources.terminalReportSeconds · runtime-controller · defaultTerminalCallbackGrace",
          "terminalReportSeconds",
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
