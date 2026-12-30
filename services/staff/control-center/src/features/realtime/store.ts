import { supportViewRef } from "@/shared/api/support-context";
import { isRecord } from "@/shared/lib/exact-object";
import {
  documentRequestSignal,
  documentRequestsSuspended,
  documentRequestsResumed,
} from "@/shared/api/document-lifetime";
import { defineStore } from "pinia";
import { onScopeDispose, reactive, ref } from "vue";

import type {
  AccessBinding,
  AccessRole,
  AccessSubject,
  Membership,
  NextAction,
  OidcGroup,
  PermissionDefinition,
  ProviderAccount,
  ProviderDefinition,
  RunEvent,
  RunGraph,
  RuntimeEnvironmentSet,
  SpeechTranscriptionAvailability,
  ReleaseUpdateStatus,
} from "@/shared/api/generated/openapi/types.gen";
import type { PlatformResourceKind } from "@/shared/api/generated/asyncapi/PlatformResourceKind";
import type { TelegramChannelWatchStatus } from "@/shared/api/generated/asyncapi/TelegramChannelWatchStatus";
import type { TelegramChannelAudience } from "@/shared/api/generated/asyncapi/TelegramChannelAudience";
import type { StreamKind } from "@/shared/api/generated/asyncapi/StreamKind";
import { csrfToken } from "@/shared/api/mutation";
import { runtimeConfig } from "@/shared/config/runtime";
import { usePlatformStore } from "@/features/platform/store";
import { useAssistantStore } from "@/features/assistant/store";
import { useRuntimeStore } from "@/features/runtime/store";
import { useProvidersStore } from "@/features/providers/store";
import { useAccessStore } from "@/features/access/store";
import { selectedProjectRef } from "@/shared/project-context";
import { currentLocale } from "@/shared/locale";
import {
  asProblem,
  notifyAuthoritativeUnauthorized,
} from "@/shared/api/problem";
import { spaceBootstrapStarts } from "./bootstrap-spacing";
import { requestRealtimeTicket } from "./ticket";
import { retireWebSocket } from "./socket-lifecycle";
import { decodeReleaseUpdateObservation } from "./release-update-observation";

export type StreamState = "connecting" | "live" | "offline" | "recovering";

interface ConnectionState {
  state: StreamState;
  attempt: number;
  lastHeartbeat?: string;
  problemCode?: string;
  problemTitle?: string;
}

interface ActiveRun {
  requestRef?: string;
  timer?: number;
  recoveryPending?: boolean;
}

interface SessionConnection {
  retryTicketAt?: number;
  ticketController?: AbortController;
  socket?: WebSocket;
  handshakeTimer?: number;
  responseTimer?: number;
  resumeDeadline?: number;
  stableAfter?: number;
  transientFailures: number;
  timer?: number;
  requestRef?: string;
  resumeRunRefs?: Set<string>;
  resumeReady?: boolean;
  telegramChannelWatchSupported?: boolean;
  releaseUpdateWatchSupported?: boolean;
  attempt: number;
  stopped: boolean;
}

interface TelegramChannelWatch {
  projectRef: string;
  audience: TelegramChannelAudience;
  notify: (status: TelegramChannelWatchStatus) => void;
  socket?: WebSocket;
  requestRef?: string;
}

interface ReleaseUpdateWatch {
  notify: (report: ReleaseUpdateStatus | null, reason?: "INTERRUPTED") => void;
  interrupted?: boolean;
  expiresAt?: number;
  socket?: WebSocket;
  requestRef?: string;
  expiryTimer?: number;
}

type PlatformKind = PlatformResourceKind;

const platformKinds = new Set<PlatformKind>([
  "PROJECT",
  "AGENT",
  "ARTIFACT",
  "INSTRUCTIONS",
  "WORKFLOW",
  "SCHEDULE",
  "INTEGRATION_CONNECTION",
  "INTEGRATION_GRANT",
  "MEMBERSHIP",
  "PLATFORM_MEMBERSHIP",
  "SYSTEM_ASSISTANT",
  "ROLE_IMAGE_RECIPE",
  "RUNTIME_ENVIRONMENT",
  "PROVIDER_ACCOUNT",
  "RUNTIME_SECRET",
  "MANAGED_CONFIGURATION",
  "RUNTIME_SELECTION",
  "RUN",
]);

const platformStreamRef = "PLATFORM";
const clientReconnectCloseCode = 4000;
// Браузер не разрешает передавать протокольный код 1002 в WebSocket.close().
const clientProtocolErrorCloseCode = 4002;
const fastReconnectLimit = 6;
export const gatewayRecoveryIntervalMs = 30_000;
export const webSocketHandshakeTimeoutMs = 10_000;
export const sessionResumeTimeoutMs = 30_000;
// Шлюз отправляет heartbeat каждые 15 с. Оставляем запас на чтение
// каталогов и графов даже при нескольких одновременных подписках.
const heartbeatTimeoutMs = 60_000;
// Два периода heartbeat после полной готовности отличают восстановление от
// короткого успешного подключения между двумя сбоями чтения каталога.
const recoveryStabilityMs = 30_000;
const maximumRetryJitterMs = 3_000;
// На время разрыва форма скрыта. Восстановление возможно только в пределах
// исходного допуска и короткого ожидания нового защищённого ответа.
const releaseUpdatePauseMs = 30_000;

export type PlatformSequenceOutcome =
  | "applied"
  | "duplicate"
  | "gap"
  | "invalid";

export function reducePlatformSequence(
  current: number,
  incoming: number,
): PlatformSequenceOutcome {
  if (
    !Number.isSafeInteger(current) ||
    current < 0 ||
    !Number.isSafeInteger(incoming) ||
    incoming < 1
  )
    return "invalid";
  if (incoming <= current) return "duplicate";
  if (incoming !== current + 1) return "gap";
  return "applied";
}

export function hasCompleteRunSnapshot(
  graph: RunGraph | undefined,
  events: Record<number, RunEvent> | undefined,
  cursor: number,
): boolean {
  if (!Number.isSafeInteger(cursor) || cursor < 0) return false;
  if ((graph?.sequence ?? -1) < cursor) return false;
  return cursor === 0 || Boolean(events?.[cursor]);
}

function recordField(
  value: Record<string, unknown>,
  field: string,
): Record<string, unknown> {
  const candidate = value[field];
  if (!isRecord(candidate))
    throw new Error(`Invalid realtime snapshot ${field}`);
  return candidate;
}

function entityArrayField<T extends { ref: string }>(
  value: Record<string, unknown>,
  field: string,
): T[] {
  const candidate = value[field];
  if (candidate === undefined) return [];
  if (
    !Array.isArray(candidate) ||
    candidate.some((item) => !isRecord(item) || typeof item.ref !== "string")
  )
    throw new Error(`Invalid realtime snapshot ${field}`);
  return candidate as T[];
}

function keyedArrayField<T extends { key: string }>(
  value: Record<string, unknown>,
  field: string,
): T[] {
  const candidate = value[field];
  if (candidate === undefined) return [];
  if (
    !Array.isArray(candidate) ||
    candidate.some((item) => !isRecord(item) || typeof item.key !== "string")
  )
    throw new Error(`Invalid realtime snapshot ${field}`);
  return candidate as T[];
}

function stringArrayField<T extends string>(
  value: Record<string, unknown>,
  field: string,
): T[] {
  const candidate = value[field];
  if (candidate === undefined) return [];
  if (
    !Array.isArray(candidate) ||
    candidate.some((item) => typeof item !== "string")
  )
    throw new Error(`Invalid realtime snapshot ${field}`);
  return candidate as T[];
}

function optionalStringField(
  value: Record<string, unknown>,
  field: string,
): string {
  const candidate = value[field];
  if (candidate === undefined) return "";
  if (typeof candidate !== "string")
    throw new Error(`Invalid realtime snapshot ${field}`);
  return candidate;
}

function requestRef(): string {
  return crypto.randomUUID().replaceAll("-", "");
}

function sessionStreamURL(): string {
  const url = new URL(runtimeConfig().realtimeUrl);
  url.pathname = `${url.pathname.replace(/\/$/, "")}/session/stream`;
  url.protocol = "wss:";
  url.searchParams.set("locale", currentLocale());
  return url.toString();
}

function hasStreamIdentity(
  value: Record<string, unknown>,
  kind: StreamKind,
  ref: string,
): boolean {
  return (
    value.streamKind === kind &&
    value.streamRef === ref &&
    Number.isSafeInteger(value.cursor) &&
    Number(value.cursor) >= 0
  );
}

export const useRealtimeStore = defineStore("realtime", () => {
  const state = reactive<Record<string, ConnectionState>>({});
  const platformState = reactive<ConnectionState>({
    state: "offline",
    attempt: 0,
  });
  const platformSequence = ref(0);
  const maintenanceChangeSequence = ref(0);
  const activeRuns = new Map<string, ActiveRun>();
  const runConsumers = new Map<string, Set<symbol>>();
  const screenRunConsumer = Symbol("run-screen");
  const session: SessionConnection = {
    attempt: 0,
    transientFailures: 0,
    stopped: false,
  };
  let platformWanted = false;
  let telegramChannel: TelegramChannelWatch | undefined;
  let releaseUpdate: ReleaseUpdateWatch | undefined;
  let platformSnapshotReady = false;
  let platformBootstrapCursor: number | undefined;
  let integrationCursor: number | undefined;
  const platform = usePlatformStore();
  const runtime = useRuntimeStore();
  const providers = useProvidersStore();
  const access = useAccessStore();

  function hasConsumers(): boolean {
    return platformWanted || activeRuns.size > 0;
  }

  function activeSocket(socket: WebSocket): boolean {
    return session.socket === socket && !session.stopped;
  }

  function activeTicketRequest(controller: AbortController): boolean {
    return (
      !controller.signal.aborted &&
      session.ticketController === controller &&
      !session.stopped &&
      hasConsumers()
    );
  }

  function clearHandshakeTimer(): void {
    if (session.handshakeTimer !== undefined)
      window.clearTimeout(session.handshakeTimer);
    session.handshakeTimer = undefined;
  }

  function releaseSocket(transient = false): WebSocket | undefined {
    const socket = session.socket;
    session.socket = undefined;
    session.requestRef = undefined;
    session.resumeRunRefs = undefined;
    session.resumeReady = false;
    session.resumeDeadline = undefined;
    session.stableAfter = undefined;
    clearRunRecoveries();
    clearHandshakeTimer();
    if (session.responseTimer !== undefined)
      window.clearTimeout(session.responseTimer);
    session.responseTimer = undefined;
    releaseUpdateDisconnected(socket, transient);
    return socket;
  }

  function watchResponse(socket: WebSocket): void {
    // Только принятые начальные снимки дают ещё до 30 с ожидания.
    // Жёсткая граница не сдвигается ни при повторах, ни при смене каталога.
    const deadline = session.resumeDeadline;
    const wait =
      deadline === undefined
        ? heartbeatTimeoutMs
        : Math.max(
            0,
            Math.min(sessionResumeTimeoutMs, deadline - performance.now()),
          );
    if (session.responseTimer !== undefined)
      window.clearTimeout(session.responseTimer);
    const timer = window.setTimeout(() => {
      if (session.responseTimer !== timer || !activeSocket(socket)) return;
      releaseSocket(true);
      retireWebSocket(
        socket,
        deadline === undefined
          ? "SESSION_HEARTBEAT_TIMEOUT"
          : "SESSION_RESUME_TIMEOUT",
      );
      scheduleReconnect(deadline === undefined);
    }, wait);
    session.responseTimer = timer;
  }

  function sessionResumeConfirmed(): boolean {
    return (
      session.resumeReady === true &&
      (!platformWanted ||
        (platformSnapshotReady && platformState.state === "live"))
    );
  }

  function completeSessionResume(): void {
    const socket = session.socket;
    if (!socket || !sessionResumeConfirmed()) return;
    // После полного подтверждения начинаем заново бюджет ошибок протокола.
    // Паузу для временных сбоев сбрасываем только при устойчивом потоке.
    session.attempt = 0;
    session.stableAfter ??= performance.now() + recoveryStabilityMs;
    session.resumeDeadline = undefined;
    watchResponse(socket);
    subscribeTelegramChannel();
    subscribeReleaseUpdate();
    for (const [runRef, active] of activeRuns)
      if (active.recoveryPending) scheduleRunRecovery(runRef);
  }

  function markOffline(): void {
    session.attempt = Math.min(session.attempt + 1, fastReconnectLimit);
    if (platformWanted) {
      Object.assign(platformState, {
        state: "offline",
        attempt: session.attempt,
      });
    }
    for (const runRef of activeRuns.keys()) {
      const previous = state[runRef];
      state[runRef] = {
        state: "offline",
        attempt: session.attempt,
        problemCode: previous?.problemCode,
        problemTitle: previous?.problemTitle,
      };
    }
  }

  function scheduleReconnect(
    transientOutage = false,
    retryAfterSeconds = 0,
  ): void {
    if (documentRequestSignal().aborted || session.stopped || !hasConsumers())
      return;
    const exhausted = session.attempt >= fastReconnectLimit;
    markOffline();
    if (session.timer !== undefined) window.clearTimeout(session.timer);
    session.timer = undefined;
    if (exhausted && !transientOutage) {
      session.stopped = true;
      return;
    }
    if (transientOutage)
      session.transientFailures = Math.min(
        session.transientFailures + 1,
        fastReconnectLimit,
      );
    const attempt = transientOutage
      ? Math.max(session.attempt, session.transientFailures)
      : session.attempt;
    const delay = exhausted
      ? gatewayRecoveryIntervalMs
      : Math.min(10_000, 500 * 2 ** Math.min(attempt, 5));
    // Общий сбой иначе одновременно запускает полные снимки во всех вкладках.
    // Браузер может группировать фоновые таймеры с точностью до секунды.
    const spread =
      typeof document !== "undefined" && document.hidden
        ? maximumRetryJitterMs
        : Math.min(delay, maximumRetryJitterMs);
    const jitter = transientOutage ? Math.floor(Math.random() * spread) : 0;
    const wait = Math.max(delay, retryAfterSeconds * 1000) + jitter;
    if (retryAfterSeconds > 0) session.retryTicketAt = Date.now() + wait;
    waitForReconnect(wait);
  }

  function waitForReconnect(delay: number): void {
    const timer = window.setTimeout(() => {
      if (session.timer !== timer) return;
      session.timer = undefined;
      session.retryTicketAt = undefined;
      void connect();
    }, delay);
    session.timer = timer;
  }

  function send(value: unknown): boolean {
    if (!session.socket || session.socket.readyState !== WebSocket.OPEN)
      return false;
    session.socket.send(JSON.stringify(value));
    return true;
  }

  function subscribeTelegramChannel(): void {
    const watch = telegramChannel;
    const socket = session.socket;
    if (
      !watch ||
      !socket ||
      watch.socket === socket ||
      !session.telegramChannelWatchSupported ||
      !sessionResumeConfirmed()
    )
      return;
    const ref = requestRef();
    if (
      send({
        type: "WATCH_TELEGRAM_CHANNEL",
        requestRef: ref,
        projectRef: watch.projectRef,
        audience: watch.audience,
      })
    ) {
      watch.socket = socket;
      watch.requestRef = ref;
    }
  }

  function watchTelegramChannel(
    projectRef: string,
    audience: TelegramChannelAudience,
    notify: TelegramChannelWatch["notify"],
  ): () => void {
    const watch: TelegramChannelWatch = { projectRef, audience, notify };
    telegramChannel = watch;
    updateVisibility();
    subscribeTelegramChannel();
    return () => {
      if (telegramChannel !== watch) return;
      telegramChannel = undefined;
      updateVisibility();
      if (watch.socket === session.socket && watch.requestRef)
        send({
          type: "UNWATCH_TELEGRAM_CHANNEL",
          requestRef: watch.requestRef,
        });
    };
  }

  function subscribeReleaseUpdate(): void {
    const watch = releaseUpdate;
    const socket = session.socket;
    if (
      !watch ||
      !socket ||
      watch.socket === socket ||
      !session.releaseUpdateWatchSupported ||
      !sessionResumeConfirmed()
    )
      return;
    const ref = requestRef();
    if (send({ type: "WATCH_RELEASE_UPDATE", requestRef: ref })) {
      watch.socket = socket;
      watch.requestRef = ref;
    }
  }

  function clearReleaseUpdateExpiry(watch: ReleaseUpdateWatch): void {
    if (watch.expiryTimer !== undefined) window.clearTimeout(watch.expiryTimer);
    watch.expiryTimer = undefined;
    watch.expiresAt = undefined;
    watch.interrupted = false;
  }

  function watchReleaseUpdate(
    notify: ReleaseUpdateWatch["notify"],
  ): () => void {
    const watch: ReleaseUpdateWatch = { notify };
    if (releaseUpdate) clearReleaseUpdateExpiry(releaseUpdate);
    releaseUpdate = watch;
    updateVisibility();
    subscribeReleaseUpdate();
    return () => {
      if (releaseUpdate !== watch) return;
      releaseUpdate = undefined;
      updateVisibility();
      clearReleaseUpdateExpiry(watch);
      if (watch.socket === session.socket && watch.requestRef)
        send({ type: "UNWATCH_RELEASE_UPDATE", requestRef: watch.requestRef });
    };
  }

  function clearReleaseUpdate(watch: ReleaseUpdateWatch): void {
    clearReleaseUpdateExpiry(watch);
    watch.notify(null);
  }

  function releaseUpdateDisconnected(
    socket: WebSocket | undefined,
    transient: boolean,
  ): void {
    const watch = releaseUpdate;
    if (!watch || (!watch.interrupted && (!socket || watch.socket !== socket)))
      return;
    watch.socket = undefined;
    watch.requestRef = undefined;
    if (transient) interruptReleaseUpdate(watch);
    else clearReleaseUpdate(watch);
  }

  function interruptReleaseUpdate(watch: ReleaseUpdateWatch): void {
    if (watch.interrupted) return;
    const now = Date.now();
    const deadline = Math.min(
      watch.expiresAt ?? Infinity,
      now + releaseUpdatePauseMs,
    );
    if (deadline <= now) {
      clearReleaseUpdate(watch);
      return;
    }
    clearReleaseUpdateExpiry(watch);
    watch.interrupted = true;
    watch.notify(null, "INTERRUPTED");
    expireReleaseUpdate(watch, deadline);
  }

  function expireReleaseUpdate(
    watch: ReleaseUpdateWatch,
    deadline: number,
  ): void {
    const remaining = deadline - Date.now();
    if (remaining <= 0) {
      clearReleaseUpdate(watch);
      return;
    }
    watch.expiresAt = deadline;
    // Отсчёт продолжается и при потере сокета. Поздний таймер предыдущего
    // ответа не должен отозвать новый результат той же подписки.
    const timer = window.setTimeout(
      () => {
        if (releaseUpdate === watch && watch.expiryTimer === timer)
          expireReleaseUpdate(watch, deadline);
      },
      Math.min(remaining, 2_147_483_647),
    );
    watch.expiryTimer = timer;
  }

  function applyReleaseUpdateEnvelope(
    socket: WebSocket,
    envelope: Record<string, unknown>,
  ): void {
    const watch = releaseUpdate;
    if (
      !watch ||
      watch.socket !== socket ||
      watch.requestRef !== envelope.requestRef
    )
      return;
    const observation = decodeReleaseUpdateObservation(envelope);
    if (!observation) {
      failProtocol(socket, "INVALID_RELEASE_UPDATE_WATCH_STATUS");
      return;
    }
    if (observation.outcome === "UNSUPPORTED" && !watch.interrupted) return;
    if (observation.outcome === "UNAVAILABLE") {
      interruptReleaseUpdate(watch);
      return;
    }
    if (observation.outcome !== "READY") {
      clearReleaseUpdate(watch);
      return;
    }
    const now = Date.now();
    const deadline = observation.validUntil;
    if (deadline !== undefined && deadline <= now) {
      clearReleaseUpdate(watch);
      return;
    }
    // Фоновая вкладка могла задержать таймер. Старые поля истекли даже
    // тогда, когда пришёл новый разрешённый ответ с тем же содержимым.
    if (watch.expiresAt !== undefined && watch.expiresAt <= now)
      clearReleaseUpdate(watch);
    else clearReleaseUpdateExpiry(watch);
    watch.notify(observation.report);
    if (deadline !== undefined) expireReleaseUpdate(watch, deadline);
  }

  function subscribeRun(runRef: string): void {
    const active = activeRuns.get(runRef);
    if (!active) return;
    const nextRequestRef = requestRef();
    active.requestRef = nextRequestRef;
    state[runRef] = {
      state: "recovering",
      attempt: state[runRef]?.attempt ?? session.attempt,
    };
    send({
      type: "SUBSCRIBE_RUN",
      requestRef: nextRequestRef,
      runRef,
      afterSequence: platform.graphs[runRef]?.sequence ?? 0,
    });
  }

  function clearRunRecovery(active: ActiveRun): void {
    if (active.timer !== undefined) window.clearTimeout(active.timer);
    active.timer = undefined;
    active.recoveryPending = false;
  }

  function clearRunRecoveries(): void {
    for (const active of activeRuns.values()) clearRunRecovery(active);
  }

  function scheduleRunRecovery(runRef: string): void {
    const active = activeRuns.get(runRef);
    const socket = session.socket;
    if (!active || !socket || socket.readyState !== WebSocket.OPEN) return;
    clearRunRecovery(active);
    // Начальный rejoin владеет requestRef до подтверждения всех потоков.
    if (!sessionResumeConfirmed()) {
      active.recoveryPending = true;
      return;
    }
    const previousRequestRef = active.requestRef;
    const attempt = (state[runRef]?.attempt ?? 0) + 1;
    state[runRef] = { ...state[runRef], state: "recovering", attempt };
    const delay = Math.min(10_000, 500 * 2 ** Math.min(attempt, 5));
    const timer = window.setTimeout(() => {
      // Старый callback не меняет подписку после reconnect, ready или supersession.
      if (
        active.timer !== timer ||
        activeRuns.get(runRef) !== active ||
        active.requestRef !== previousRequestRef ||
        !activeSocket(socket)
      )
        return;
      active.timer = undefined;
      subscribeRun(runRef);
    }, delay);
    active.timer = timer;
  }

  function failProtocol(socket: WebSocket, reason: string): void {
    if (activeSocket(socket))
      socket.close(clientProtocolErrorCloseCode, reason);
  }

  function processPlatformEnvelope(
    socket: WebSocket,
    envelope: Record<string, unknown>,
  ): boolean {
    if (!hasStreamIdentity(envelope, "PLATFORM", platformStreamRef))
      return false;
    if (envelope.requestRef !== session.requestRef) return true;
    const cursor = Number(envelope.cursor);
    if (envelope.type === "PLATFORM_RESYNC_REQUIRED") {
      if (envelope.reason !== "AUTHORITATIVE_READ_REQUIRED") return false;
      Object.assign(platformState, {
        state: "recovering",
        attempt: session.attempt,
      });
      // Platform cursor не несёт безопасной delta и не позволяет частично
      // восстановить все каталоги. Следующее соединение обязано запросить
      // полный типизированный snapshot того же project scope.
      platformSnapshotReady = false;
      platformBootstrapCursor = undefined;
      socket.close(clientReconnectCloseCode, "PLATFORM_RESYNC_REQUIRED");
      return true;
    }
    if (envelope.type === "PLATFORM_SNAPSHOT") {
      if (
        (envelope.mode !== "BOOTSTRAP" && envelope.mode !== "DELTA") ||
        typeof envelope.kind !== "string" ||
        !platformKinds.has(envelope.kind as PlatformKind) ||
        !isRecord(envelope.snapshot) ||
        (envelope.projectRef !== undefined &&
          typeof envelope.projectRef !== "string") ||
        envelope.projectRef !== selectedProjectRef()
      )
        return false;
      if (envelope.mode === "DELTA") {
        if (
          !platformSnapshotReady ||
          platformBootstrapCursor !== undefined ||
          typeof envelope.eventName !== "string"
        )
          return false;
        const outcome = reducePlatformSequence(platformSequence.value, cursor);
        if (outcome === "duplicate") return true;
        if (outcome !== "applied") {
          platformSnapshotReady = false;
          platformBootstrapCursor = undefined;
          socket.close(clientReconnectCloseCode, "PLATFORM_GAP_DETECTED");
          return true;
        }
      } else {
        if (
          platformBootstrapCursor !== undefined &&
          cursor !== platformBootstrapCursor
        )
          return false;
        platformBootstrapCursor = cursor;
        platformSnapshotReady = false;
      }
      const kind = envelope.kind as PlatformKind;
      if (kind === "RUNTIME_ENVIRONMENT") {
        const catalog = recordField(envelope.snapshot, "catalog");
        const values = entityArrayField<RuntimeEnvironmentSet>(
          catalog,
          "environments",
        );
        const scope = selectedProjectRef();
        runtime.applyEnvironmentSnapshot(scope, values);
        platform.applyPlatformSnapshot(kind, scope, { catalog });
        platform.applyPlatformSnapshot("RUNTIME_SELECTION", scope, {
          catalog,
        });
      } else if (kind === "PROVIDER_ACCOUNT") {
        const catalog = recordField(envelope.snapshot, "catalog");
        if (
          catalog.providerCatalogUnavailable !== undefined &&
          typeof catalog.providerCatalogUnavailable !== "boolean"
        )
          return false;
        const unavailable = catalog.providerCatalogUnavailable === true;
        if (!unavailable) {
          // Проверяем каталог до первого изменения store.
          const accounts = entityArrayField<ProviderAccount>(
            catalog,
            "accounts",
          );
          const nextPage = optionalStringField(
            recordField(catalog, "page"),
            "nextPageToken",
          );
          const actions = stringArrayField<NextAction>(catalog, "nextActions");
          const definitions = keyedArrayField<ProviderDefinition>(
            catalog,
            "providerDefinitions",
          );
          const definitionsPage = optionalStringField(
            recordField(catalog, "providerDefinitionsPage"),
            "nextPageToken",
          );
          entityArrayField(catalog, "runtimes");
          providers.applySnapshot(
            accounts,
            nextPage,
            actions,
            definitions,
            definitionsPage,
          );
          platform.applyPlatformSnapshot(
            "RUNTIME_SELECTION",
            selectedProjectRef(),
            {
              catalog,
            },
          );
        } else {
          providers.applyUnavailableCatalog();
        }
        platform.markRealtimeSnapshot(kind, selectedProjectRef(), catalog);
      } else if (kind === "MEMBERSHIP") {
        const catalog = recordField(envelope.snapshot, "catalog");
        access.applySnapshot({
          scopeProjectRef: selectedProjectRef(),
          permissions: keyedArrayField<PermissionDefinition>(
            catalog,
            "permissions",
          ),
          subjects: entityArrayField<AccessSubject>(catalog, "accessSubjects"),
          subjectNextPageToken: optionalStringField(
            recordField(catalog, "accessSubjectsPage"),
            "nextPageToken",
          ),
          groups: entityArrayField<OidcGroup>(catalog, "oidcGroups"),
          groupNextPageToken: optionalStringField(
            recordField(catalog, "oidcGroupsPage"),
            "nextPageToken",
          ),
          roles: entityArrayField<AccessRole>(catalog, "accessRoles"),
          roleNextPageToken: optionalStringField(
            recordField(catalog, "accessRolesPage"),
            "nextPageToken",
          ),
          bindings: entityArrayField<AccessBinding>(catalog, "accessBindings"),
          bindingNextPageToken: optionalStringField(
            recordField(catalog, "accessBindingsPage"),
            "nextPageToken",
          ),
          projectMemberships: entityArrayField<Membership>(
            catalog,
            "memberships",
          ),
        });
        platform.applyPlatformSnapshot(
          kind,
          envelope.projectRef,
          envelope.snapshot,
          envelope.mode === "DELTA",
        );
      } else {
        // При восстановлении пропущенный отзыв за первой страницей приходит
        // как снимок подключений без отдельной дельты. Другие части снимка
        // уже могли продвинуть общую позицию до чтения подключений.
        const integrations =
          kind === "INTEGRATION_CONNECTION" || kind === "INTEGRATION_GRANT";
        platform.applyPlatformSnapshot(
          kind,
          envelope.projectRef,
          envelope.snapshot,
          integrations &&
            (envelope.mode === "DELTA" ||
              (integrationCursor !== undefined &&
                cursor !== integrationCursor &&
                Boolean(platform.integrationConnectionNextPageToken))),
        );
        if (integrations) integrationCursor = cursor;
      }
      if (activeSocket(socket)) {
        if (
          envelope.mode === "BOOTSTRAP" &&
          session.resumeDeadline !== undefined
        )
          watchResponse(socket);
        platformSequence.value = cursor;
        if (
          envelope.mode === "DELTA" &&
          (envelope.eventName === "AGENT_CHANGED" ||
            envelope.eventName === "AGENT_RUNTIME_CHANGED" ||
            envelope.eventName === "AGENT_INSTRUCTIONS_DRAFT_CHANGED" ||
            envelope.eventName === "INSTRUCTIONS_PUBLISHED")
        )
          void useAssistantStore().invalidateProjectAssistantFromRealtime(
            envelope.projectRef,
          );
      }
      return true;
    }
    if (envelope.type === "PLATFORM_CURSOR") {
      const maintenanceChanged =
        envelope.eventName === "INSTALLATION_MAINTENANCE_CHANGED";
      if (
        !platformSnapshotReady ||
        typeof envelope.eventName !== "string" ||
        typeof envelope.kind !== "string" ||
        !platformKinds.has(envelope.kind as PlatformKind) ||
        (maintenanceChanged &&
          (envelope.kind !== "RUN" || envelope.projectRef !== undefined)) ||
        (envelope.projectRef !== undefined &&
          typeof envelope.projectRef !== "string")
      )
        return false;
      const outcome = reducePlatformSequence(platformSequence.value, cursor);
      if (outcome === "duplicate") return true;
      if (outcome !== "applied") {
        platformSnapshotReady = false;
        platformBootstrapCursor = undefined;
        socket.close(clientReconnectCloseCode, "PLATFORM_GAP_DETECTED");
        return true;
      }
      platformSequence.value = cursor;
      if (maintenanceChanged) maintenanceChangeSequence.value = cursor;
      platformSnapshotReady = true;
      return true;
    }
    if (envelope.type === "PLATFORM_READY") {
      const availableKinds = envelope.availableKinds;
      const fullBootstrap = Array.isArray(availableKinds);
      if (
        (availableKinds !== undefined && !Array.isArray(availableKinds)) ||
        (Array.isArray(availableKinds) &&
          availableKinds.some(
            (kind) =>
              typeof kind !== "string" ||
              !platformKinds.has(kind as PlatformKind),
          )) ||
        (Array.isArray(availableKinds) &&
          new Set(availableKinds).size !== availableKinds.length) ||
        (availableKinds === undefined &&
          (!platformSnapshotReady || platformBootstrapCursor !== undefined))
      )
        return false;
      if (
        (!fullBootstrap && cursor !== platformSequence.value) ||
        (platformBootstrapCursor !== undefined &&
          cursor !== platformBootstrapCursor)
      ) {
        platformSnapshotReady = false;
        platformBootstrapCursor = undefined;
        socket.close(
          clientReconnectCloseCode,
          "PLATFORM_READY_CURSOR_MISMATCH",
        );
        return true;
      }
      if (Array.isArray(availableKinds)) {
        platformSequence.value = cursor;
        platform.applyRealtimeAvailability(
          availableKinds as PlatformKind[],
          selectedProjectRef(),
        );
        if (!availableKinds.includes("MEMBERSHIP")) access.clearOwnerState();
        if (!availableKinds.includes("RUNTIME_ENVIRONMENT"))
          runtime.applyEnvironmentSnapshot(selectedProjectRef(), []);
        if (!availableKinds.includes("PROVIDER_ACCOUNT")) {
          providers.applySnapshot([], undefined, []);
        }
      }
      platformSnapshotReady = true;
      platformBootstrapCursor = undefined;
      if (platformWanted) {
        Object.assign(platformState, {
          state: "live",
          attempt: 0,
          problemCode: undefined,
          problemTitle: undefined,
        });
      }
      completeSessionResume();
      return true;
    }
    return false;
  }

  // Сохраняем Promise и прежнюю microtask-границу последовательной обработки envelope.
  // eslint-disable-next-line @typescript-eslint/require-await
  async function processRunEnvelope(
    socket: WebSocket,
    envelope: Record<string, unknown>,
  ): Promise<boolean> {
    if (envelope.streamKind !== "RUN" || typeof envelope.streamRef !== "string")
      return false;
    const runRef = envelope.streamRef;
    if (envelope.type === "STREAM_PROBLEM") return false;
    const active = activeRuns.get(runRef);
    if (!active) return true;
    if (!hasStreamIdentity(envelope, "RUN", runRef)) return false;
    if ("requestRef" in envelope && envelope.requestRef !== active.requestRef)
      return true;
    const cursor = Number(envelope.cursor);
    if (envelope.type === "RUN_GRAPH_SNAPSHOT") {
      if (!isRecord(envelope.snapshot) || envelope.snapshot.runRef !== runRef)
        return false;
      const snapshot = envelope.snapshot as unknown as RunGraph;
      if (
        snapshot.sequence !== cursor ||
        !Array.isArray(snapshot.nodes) ||
        !Array.isArray(snapshot.edges)
      )
        return false;
      const previous = state[runRef];
      const keepLive = previous?.state === "live" && sessionResumeConfirmed();
      const recovering: ConnectionState = {
        state: "recovering",
        attempt: previous?.attempt ?? 0,
      };
      try {
        platform.applyRunReadinessSnapshot(snapshot, envelope.runs);
      } catch {
        state[runRef] = recovering;
        return false;
      }
      if (!keepLive) state[runRef] = recovering;
      if (
        activeSocket(socket) &&
        session.resumeDeadline !== undefined &&
        envelope.requestRef === session.requestRef
      )
        watchResponse(socket);
      return true;
    }
    if (envelope.type === "RUN_EVENT") {
      if (!isRecord(envelope.event)) return false;
      const event = envelope.event as unknown as RunEvent;
      if (event.runRef !== runRef || event.sequence !== cursor) return false;
      const outcome = platform.applyRunEvent(event);
      if (outcome === "gap") {
        scheduleRunRecovery(runRef);
      } else if (outcome === "invalid") {
        failProtocol(socket, "INVALID_RUN_DELTA");
      }
      return true;
    }
    if (envelope.type === "RUN_READY") {
      if (
        !platform.hasRunReadinessSnapshot(runRef, cursor) &&
        !hasCompleteRunSnapshot(
          platform.graphs[runRef],
          platform.events[runRef],
          cursor,
        )
      ) {
        scheduleRunRecovery(runRef);
        return true;
      }
      clearRunRecovery(active);
      state[runRef] = { state: "live", attempt: 0 };
      return true;
    }
    if (envelope.type === "RUN_RESYNC_REQUIRED") {
      if (typeof envelope.reason !== "string") return false;
      state[runRef] = {
        state: "recovering",
        attempt: state[runRef]?.attempt ?? 0,
        problemCode: envelope.reason,
      };
      return true;
    }
    return envelope.type === "RUN_UNSUBSCRIBED";
  }

  function processHeartbeat(envelope: Record<string, unknown>): boolean {
    if (
      envelope.type !== "STREAM_HEARTBEAT" ||
      typeof envelope.serverTime !== "string" ||
      typeof envelope.streamKind !== "string" ||
      typeof envelope.streamRef !== "string" ||
      !Number.isSafeInteger(envelope.cursor) ||
      Number(envelope.cursor) < 0
    )
      return false;
    const cursor = Number(envelope.cursor);
    if (
      envelope.streamKind === "PLATFORM" &&
      envelope.streamRef === platformStreamRef
    ) {
      if (
        !platformSnapshotReady ||
        platformBootstrapCursor !== undefined ||
        cursor !== platformSequence.value
      )
        return false;
      if (envelope.speechTranscription !== undefined) {
        if (!isRecord(envelope.speechTranscription)) return false;
        const speech = envelope.speechTranscription;
        if (
          typeof speech.available !== "boolean" ||
          typeof speech.reason !== "string" ||
          (speech.validUntil !== undefined &&
            typeof speech.validUntil !== "string")
        )
          return false;
        platform.applySpeechAvailability(
          speech as unknown as SpeechTranscriptionAvailability,
        );
      }
      if (platformWanted)
        Object.assign(platformState, {
          state: "live",
          attempt: 0,
          lastHeartbeat: envelope.serverTime,
        });
      if (
        sessionResumeConfirmed() &&
        session.stableAfter !== undefined &&
        performance.now() >= session.stableAfter
      )
        session.transientFailures = 0;
      completeSessionResume();
      return true;
    }
    if (envelope.streamKind === "RUN" && !activeRuns.has(envelope.streamRef))
      return true;
    if (envelope.streamKind === "RUN") {
      if (
        !platform.hasRunReadinessSnapshot(envelope.streamRef, cursor) &&
        !hasCompleteRunSnapshot(
          platform.graphs[envelope.streamRef],
          platform.events[envelope.streamRef],
          cursor,
        )
      )
        return false;
      const active = activeRuns.get(envelope.streamRef);
      if (active) clearRunRecovery(active);
      state[envelope.streamRef] = {
        state: "live",
        attempt: 0,
        lastHeartbeat: envelope.serverTime,
      };
      return true;
    }
    return false;
  }

  function processStreamProblem(envelope: Record<string, unknown>): boolean {
    if (
      envelope.type !== "STREAM_PROBLEM" ||
      typeof envelope.streamKind !== "string" ||
      typeof envelope.streamRef !== "string" ||
      typeof envelope.code !== "string" ||
      typeof envelope.title !== "string" ||
      typeof envelope.retryable !== "boolean"
    )
      return false;
    if (envelope.streamKind === "RUN") {
      // Начальная подписка может завершиться уже после повторного открытия
      // того же запуска. Отказ меняет только ожидаемый состав её SESSION_READY.
      if (envelope.requestRef === session.requestRef)
        session.resumeRunRefs?.delete(envelope.streamRef);
      const active = activeRuns.get(envelope.streamRef);
      if (!active || envelope.requestRef !== active.requestRef) return true;
      if (envelope.code === "RUN_UNAVAILABLE")
        platform.clearRunReadinessSnapshot(envelope.streamRef);
      state[envelope.streamRef] = {
        state: envelope.retryable ? "recovering" : "offline",
        attempt: state[envelope.streamRef]?.attempt ?? 0,
        problemCode: envelope.code,
        problemTitle: envelope.title,
      };
      if (envelope.retryable) scheduleRunRecovery(envelope.streamRef);
      else clearRunRecovery(active);
      return true;
    }
    if (
      envelope.streamKind === "PLATFORM" &&
      envelope.streamRef === platformStreamRef &&
      envelope.requestRef === session.requestRef
    ) {
      platformSnapshotReady = false;
      platformBootstrapCursor = undefined;
      Object.assign(platformState, {
        state: envelope.retryable ? "recovering" : "offline",
        problemCode: envelope.code,
        problemTitle: envelope.title,
      });
      // Шлюз отправляет полный набор каталогов только при SESSION_RESUME.
      // После ошибки курсора следующий heartbeat не восстанавливает снимок.
      if (envelope.retryable && envelope.code === "PLATFORM_UNAVAILABLE") {
        const socket = releaseSocket(true);
        if (socket) retireWebSocket(socket, "PLATFORM_UNAVAILABLE");
        scheduleReconnect(true);
      }
      return true;
    }
    return false;
  }

  async function processEnvelope(
    socket: WebSocket,
    envelope: Record<string, unknown>,
  ): Promise<void> {
    if (envelope.type === "SESSION_PROBLEM") {
      if (
        typeof envelope.code !== "string" ||
        typeof envelope.title !== "string" ||
        typeof envelope.retryable !== "boolean"
      ) {
        failProtocol(socket, "INVALID_SESSION_PROBLEM");
        return;
      }
      platformSnapshotReady = false;
      platformBootstrapCursor = undefined;
      Object.assign(platformState, {
        state: envelope.retryable ? "recovering" : "offline",
        problemCode: envelope.code,
        problemTitle: envelope.title,
      });
      for (const runRef of activeRuns.keys()) {
        state[runRef] = {
          state: envelope.retryable ? "recovering" : "offline",
          attempt: state[runRef]?.attempt ?? 0,
          problemCode: envelope.code,
          problemTitle: envelope.title,
        };
      }
      if (!envelope.retryable) {
        session.stopped = true;
        disconnect("SESSION_TERMINAL");
        if (envelope.status === 401 || envelope.status === 403)
          notifyAuthoritativeUnauthorized();
      }
      return;
    }
    if (envelope.type === "SESSION_READY") {
      const expectedRefs = new Set<string>([
        platformStreamRef,
        ...(session.resumeRunRefs ?? []),
      ]);
      const streams = Array.isArray(envelope.streams) ? envelope.streams : [];
      const validStreams =
        streams.length === expectedRefs.size &&
        streams.every((stream) => {
          if (!isRecord(stream)) return false;
          const ref = stream.streamRef;
          const kind = stream.streamKind;
          const cursor = stream.cursor;
          if (
            typeof ref !== "string" ||
            !Number.isSafeInteger(cursor) ||
            Number(cursor) < 0 ||
            (kind !== "PLATFORM" && kind !== "RUN")
          )
            return false;
          if (!expectedRefs.delete(ref)) return false;
          if ((kind === "PLATFORM") !== (ref === platformStreamRef))
            return false;
          if (ref === platformStreamRef)
            return cursor === platformSequence.value;
          return (
            // Снимок прежней подписки не подтверждает готовность новой.
            // Новая ждёт собственные RUN_GRAPH_SNAPSHOT и RUN_READY.
            activeRuns.get(ref)?.requestRef !== session.requestRef ||
            platform.hasRunReadinessSnapshot(ref, Number(cursor)) ||
            hasCompleteRunSnapshot(
              platform.graphs[ref],
              platform.events[ref],
              Number(cursor),
            )
          );
        }) &&
        expectedRefs.size === 0;
      if (envelope.requestRef !== session.requestRef || !validStreams)
        failProtocol(socket, "INVALID_SESSION_READY");
      else {
        session.resumeReady = true;
        session.telegramChannelWatchSupported =
          envelope.telegramChannelWatch === true;
        session.releaseUpdateWatchSupported =
          envelope.releaseUpdateWatch === true;
        if (!session.releaseUpdateWatchSupported && releaseUpdate?.interrupted)
          clearReleaseUpdate(releaseUpdate);
        session.resumeRunRefs = undefined;
        completeSessionResume();
      }
      return;
    }
    if (envelope.type === "TELEGRAM_CHANNEL_STATUS") {
      const watch = telegramChannel;
      if (
        !watch ||
        watch.socket !== socket ||
        watch.requestRef !== envelope.requestRef
      )
        return;
      const status = envelope.status;
      if (
        watch.projectRef !== envelope.projectRef ||
        watch.audience !== envelope.audience ||
        (status !== "READY" &&
          status !== "CHANGED" &&
          status !== "FORBIDDEN" &&
          status !== "UNAVAILABLE")
      ) {
        failProtocol(socket, "INVALID_TELEGRAM_CHANNEL_STATUS");
        return;
      }
      watch.notify(status);
      return;
    }
    if (envelope.type === "RELEASE_UPDATE_WATCH_STATUS") {
      applyReleaseUpdateEnvelope(socket, envelope);
      return;
    }
    // Heartbeat не имеет requestRef: его область задают текущий socket и
    // подтверждённый stream/cursor, а не идентификатор запроса снимка.
    if (envelope.type === "STREAM_HEARTBEAT") {
      if (!processHeartbeat(envelope))
        failProtocol(socket, "INVALID_SESSION_ENVELOPE");
      return;
    }
    if (processPlatformEnvelope(socket, envelope)) return;
    if (await processRunEnvelope(socket, envelope)) return;
    if (!activeSocket(socket) || processStreamProblem(envelope)) return;
    failProtocol(socket, "INVALID_SESSION_ENVELOPE");
  }

  // Короткое переключение вкладок не должно расходовать новые билеты.
  // Долгая фоновая вкладка перестаёт запрашивать все каталоги при каждом событии.
  let hiddenTimer: number | undefined;
  let hiddenPaused = false;

  function clearHiddenTimer(): void {
    if (hiddenTimer !== undefined) window.clearTimeout(hiddenTimer);
    hiddenTimer = undefined;
  }

  function updateVisibility(): void {
    clearHiddenTimer();
    if (typeof document === "undefined") return;
    if (
      document.visibilityState !== "hidden" ||
      releaseUpdate ||
      telegramChannel
    ) {
      if (!hiddenPaused) return;
      hiddenPaused = false;
      void connect();
      return;
    }
    if (hiddenPaused || session.stopped || !hasConsumers()) return;
    const timer = window.setTimeout(() => {
      if (hiddenTimer !== timer) return;
      hiddenTimer = undefined;
      if (
        document.visibilityState !== "hidden" ||
        releaseUpdate ||
        telegramChannel ||
        session.stopped ||
        !hasConsumers()
      )
        return;
      hiddenPaused = true;
      platformSnapshotReady = false;
      platformBootstrapCursor = undefined;
      disconnect("DOCUMENT_HIDDEN");
      markOffline();
    }, 45_000);
    hiddenTimer = timer;
  }

  function markConnecting(): void {
    if (platformWanted)
      Object.assign(platformState, {
        state: "connecting",
        attempt: session.attempt,
      });
    for (const runRef of activeRuns.keys())
      state[runRef] = { state: "connecting", attempt: session.attempt };
  }

  // Первый запуск страницы допустим и в фоне. Продление сессии, смена
  // проекта и возврат документа сбрасывают счётчик попыток, но повторный
  // билет нужен только после показа вкладки или для явной подписки.
  let ticketRequested = false;

  function pauseHiddenReconnect(): boolean {
    if (
      (!ticketRequested && session.attempt === 0) ||
      typeof document === "undefined" ||
      document.visibilityState !== "hidden" ||
      releaseUpdate ||
      telegramChannel
    )
      return false;
    clearHiddenTimer();
    hiddenPaused = true;
    platformSnapshotReady = false;
    platformBootstrapCursor = undefined;
    if (platformWanted) platformState.state = "offline";
    for (const runRef of activeRuns.keys())
      state[runRef] = {
        ...state[runRef],
        state: "offline",
        attempt: session.attempt,
      };
    return true;
  }

  async function connect(): Promise<void> {
    if (hiddenPaused || supportViewRef()) return;
    if (hiddenTimer === undefined) updateVisibility();
    if (documentRequestSignal().aborted || session.stopped || !hasConsumers())
      return;
    if (session.ticketController || session.timer !== undefined) return;
    // Ограничение относится к выдаче билета для сеанса во всех проектах.
    // Смена области и восстановление документа отменяют прежний callback,
    // но новая попытка по-прежнему ждёт остаток Retry-After.
    const wait = (session.retryTicketAt ?? 0) - Date.now();
    if (wait > 0) {
      waitForReconnect(wait);
      return;
    }
    session.retryTicketAt = undefined;
    if (
      session.socket &&
      (session.socket.readyState === WebSocket.CONNECTING ||
        session.socket.readyState === WebSocket.OPEN)
    )
      return;
    if (pauseHiddenReconnect()) return;
    if (!navigator.onLine) {
      // Долгая потеря сети не должна блокировать следующее событие online.
      scheduleReconnect(true);
      return;
    }
    markConnecting();

    const controller = new AbortController();
    session.ticketController = controller;
    let ticket: string;
    try {
      // После разрыва даже действительный курсор может потребовать
      // нового снимка. Разносим по времени и такие запросы вкладок.
      if (!releaseUpdate && !telegramChannel) {
        const slot = spaceBootstrapStarts(
          controller.signal,
          platformSnapshotReady,
        );
        if (slot) await slot;
        if (!activeTicketRequest(controller) || pauseHiddenReconnect()) return;
      }
      const reconnecting = ticketRequested;
      ticketRequested = true;
      ticket = await requestRealtimeTicket(controller.signal);
      if (
        !activeTicketRequest(controller) ||
        (reconnecting && pauseHiddenReconnect())
      )
        return;
    } catch (error) {
      if (controller.signal.aborted) return;
      const problem = asProblem(error);
      if (
        problem.status === 401 ||
        problem.status === 403 ||
        !problem.retryable
      ) {
        session.stopped = true;
        markOffline();
        if (problem.status === 401 || problem.status === 403)
          notifyAuthoritativeUnauthorized();
      } else if (problem.status === 429 && problem.code === "RATE_LIMITED") {
        // Подписка на следующий запуск не должна сокращать паузу выдачи билета.
        scheduleReconnect(true, problem.retryAfterSeconds ?? 1);
      } else scheduleReconnect([0, 502, 503, 504].includes(problem.status));
      return;
    } finally {
      if (session.ticketController === controller)
        session.ticketController = undefined;
    }
    let socket: WebSocket;
    try {
      socket = new WebSocket(sessionStreamURL(), [
        "kodex.session.v2",
        `csrf.${csrfToken()}`,
        `ticket.${ticket}`,
      ]);
    } catch {
      scheduleReconnect();
      return;
    }
    session.socket = socket;
    let processing = Promise.resolve();
    socket.addEventListener("open", () => {
      if (!activeSocket(socket)) return;
      clearHandshakeTimer();
      platformBootstrapCursor = undefined;
      const sessionRequestRef = requestRef();
      session.requestRef = sessionRequestRef;
      const runs = [...activeRuns.keys()].sort().map((runRef) => {
        const active = activeRuns.get(runRef);
        if (active) active.requestRef = sessionRequestRef;
        state[runRef] = { state: "recovering", attempt: session.attempt };
        return {
          runRef,
          afterSequence: platform.graphs[runRef]?.sequence ?? 0,
        };
      });
      session.resumeRunRefs = new Set(runs.map(({ runRef }) => runRef));
      session.resumeReady = false;
      session.telegramChannelWatchSupported = false;
      session.releaseUpdateWatchSupported = false;
      send({
        type: "SESSION_RESUME",
        requestRef: sessionRequestRef,
        platformAfterSequence: platformSequence.value,
        platformSnapshotRequired: !platformSnapshotReady,
        ...(selectedProjectRef() ? { projectRef: selectedProjectRef() } : {}),
        runs,
      });
      if (platformWanted)
        Object.assign(platformState, {
          state: "recovering",
          attempt: session.attempt,
        });
      session.resumeDeadline = performance.now() + 2 * sessionResumeTimeoutMs;
      watchResponse(socket);
    });
    socket.addEventListener("message", (message) => {
      if (!activeSocket(socket)) return;
      if (typeof message.data !== "string" || message.data.length > 1_048_576) {
        failProtocol(socket, "INVALID_SESSION_FRAME");
        return;
      }
      let value: unknown;
      try {
        value = JSON.parse(message.data);
      } catch {
        failProtocol(socket, "INVALID_JSON");
        return;
      }
      if (!isRecord(value) || typeof value.type !== "string") {
        failProtocol(socket, "INVALID_SESSION_ENVELOPE");
        return;
      }
      processing = processing
        .then(() => {
          if (activeSocket(socket)) return processEnvelope(socket, value);
        })
        .catch(() => {
          if (activeSocket(socket))
            socket.close(clientReconnectCloseCode, "REALTIME_REDUCER_FAILED");
        });
    });
    socket.addEventListener("close", (event) => {
      if (session.socket !== socket) return;
      const transient = [1006, 1011, 1012, 1013].includes(event.code);
      // Штатные закрытия приложения уже сняли socket в disconnect. Для
      // оставшегося чистого закрытия без причины тоже будет новый билет.
      const rejoining =
        event.code === 1000 &&
        event.reason === "" &&
        session.attempt < fastReconnectLimit &&
        !session.stopped &&
        hasConsumers();
      releaseSocket(transient || rejoining);
      // После потери транспорта или перезапуска шлюза сохраняем редкие
      // попытки. Для нарушений протокола остаётся ограниченная серия.
      if (!session.stopped && hasConsumers()) scheduleReconnect(transient);
    });
    socket.addEventListener("error", () => {
      if (activeSocket(socket)) socket.close();
    });
    session.handshakeTimer = window.setTimeout(() => {
      if (!activeSocket(socket) || socket.readyState !== WebSocket.CONNECTING)
        return;
      releaseSocket(true);
      retireWebSocket(socket, "HANDSHAKE_TIMEOUT");
      scheduleReconnect(true);
    }, webSocketHandshakeTimeoutMs);
  }

  function openRun(runRef: string): void {
    retainRun(runRef, screenRunConsumer);
  }

  function retainRun(runRef: string, consumer: symbol): void {
    const consumers = runConsumers.get(runRef) ?? new Set<symbol>();
    consumers.add(consumer);
    runConsumers.set(runRef, consumers);
    if (activeRuns.has(runRef)) return;
    const active: ActiveRun = {};
    activeRuns.set(runRef, active);
    state[runRef] = { state: "connecting", attempt: session.attempt };
    session.stopped = false;
    if (session.socket?.readyState === WebSocket.OPEN) subscribeRun(runRef);
    else void connect();
  }

  function closeRun(runRef: string): void {
    releaseRun(runRef, screenRunConsumer);
  }

  // Отдельный владелец подписки не может отключить соседний экран или чат.
  function acquireRun(runRef: string): () => void {
    const consumer = Symbol("run-consumer");
    retainRun(runRef, consumer);
    let released = false;
    return () => {
      if (released) return;
      released = true;
      releaseRun(runRef, consumer);
    };
  }

  function releaseRun(runRef: string, consumer: symbol): void {
    const consumers = runConsumers.get(runRef);
    if (!consumers?.delete(consumer) || consumers.size > 0) return;
    runConsumers.delete(runRef);
    const active = activeRuns.get(runRef);
    if (!active) return;
    clearRunRecovery(active);
    if (session.socket?.readyState === WebSocket.OPEN) {
      send({ type: "UNSUBSCRIBE_RUN", requestRef: requestRef(), runRef });
    }
    activeRuns.delete(runRef);
    Reflect.deleteProperty(state, runRef);
    if (!hasConsumers()) disconnect("NO_SUBSCRIPTIONS");
  }

  function openPlatform(): void {
    if (platformWanted) return;
    platformWanted = true;
    session.stopped = false;
    Object.assign(platformState, {
      state: "connecting",
      attempt: session.attempt,
    });
    void connect();
  }

  function closePlatform(): void {
    platformWanted = false;
    Object.assign(platformState, {
      state: "offline",
      attempt: 0,
      lastHeartbeat: undefined,
      problemCode: undefined,
      problemTitle: undefined,
    });
    if (!hasConsumers()) {
      platformSequence.value = 0;
      maintenanceChangeSequence.value = 0;
      platformSnapshotReady = false;
      platformBootstrapCursor = undefined;
      disconnect("NO_SUBSCRIPTIONS");
    } else completeSessionResume();
  }

  function disconnect(reason: string): void {
    session.ticketController?.abort();
    session.ticketController = undefined;
    if (session.timer !== undefined) window.clearTimeout(session.timer);
    session.timer = undefined;
    session.attempt = 0;
    session.transientFailures = 0;
    const socket = releaseSocket(reason === "SESSION_RENEWED");
    if (socket) retireWebSocket(socket, reason);
  }

  function closeAll(): void {
    ticketRequested = false;
    clearHiddenTimer();
    hiddenPaused = false;
    session.stopped = true;
    telegramChannel = undefined;
    if (releaseUpdate) {
      clearReleaseUpdateExpiry(releaseUpdate);
      releaseUpdate.notify(null);
      releaseUpdate = undefined;
    }
    clearRunRecoveries();
    activeRuns.clear();
    runConsumers.clear();
    for (const runRef of Object.keys(state))
      Reflect.deleteProperty(state, runRef);
    platformWanted = false;
    platformSequence.value = 0;
    integrationCursor = undefined;
    maintenanceChangeSequence.value = 0;
    platformSnapshotReady = false;
    platformBootstrapCursor = undefined;
    Object.assign(platformState, {
      state: "offline",
      attempt: 0,
      lastHeartbeat: undefined,
      problemCode: undefined,
      problemTitle: undefined,
    });
    session.retryTicketAt = undefined;
    disconnect("STORE_CLOSED");
  }

  function refreshSession(renewedElsewhere = false): void {
    platformSnapshotReady = false;
    platformBootstrapCursor = undefined;
    disconnect("SESSION_RENEWED");
    session.stopped = false;
    if (hasConsumers() && pauseHiddenReconnect()) return;
    // Старая подписка закрывается сразу. После общего продления вкладки
    // запрашивают новые билеты и полные снимки в разное время.
    if (
      renewedElsewhere &&
      !hiddenPaused &&
      hasConsumers() &&
      !documentRequestSignal().aborted &&
      !releaseUpdate &&
      !telegramChannel
    ) {
      markConnecting();
      waitForReconnect(
        Math.max((session.retryTicketAt ?? 0) - Date.now(), 0) +
          Math.floor(Math.random() * maximumRetryJitterMs),
      );
      return;
    }
    void connect();
  }

  function changeProjectScope(): void {
    platformSequence.value = 0;
    maintenanceChangeSequence.value = 0;
    platformSnapshotReady = false;
    platformBootstrapCursor = undefined;
    disconnect("PROJECT_SCOPE_CHANGED");
    session.stopped = false;
    void connect();
  }

  function handleOnline(): void {
    if (session.retryTicketAt !== undefined) return;
    if (session.timer !== undefined) window.clearTimeout(session.timer);
    session.timer = undefined;
    void connect();
  }

  function suspendDocument(): void {
    // Сохраняем subscriptions/cursors для отменённого ухода и BFCache.
    session.stopped = true;
    disconnect("DOCUMENT_SUSPENDED");
  }
  function resumeDocument(): void {
    if (!hasConsumers()) return;
    session.stopped = false;
    void connect();
  }
  if (typeof document !== "undefined")
    document.addEventListener("visibilitychange", updateVisibility);
  window.addEventListener(documentRequestsSuspended, suspendDocument);
  window.addEventListener(documentRequestsResumed, resumeDocument);
  window.addEventListener("online", handleOnline);
  onScopeDispose(() => {
    if (typeof document !== "undefined")
      document.removeEventListener("visibilitychange", updateVisibility);
    window.removeEventListener(documentRequestsSuspended, suspendDocument);
    window.removeEventListener(documentRequestsResumed, resumeDocument);
    window.removeEventListener("online", handleOnline);
    closeAll();
  });

  return {
    state,
    platformState,
    platformSequence,
    maintenanceChangeSequence,
    watchTelegramChannel,
    watchReleaseUpdate,
    openRun,
    closeRun,
    acquireRun,
    openPlatform,
    closePlatform,
    closeAll,
    refreshSession,
    changeProjectScope,
  };
});
