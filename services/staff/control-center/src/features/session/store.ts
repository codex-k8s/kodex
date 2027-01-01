import {
  preferMaintenanceService,
  prefersMaintenanceService,
  rememberMaintenanceLink,
} from "@/shared/api/maintenance-link";
import { defineStore } from "pinia";
import { computed, nextTick, onScopeDispose, ref } from "vue";
import { clearProviderLifecycleAttempts } from "@/features/providers/lifecycle-attempt";
import { runtimeSecretReauthSuggestionStorageKey } from "@/features/runtime-secrets/reauth-suggestion";
import { environmentDraftReauthKey } from "@/features/runtime/environment-draft-reauth";
import { emailAttemptStorageKey } from "@/features/integrations/email-attempt";
import { mailboxCredentialRecoveryKey } from "@/features/integrations/email-credential-recovery";
import { mailboxSetupRecoveryKey } from "@/features/integrations/personal-email-recovery";
import { gitSourceRecoveryKey } from "@/features/managed-configurations/git-source";
import { clearWriteBackRecovery } from "@/features/managed-configurations/writeback/model";
import { clearPublicationAttempts } from "@/features/runtime/publication-attempt";
import { supportViewRef } from "@/shared/api/support-context";
import { sessionProbeRequested } from "@/shared/api/session-probe";

import {
  consumePendingBrowserIntent,
  createEmailReconciliationIntent,
  type EmailReconciliationIntent,
  createRuntimeEnvironmentPolicyIntent,
  createOrganizationAssistantEnvironmentIntent,
  type OrganizationAssistantEnvironmentIntent,
  createRuntimeSecretDraftIntent,
  createRuntimeSecretRevealIntent,
  oidcReauthIntentStorageKey,
  recordRuntimeEnvironmentPolicyReauthCompletion,
  runtimeEnvironmentPolicyReauthCompletionStorageKey,
  type OidcIntent,
  type RuntimeEnvironmentPolicyOperation,
} from "./reauth";
import {
  SessionRenewalBus,
  SessionRenewalCoordinator,
} from "./renewal-coordinator";

import { recordLoginReturnPath, takeLoginReturnPath } from "./login-return";

import { requestSignal } from "@/shared/api/client";
import {
  beginOwnerAuthorization,
  completeOwnerAuthorization,
  getOwnerSession,
  deleteOwnerSession,
  getBootstrapState,
  getRuntimeSecret,
  renewOwnerSession,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  BootstrapState,
  EmailReconciliationDecision,
  OwnerAuthorizationInput,
  OwnerSessionMetadata,
} from "@/shared/api/generated/openapi/types.gen";
import {
  authorizationCallback,
  AuthorizationCallbackError,
  authorizationRedirect,
  browserSessionIdentity,
  browserSessionTiming,
  type BrowserSessionTiming,
} from "./browser-session";
import { csrfToken, etag, idempotencyKey } from "@/shared/api/mutation";
import {
  asProblem,
  resetUnauthorizedNotification,
  AppProblem,
  unwrap,
} from "@/shared/api/problem";
import { runtimeConfig } from "@/shared/config/runtime";
import {
  clearIngressProxyRecovery,
  ingressProxyRecoveryCode,
} from "@/shared/api/proxy-session-recovery";
import {
  assertRuntimeResourceAddressIdentity,
  runtimeResourceAddressScope,
  runtimeResourceScopeKey,
  requireRuntimeOrganizationRef,
  type RuntimeResourceAddress,
  type RuntimeResourceScope,
} from "@/features/runtime/resource-scope";

export type SessionPhase =
  | "checking"
  | "maintenance"
  | "authenticated"
  | "unauthenticated"
  | "access-pending"
  | "forbidden"
  | "error";

const sessionRevisionKey = "kodex.session.revision";
const authorizationStateKey = "kodex.session.authorization-state";
const sessionRenewalRetryDelaysMs = [1_000, 5_000, 15_000, 60_000] as const;
const ownerSessionRetryDelaysMs = [250, 500, 1_000] as const;

function sessionRetryDelay(problem: AppProblem, attempt: number) {
  const delay = ownerSessionRetryDelaysMs[attempt];
  if (!problem.retryable || delay === undefined) return;
  if (problem.status !== 429) return delay;
  // Не держим форму входа заблокированной при длинном окне ограничения.
  const minimum = (problem.retryAfterSeconds ?? 1) * 1000;
  if (minimum <= 5_000) return Math.max(minimum, delay);
}
const runtimeSecretRevealPendingLifetimeMs = 5 * 60 * 1000;
const logoutSignalKey = "kodex.session.logout";
const renewalChannelName = "kodex.session";

export interface LoginCompletion {
  readonly kind:
    | "login"
    | "runtime-secret"
    | "runtime-secret-draft"
    | "runtime-environment-policy"
    | "organization-assistant-environment"
    | "email-reconciliation";
  readonly returnPath?: string;
}

interface PendingRuntimeSecretReveal {
  readonly expiresAt: number;
  readonly resourceScope: RuntimeResourceScope;
  readonly organizationRef: string;
  readonly secretRef: string;
}

async function withOwnerSessionRetry<T>(request: () => Promise<T>): Promise<T> {
  for (let attempt = 0; ; attempt += 1) {
    try {
      return await request();
    } catch (error) {
      const normalized = asProblem(error);
      const retryDelay = sessionRetryDelay(normalized, attempt);
      if (retryDelay === undefined) throw normalized;
      await new Promise<void>((resolve) =>
        globalThis.setTimeout(resolve, retryDelay),
      );
    }
  }
}

function ownerSessionRevision(etagValue?: string): number {
  const match = /^"([1-9][0-9]*)"$/.exec(etagValue ?? "");
  const parsed = Number(match?.[1] ?? 0);
  if (!Number.isSafeInteger(parsed) || parsed < 1)
    throw new Error("Owner session revision is unavailable");
  return parsed;
}

// Продолжать показ решения можно только тому же пользователю с теми же
// правами и вне режима просмотра. Неполные данные не подтверждают переход.
function interactiveOwner(
  bootstrap: Partial<BootstrapState>,
): string | undefined {
  if (
    bootstrap.supportViewRef ||
    !bootstrap.organizationRef ||
    !bootstrap.currentUser?.ref ||
    !bootstrap.platformRole ||
    !Array.isArray(bootstrap.nextActions)
  )
    return;
  return JSON.stringify([
    bootstrap.organizationRef,
    bootstrap.currentUser.ref,
    bootstrap.platformRole,
    bootstrap.initialized,
    bootstrap.onboardingComplete,
    bootstrap.webOnlyReady,
    [...bootstrap.nextActions].sort(),
  ]);
}

export const useSessionStore = defineStore("session", () => {
  const phase = ref<SessionPhase>("checking");
  const authenticatedBootstrap = ref<BootstrapState>();

  function takeAuthenticatedBootstrap(): BootstrapState | undefined {
    const value = authenticatedBootstrap.value;
    authenticatedBootstrap.value = undefined;
    return value;
  }
  const problem = ref<AppProblem>();
  const metadata = ref<OwnerSessionMetadata>();
  let timing: BrowserSessionTiming | undefined;
  let metadataRequest: Promise<void> | undefined;
  const renewedElsewhere = ref(false);
  const connectionIdentity = computed(() =>
    phase.value === "authenticated" && metadata.value
      ? browserSessionIdentity(metadata.value)
      : "",
  );
  const revision = ref<number>(
    Number.parseInt(window.sessionStorage.getItem(sessionRevisionKey) ?? "0"),
  );
  const pendingRuntimeSecretRevealState = ref<PendingRuntimeSecretReveal>();
  const pendingEmailConfirmation = ref<{
    intent: EmailReconciliationIntent;
    expiresAt: number;
    current: number;
    owner?: string;
    consumed: boolean;
  }>();
  let generation = 0;
  // Метаданные могут обновить только проверенную пару bootstrap и сессии.
  // Во время сбоя сообщение соседней вкладки не открывает пустую оболочку.
  let bootstrapGeneration: number | undefined;
  const loginFailed = ref(false);
  let loginRedirectRequest: Promise<void> | undefined;
  let loginCompletionRequest: Promise<LoginCompletion> | undefined;
  let renewalTimer: number | undefined;
  let renewalRequest: Promise<void> | undefined;
  let coordinatedRenewalRequest: Promise<void> | undefined;
  let renewalController: AbortController | undefined;
  let renewalRetryTimer: number | undefined;
  let renewalFailures = 0;
  let retrySessionAt = 0;
  let loggingOut = false;
  let maintenanceChannel = false;
  let channelEpoch = 0;
  let maintenanceDeadline = 0;
  const tabId = crypto.randomUUID();
  const renewalChannel =
    typeof BroadcastChannel === "undefined"
      ? undefined
      : new BroadcastChannel(renewalChannelName);
  const renewalBus = new SessionRenewalBus(renewalChannel, revision.value);
  const renewalCoordinator = new SessionRenewalCoordinator(
    window.localStorage,
    tabId,
  );

  renewalBus.subscribe(() => {
    void refreshMetadata();
  });
  // Соседняя вкладка может только закрыть старый экран. Открыть новый
  // профиль можно лишь после проверки обеих частей сеанса на сервере.
  let sessionStartedAt = Date.now();
  function observeLogout(startedAt: unknown): void {
    if (
      loggingOut ||
      typeof startedAt !== "number" ||
      !Number.isSafeInteger(startedAt)
    )
      return;
    if (!metadata.value && phase.value !== "checking") {
      // Панель обслуживания остаётся на экране. Ответы фоновой сверки,
      // запущенной до выхода, больше не могут открыть прежний сеанс.
      if (phase.value === "maintenance" || phase.value === "error")
        generation++;
      return;
    }
    const overlapping = startedAt < sessionStartedAt;
    setUnauthenticated();
    if (overlapping) {
      // Ответ на прежний DELETE мог пересечься с новым входом. Ожидаем
      // размонтирования оболочки и не используем запросы, начатые до сигнала.
      const current = generation;
      void nextTick().then(() => {
        if (isCurrentSession(current)) return probe();
      });
    }
  }
  function logoutStorage(event: StorageEvent): void {
    if (event.key === logoutSignalKey && event.newValue)
      observeLogout(Number(event.newValue));
  }
  async function recheckAfterRotation(): Promise<void> {
    if (!canObserveSession()) return;
    const current = generation;
    // Начатое до сигнала чтение могло ещё видеть прежние cookie.
    await Promise.all([metadataRequest, renewalRequest]);
    if (isCurrentSession(current)) await refreshMetadata();
  }
  function sessionMessage(event: MessageEvent<unknown>): void {
    const data = event.data as { type?: unknown; startedAt?: unknown } | null;
    if (data?.type === "session-logout") observeLogout(data.startedAt);
    if (data?.type === "session-recheck") void recheckAfterRotation();
  }
  function finishLogout(startedAt: number): void {
    setUnauthenticated();
    try {
      window.localStorage.setItem(logoutSignalKey, String(startedAt));
      window.localStorage.removeItem(logoutSignalKey);
    } catch {
      try {
        renewalChannel?.postMessage({ type: "session-logout", startedAt });
      } catch {
        // При закрытии документа канал мог уже завершить работу.
      }
    }
  }
  window.addEventListener("storage", logoutStorage);
  renewalChannel?.addEventListener("message", sessionMessage);
  // При возврате из кеша visibilitychange может опередить pageshow.
  // До возобновления запросов документа закрываем старую оболочку и
  // отклоняем ответы, начатые до перехода на другую страницу.
  let suspendedGeneration: number | undefined;
  let restoringGeneration: number | undefined;
  let verifiedSupportRef: string | undefined;
  function restoring(): boolean {
    return restoringGeneration === generation && phase.value === "checking";
  }
  function suspendPage(event: PageTransitionEvent): void {
    if (!event.persisted || (!canObserveSession() && !restoring())) return;
    if (maintenanceChannel) {
      // После возврата из кеша права проверит отдельная панель без старой оболочки.
      closeSession(true);
      return;
    }
    suspendedGeneration = ++generation;
    authenticatedBootstrap.value = undefined;
    phase.value = "checking";
    pauseRenewal();
  }
  function showPage(): void {
    const suspended = suspendedGeneration;
    suspendedGeneration = undefined;
    if (suspended === undefined) handleWake();
    else if (isCurrentSession(suspended)) void restoreSession();
  }
  async function checkExpiredSession(now: number): Promise<void> {
    // Соседняя вкладка могла продлить время простоя. Локальная отметка
    // допускает только серверную сверку в пределах абсолютного срока.
    if (
      restoring() &&
      timing &&
      timing.absoluteDeadline > now &&
      retrySessionAt <= now &&
      metadata.value?.renewalMode === "BACKEND_REFRESH" &&
      renewalCoordinator.hasSuccessfulRenewal()
    )
      return await probe("restore");
    setUnauthenticated();
    return;
  }
  async function restoreSession(): Promise<void> {
    const current = generation;
    restoringGeneration = current;
    phase.value = "checking";
    // Дожидаемся освобождения предыдущей аренды. Её ответ после
    // pagehide уже не имеет права изменить текущую сессию.
    if (coordinatedRenewalRequest) await coordinatedRenewalRequest;
    if (!isCurrentSession(current) || !restoring()) return;
    const now = Date.now();
    if (!timing || timing.deadline <= now) {
      return await checkExpiredSession(now);
    }
    if (retrySessionAt > now) {
      renewalRetryTimer = window.setTimeout(
        () => {
          if (isCurrentSession(current) && restoring()) void restoreSession();
        },
        Math.min(retrySessionAt, timing.deadline) - now,
      );
      return;
    }
    if (
      timing.renewAt <= now &&
      metadata.value?.renewalMode === "BACKEND_REFRESH"
    )
      await renew();
    else await probe("restore");
  }
  const handleWake = (): void => {
    if (document.visibilityState === "hidden" || loggingOut || !metadata.value)
      return;
    if (!canObserveSession() || deferSessionTraffic()) return;
    if (phase.value === "error") {
      void refreshMetadata();
      return;
    }
    if (
      timing &&
      timing.renewAt <= Date.now() &&
      metadata.value.renewalMode === "BACKEND_REFRESH"
    ) {
      void renew();
    } else void refreshMetadata();
  };
  const handleProbeRequested = (): void => {
    void refreshMetadata();
  };
  document.addEventListener("visibilitychange", handleWake);
  window.addEventListener("pagehide", suspendPage);
  window.addEventListener("pageshow", showPage);
  window.addEventListener("focus", handleWake);
  window.addEventListener("online", handleWake);
  window.addEventListener(sessionProbeRequested, handleProbeRequested);
  onScopeDispose(() => {
    generation += 1;
    loggingOut = true;
    void cancelRenewal();
    window.removeEventListener("storage", logoutStorage);
    renewalChannel?.removeEventListener("message", sessionMessage);
    renewalBus.close();
    document.removeEventListener("visibilitychange", handleWake);
    window.removeEventListener("pagehide", suspendPage);
    window.removeEventListener("pageshow", showPage);
    window.removeEventListener("focus", handleWake);
    window.removeEventListener("online", handleWake);
    window.removeEventListener(sessionProbeRequested, handleProbeRequested);
  });
  const canLogout = computed(
    () => phase.value === "authenticated" && revision.value > 0,
  );

  function acceptMetadata(
    value: OwnerSessionMetadata,
    elapsedMs: number,
    observed = false,
  ): void {
    const received = Date.now();
    const next = browserSessionTiming(value, received, elapsedMs);
    if (
      metadata.value?.generation === value.generation &&
      value.version < metadata.value.version
    )
      throw new Error("Browser session metadata moved backwards");
    if (
      !metadata.value ||
      browserSessionIdentity(metadata.value) !== browserSessionIdentity(value)
    )
      renewedElsewhere.value =
        observed && metadata.value?.generation === value.generation;
    metadata.value = value;
    timing = next;
    // Без PUT шлюз не обновит истёкший доступ, даже если семейство сеанса
    // ещё активно. Не используем часы клиента для продления серверного срока.
    maintenanceDeadline = Math.min(
      next.deadline,
      received -
        elapsedMs +
        (Date.parse(value.accessExpiresAt) - Date.parse(value.serverTime)),
    );
    revision.value = value.sessionRevision;
    renewalBus.observeRevision(value.sessionRevision);
    window.sessionStorage.setItem(
      sessionRevisionKey,
      String(value.sessionRevision),
    );
    problem.value = undefined;
    clearIngressProxyRecovery();
  }

  async function redirectAuthorization(
    body: OwnerAuthorizationInput,
    returnPath?: string,
  ): Promise<void> {
    const current = generation;
    await cancelRenewal();
    const response = await unwrap(
      beginOwnerAuthorization({ body, signal: requestSignal() }),
    );
    if (current !== generation)
      throw new Error("Owner authorization was superseded");
    const target = authorizationRedirect(
      response.data.authorizationUrl,
      runtimeConfig().oidc.authority,
    );
    const state = new URL(target).searchParams.get("state");
    if (!state || !/^[A-Za-z0-9_-]{43}$/.test(state))
      throw new Error("Owner authorization state is unavailable");
    window.sessionStorage.setItem(authorizationStateKey, state);
    recordLoginReturnPath(window.sessionStorage, { state, path: returnPath });
    window.location.assign(target);
  }

  function canObserveSession(): boolean {
    return (
      !loggingOut &&
      bootstrapGeneration === generation &&
      (phase.value === "authenticated" || phase.value === "error")
    );
  }
  function canRenewSession(): boolean {
    return (
      !maintenanceChannel &&
      !loggingOut &&
      (phase.value === "authenticated" || restoring())
    );
  }
  function isCurrentSession(current: number): boolean {
    return current === generation && !loggingOut;
  }
  function sameSession(value: OwnerSessionMetadata): boolean {
    // Продление не меняет поколение. При смене профиля без нового
    // bootstrap запрещено повторно использовать прежние данные.
    if (metadata.value?.generation === value.generation) return true;
    setUnauthenticated();
    return false;
  }
  function ownerReadDeadline(): number {
    return phase.value === "authenticated" &&
      canObserveSession() &&
      !maintenanceChannel &&
      !verifiedSupportRef &&
      timing
      ? timing.deadline
      : 0;
  }

  // Проверка без смены фазы и без обновления cookie. Между чтениями
  // одного сеанса сверяем права владельца и запрашиваем ресурс заново.
  function captureOwnerRead(expected: BootstrapState) {
    const current = generation;
    const before = metadata.value;
    const owner = interactiveOwner(expected);
    const deadline = ownerReadDeadline();
    async function verify(
      signal: AbortSignal,
      read: () => Promise<boolean>,
    ): Promise<boolean> {
      const active = () =>
        !signal.aborted &&
        isCurrentSession(current) &&
        deadline > Date.now() &&
        ownerReadDeadline() > Date.now() &&
        !supportViewRef() &&
        !!owner &&
        interactiveOwner(expected) === owner;
      if (!active() || !before || !owner) return false;
      const readSession = async () => {
        const started = performance.now();
        const { data } = await unwrap(
          getOwnerSession({ signal: requestSignal(signal), cache: "no-store" }),
        );
        if (!active()) return;
        browserSessionTiming(data, Date.now(), performance.now() - started);
        if (
          before.generation !== data.generation ||
          before.sessionRevision !== data.sessionRevision ||
          !metadata.value ||
          metadata.value.generation !== data.generation ||
          metadata.value.sessionRevision !== data.sessionRevision ||
          metadata.value.version > data.version
        ) {
          setUnauthenticated();
          return;
        }
        return { data, started };
      };
      const first = await readSession();
      if (!first || !active()) return false;
      const bootstrap = await unwrap(
        getBootstrapState({ signal: requestSignal(signal), cache: "no-store" }),
      );
      if (!active()) return false;
      if (
        ownerSessionRevision(bootstrap.etag) !== first.data.sessionRevision ||
        interactiveOwner(bootstrap.data) !== owner
      ) {
        setUnauthenticated();
        return false;
      }
      const allowed = await read();
      if (!active()) return false;
      const last = await readSession();
      if (
        !last ||
        !active() ||
        !allowed ||
        browserSessionIdentity(last.data) !== browserSessionIdentity(first.data)
      )
        return false;
      // После отказа прокси при PUT прежний таймер уже израсходован.
      // Берём срок из последнего GET, не меняя отложенный повтор и аренду.
      if (
        problem.value?.code === ingressProxyRecoveryCode &&
        renewalRetryTimer === undefined &&
        retrySessionAt <= Date.now()
      ) {
        acceptMetadata(last.data, performance.now() - last.started, true);
        startRenewal();
      }
      return true;
    }

    return { deadline, verify };
  }
  function currentMetadataRequest(): Promise<void> | undefined {
    return metadataRequest;
  }
  // Вкладка приостанавливает только автоматическую работу основного маршрута.
  // Сервер продолжает проверять права на каждое чтение и команду панели.
  function deferSessionTraffic(): boolean {
    if (!maintenanceChannel) return false;
    if (maintenanceDeadline <= Date.now()) closeSession(true);
    return true;
  }

  async function setMaintenanceChannel(separate: boolean): Promise<void> {
    if (maintenanceChannel === separate) return;
    if (separate && (!timing || loggingOut || phase.value !== "authenticated"))
      return;
    maintenanceChannel = separate;
    const channel = ++channelEpoch;
    // Уже отправленный PUT мог завершиться на сервере. Держим аренду до
    // ответа, но не запускаем повторы или таймеры прежнего канала.
    clearRenewalTimers();
    if (!timing || loggingOut || phase.value !== "authenticated") return;
    if (separate) {
      if (maintenanceDeadline <= Date.now()) return closeSession(true);
      renewalTimer = window.setTimeout(
        () => {
          if (channel === channelEpoch) closeSession(true);
        },
        Math.floor(maintenanceDeadline - Date.now()),
      );
      return;
    }
    const current = generation;
    await Promise.all([metadataRequest, coordinatedRenewalRequest]);
    if (
      channel !== channelEpoch ||
      !isCurrentSession(current) ||
      !canObserveSession()
    )
      return;
    // Основной API подтверждает текущее поколение и новый срок. Ответ
    // на чтение панели и уведомление другой вкладки не продлевают вход.
    const now = Date.now();
    if (maintenanceDeadline <= now) return setUnauthenticated();
    if (retrySessionAt > now) {
      // Сначала проверяем вход даже при просроченном renewAfter. Пауза
      // после 429 относится и к GET, его повтор не должен стать PUT.
      renewalRetryTimer = window.setTimeout(
        () => {
          if (channel !== channelEpoch || !isCurrentSession(current)) return;
          renewalRetryTimer = undefined;
          if (maintenanceDeadline <= Date.now()) setUnauthenticated();
          else void refreshMetadata();
        },
        Math.min(maintenanceDeadline, retrySessionAt) - now,
      );
      return;
    }
    await refreshMetadata();
  }

  async function refreshMetadata(): Promise<void> {
    if (!canObserveSession() || deferSessionTraffic()) return;
    if (metadataRequest) return await metadataRequest;
    if (renewalRequest) await renewalRequest;
    if (
      !canObserveSession() ||
      deferSessionTraffic() ||
      retrySessionAt > Date.now()
    )
      return;
    // После ошибки AppShell уже очистил права и снимок платформы.
    // Одних метаданных для его повторного открытия недостаточно.
    if (phase.value === "error") return await restoreSession();
    const existing = currentMetadataRequest();
    if (existing) return await existing;
    const channel = channelEpoch;
    const current = generation;
    const started = performance.now();
    const pending = (async () => {
      try {
        const response = await unwrap(
          getOwnerSession({ signal: requestSignal() }),
        );
        if (!isCurrentSession(current) || channel !== channelEpoch) return;
        if (!sameSession(response.data)) return;
        acceptMetadata(response.data, performance.now() - started, true);
        phase.value = "authenticated";
        renewalFailures = 0;
        startRenewal();
      } catch (error) {
        if (isCurrentSession(current))
          handleRenewalFailure(error, "metadata", channel);
      }
    })();
    metadataRequest = pending;
    try {
      await pending;
    } finally {
      if (metadataRequest === pending) metadataRequest = undefined;
    }
  }

  function handleRenewalFailure(
    error: unknown,
    operation: "metadata" | "renewal",
    channel: number,
  ): void {
    const normalized = asProblem(error);
    if (normalized.code === ingressProxyRecoveryCode) {
      if (channel !== channelEpoch) return;
      // После отказа при PUT таймер продления уже сработал. Закрываем
      // оболочку в прежний срок и ждём явной сверки без цикла запросов.
      if (operation === "renewal" && timing) {
        clearRenewalTimers();
        const current = generation;
        const deadline = timing.deadline;
        const expire = () => {
          const delay = Math.ceil(deadline - Date.now());
          if (delay <= 0) return setUnauthenticated();
          const timer = window.setTimeout(
            () => {
              if (
                channel !== channelEpoch ||
                !isCurrentSession(current) ||
                renewalTimer !== timer
              )
                return;
              renewalTimer = undefined;
              expire();
            },
            Math.min(2_147_483_647, delay),
          );
          renewalTimer = timer;
        };
        expire();
      }
      problem.value = normalized;
      return;
    }
    if (
      normalized.kind === "unauthorized" ||
      !timing ||
      timing.deadline <= Date.now()
    ) {
      setUnauthenticated();
      return;
    }
    const delay = sessionRenewalRetryDelaysMs[renewalFailures];
    const minimum =
      normalized.status === 429
        ? (normalized.retryAfterSeconds ?? 1) * 1000
        : 0;
    const retryDelay =
      Math.max(delay ?? 0, minimum) + Math.floor(Math.random() * 250);
    if (normalized.retryable && minimum > 0) {
      // Пауза PUT общая для вкладок. Записываем только срок следующей попытки
      // под своим lease, без сообщения об успешном продлении и смены версии.
      retrySessionAt = Date.now() + retryDelay;
      if (operation === "renewal")
        renewalCoordinator.complete(retryDelay, "limited");
    }
    if (channel !== channelEpoch && normalized.kind !== "forbidden") return;
    if (normalized.retryable && delay !== undefined) {
      renewalFailures += 1;
      const boundedDelay = Math.min(
        retryDelay,
        Math.max(0, timing.deadline - Date.now()),
      );
      if (renewalRetryTimer !== undefined)
        window.clearTimeout(renewalRetryTimer);
      const current = generation;
      const timer = window.setTimeout(() => {
        if (timer !== renewalRetryTimer || !isCurrentSession(current)) return;
        renewalRetryTimer = undefined;
        if (!timing || timing.deadline <= Date.now()) {
          setUnauthenticated();
          return;
        }
        // Ошибка фонового чтения не должна инициировать досрочное продление.
        if (operation === "metadata") void refreshMetadata();
        else void renew();
      }, boundedDelay);
      renewalRetryTimer = timer;
    } else {
      problem.value = normalized;
      phase.value = normalized.kind === "forbidden" ? "forbidden" : "error";
    }
  }

  function setUnauthenticated(): void {
    closeSession(false);
  }

  function closeSession(recoverMaintenance: boolean): void {
    generation += 1;
    maintenanceChannel = false;
    channelEpoch++;
    revision.value = 0;
    metadata.value = undefined;
    authenticatedBootstrap.value = undefined;
    timing = undefined;
    pendingRuntimeSecretRevealState.value = undefined;
    pendingEmailConfirmation.value = undefined;
    loginFailed.value = false;
    phase.value = recoverMaintenance ? "maintenance" : "unauthenticated";
    void cancelRenewal();
    try {
      clearSessionRecovery(recoverMaintenance);
    } catch {
      // Запрет хранилища не отменяет закрытие экрана и отзыв доступа.
    }
  }

  function clearSessionRecovery(recoverMaintenance: boolean): void {
    window.sessionStorage.removeItem(authorizationStateKey);
    recordLoginReturnPath(window.sessionStorage);
    if (!recoverMaintenance) rememberMaintenanceLink();
    window.sessionStorage.removeItem(sessionRevisionKey);
    window.sessionStorage.removeItem(environmentDraftReauthKey);
    window.sessionStorage.removeItem(
      "kodex.organization-assistant.environment-resume",
    );
    window.sessionStorage.removeItem(runtimeSecretReauthSuggestionStorageKey);
    window.sessionStorage.removeItem(emailAttemptStorageKey);
    window.sessionStorage.removeItem(mailboxCredentialRecoveryKey);
    window.sessionStorage.removeItem(mailboxSetupRecoveryKey);
    window.sessionStorage.removeItem(gitSourceRecoveryKey);
    clearWriteBackRecovery(window.sessionStorage);
    clearPublicationAttempts(window.sessionStorage);
    clearProviderLifecycleAttempts(window.sessionStorage);
    window.sessionStorage.removeItem(oidcReauthIntentStorageKey);
    window.sessionStorage.removeItem(
      runtimeEnvironmentPolicyReauthCompletionStorageKey,
    );
  }

  async function probe(
    mode?: "maintenance" | "resume-service" | "restore",
    backgroundSignal?: AbortSignal,
  ): Promise<void> {
    // До ответа защищённого маршрута доступна только проверка соединения.
    // Возврат в основное приложение требует штатной пары bootstrap и session.
    if (
      mode === "resume-service" &&
      phase.value === "checking" &&
      prefersMaintenanceService()
    ) {
      phase.value = "maintenance";
      return;
    }
    // Во время изоляции шлюза панель остаётся видимой. До проверки обеих
    // частей сеанса переход в приложение по-прежнему закрыт.
    const background = mode === "maintenance";
    if (
      background &&
      ((phase.value !== "error" && phase.value !== "maintenance") ||
        loginFailed.value)
    )
      return;
    const signal = background ? backgroundSignal : undefined;
    if (signal?.aborted) return;
    const current = ++generation;
    if (mode === "restore") restoringGeneration = current;
    sessionStartedAt = Date.now();
    loginFailed.value = false;
    if (!background) {
      phase.value = "checking";
      problem.value = undefined;
    }
    for (let attempt = 0; ; attempt += 1) {
      try {
        const started = performance.now();
        const [response, observed] = await Promise.all([
          unwrap(getBootstrapState({ signal: requestSignal(signal) })),
          unwrap(getOwnerSession({ signal: requestSignal(signal) })),
        ]);
        const serverRevision = ownerSessionRevision(response.etag);
        if (current !== generation || signal?.aborted) return;
        if (mode === "restore") {
          if (!sameSession(observed.data)) return;
          if (verifiedSupportRef !== response.data.supportViewRef) {
            setUnauthenticated();
            return;
          }
        }
        if (observed.data.sessionRevision !== serverRevision)
          throw new Error("Browser session revision does not match bootstrap");
        requireRuntimeOrganizationRef(response.data.organizationRef);
        acceptMetadata(observed.data, performance.now() - started);
        revision.value = serverRevision;
        renewalBus.observeRevision(serverRevision);
        window.sessionStorage.setItem(
          sessionRevisionKey,
          String(serverRevision),
        );
        preferMaintenanceService();
        verifiedSupportRef = response.data.supportViewRef;
        authenticatedBootstrap.value = response.data;
        bootstrapGeneration = current;
        problem.value = undefined;
        phase.value = "authenticated";
        startRenewal();
        resetUnauthorizedNotification();
        return;
      } catch (error) {
        if (current !== generation || signal?.aborted) return;
        const normalized = asProblem(error);
        const retryDelay = sessionRetryDelay(normalized, attempt);
        if (!background && retryDelay !== undefined) {
          await new Promise<void>((resolve) =>
            globalThis.setTimeout(resolve, retryDelay),
          );
          if (current !== generation || signal?.aborted) return;
          continue;
        }
        problem.value = normalized;
        phase.value =
          normalized.kind === "unauthorized"
            ? "unauthenticated"
            : normalized.kind === "forbidden"
              ? "forbidden"
              : "error";
        return;
      }
    }
  }

  async function beginLogin(
    returnPath?: string,
    freshAuthentication = false,
  ): Promise<void> {
    if (loginRedirectRequest) return await loginRedirectRequest;
    const current = ++generation;
    sessionStartedAt = Date.now();
    loginFailed.value = false;
    phase.value = "checking";
    problem.value = undefined;
    window.sessionStorage.removeItem(oidcReauthIntentStorageKey);
    recordLoginReturnPath(window.sessionStorage);
    window.sessionStorage.removeItem(
      runtimeEnvironmentPolicyReauthCompletionStorageKey,
    );
    pendingRuntimeSecretRevealState.value = undefined;
    pendingEmailConfirmation.value = undefined;
    const pending = (async () => {
      try {
        await redirectAuthorization(
          freshAuthentication ? { freshAuthentication } : {},
          returnPath,
        );
      } catch (error) {
        const normalized = asProblem(error);
        if (current === generation) {
          problem.value = normalized;
          loginFailed.value = true;
          phase.value = normalized.kind === "forbidden" ? "forbidden" : "error";
        }
        throw normalized;
      }
    })();
    loginRedirectRequest = pending;
    try {
      await pending;
    } finally {
      if (loginRedirectRequest === pending) loginRedirectRequest = undefined;
    }
  }

  async function beginRuntimeSecretRevealReauth(input: {
    projectRef: RuntimeResourceAddress;
    organizationRef: string;
    secretRef: string;
  }): Promise<void> {
    const intent = createRuntimeSecretRevealIntent(
      input.projectRef,
      input.secretRef,
      input.organizationRef,
    );
    const [bootstrap, secret] = await Promise.all([
      unwrap(getBootstrapState({ signal: requestSignal(), cache: "no-store" })),
      unwrap(
        getRuntimeSecret({
          path: { secretRef: input.secretRef },
          signal: requestSignal(),
          cache: "no-store",
        }),
      ),
    ]);
    if (
      bootstrap.data.organizationRef !== intent.organizationRef ||
      secret.data.ref !== intent.secretRef
    )
      throw new Error("Secret reveal current organization mismatch");
    assertRuntimeResourceAddressIdentity(
      input.projectRef,
      secret.data,
      bootstrap.data.organizationRef,
    );
    pendingRuntimeSecretRevealState.value = undefined;
    window.sessionStorage.removeItem(
      runtimeEnvironmentPolicyReauthCompletionStorageKey,
    );
    window.sessionStorage.setItem(
      oidcReauthIntentStorageKey,
      JSON.stringify(intent),
    );
    try {
      await redirectAuthorization({
        freshAuthentication: true,
        purpose: {
          kind: "RUNTIME_SECRET_REVEAL",
          scopeKind: intent.resourceScope.kind,
          organizationRef: intent.organizationRef,
          ...(intent.resourceScope.kind === "PROJECT"
            ? { projectRef: intent.resourceScope.projectRef }
            : {}),
          secretRef: intent.secretRef,
        },
      });
    } catch (error) {
      window.sessionStorage.removeItem(oidcReauthIntentStorageKey);
      throw error;
    }
  }

  async function beginRuntimeSecretDraftReauth(input: {
    assistantReturnPath?: string;
    projectRef: RuntimeResourceAddress;
    target: "create" | "draft" | "secret";
    targetRef?: string;
    surface?: "assistant";
  }): Promise<void> {
    const intent = createRuntimeSecretDraftIntent(
      input.projectRef,
      input.target,
      input.targetRef,
      Date.now(),
      input.surface,
      input.assistantReturnPath,
    );
    window.sessionStorage.setItem(
      oidcReauthIntentStorageKey,
      JSON.stringify(intent),
    );
    try {
      await redirectAuthorization({ freshAuthentication: true });
    } catch (error) {
      window.sessionStorage.removeItem(oidcReauthIntentStorageKey);
      throw error;
    }
  }

  async function beginRuntimeEnvironmentPolicyReauth(input: {
    environmentRef?: string;
    operation: RuntimeEnvironmentPolicyOperation;
    projectRef: string;
    surface?: "assistant";
  }): Promise<void> {
    const intent = createRuntimeEnvironmentPolicyIntent(
      input.projectRef,
      input.operation,
      input.environmentRef,
      Date.now(),
      input.surface,
    );
    pendingRuntimeSecretRevealState.value = undefined;
    window.sessionStorage.removeItem(
      runtimeEnvironmentPolicyReauthCompletionStorageKey,
    );
    window.sessionStorage.setItem(
      oidcReauthIntentStorageKey,
      JSON.stringify(intent),
    );
    try {
      await redirectAuthorization({ freshAuthentication: true });
    } catch (error) {
      window.sessionStorage.removeItem(oidcReauthIntentStorageKey);
      throw error;
    }
  }

  async function beginOrganizationAssistantEnvironmentReauth(
    input: Pick<
      OrganizationAssistantEnvironmentIntent,
      | "organizationRef"
      | "agentRef"
      | "environmentRef"
      | "draftRef"
      | "draftVersion"
    >,
  ): Promise<void> {
    const intent = createOrganizationAssistantEnvironmentIntent(input);
    window.sessionStorage.setItem(
      oidcReauthIntentStorageKey,
      JSON.stringify(intent),
    );
    try {
      await redirectAuthorization({ freshAuthentication: true });
    } catch (error) {
      window.sessionStorage.removeItem(oidcReauthIntentStorageKey);
      throw error;
    }
  }

  async function beginEmailReconciliationReauth(
    input: Pick<
      EmailReconciliationIntent,
      | "receiptRef"
      | "receiptVersion"
      | "receiptDigest"
      | "connectionRef"
      | "invocationRef"
    >,
  ): Promise<void> {
    const intent = createEmailReconciliationIntent(input);
    pendingEmailConfirmation.value = undefined;
    await cancelRenewal();
    window.sessionStorage.setItem(
      oidcReauthIntentStorageKey,
      JSON.stringify(intent),
    );
    try {
      await redirectAuthorization({
        freshAuthentication: true,
        purpose: {
          kind: "EMAIL_EFFECT_RECONCILIATION",
          receiptRef: intent.receiptRef,
          receiptVersion: intent.receiptVersion,
          receiptDigest: intent.receiptDigest,
        },
      });
    } catch (error) {
      window.sessionStorage.removeItem(oidcReauthIntentStorageKey);
      startRenewal();
      throw error;
    }
  }
  function hasPendingEmailConfirmation(
    input: Pick<
      EmailReconciliationIntent,
      "receiptRef" | "receiptVersion" | "receiptDigest"
    >,
    now = Date.now(),
  ): boolean {
    const pending = pendingEmailConfirmation.value;
    return (
      !!pending &&
      !pending.consumed &&
      !supportViewRef() &&
      isCurrentSession(pending.current) &&
      phase.value === "authenticated" &&
      pending.expiresAt > now &&
      pending.intent.receiptRef === input.receiptRef &&
      pending.intent.receiptVersion === input.receiptVersion &&
      pending.intent.receiptDigest === input.receiptDigest
    );
  }
  function consumePendingEmailConfirmation(
    input: Pick<
      EmailReconciliationIntent,
      "receiptRef" | "receiptVersion" | "receiptDigest"
    >,
  ): boolean {
    const pending = pendingEmailConfirmation.value;
    if (!pending || !hasPendingEmailConfirmation(input)) return false;
    pending.consumed = true;
    return true;
  }
  function finishEmailConfirmation(
    decision?: EmailReconciliationDecision,
  ): Promise<boolean> {
    const pending = pendingEmailConfirmation.value;
    pendingEmailConfirmation.value = undefined;
    if (!decision || !pending?.consumed || !isCurrentSession(pending.current)) {
      void refreshMetadata();
      return Promise.resolve(false);
    }
    const { current, owner, intent } = pending;
    const before = metadata.value;
    const active = () =>
      isCurrentSession(current) &&
      bootstrapGeneration === current &&
      phase.value === "authenticated" &&
      !supportViewRef() &&
      pending.expiresAt > Date.now();
    // Обычное обновление метаданных по-прежнему закрывает экран при
    // смене поколения. Здесь принимаем только однократную ротацию cookie
    // после ответа по той же квитанции. Сверяем bootstrap между двумя
    // чтениями сеанса, чтобы не смешать входы из разных вкладок.
    const transition = (async () => {
      await Promise.all([metadataRequest, renewalRequest]);
      if (
        !active() ||
        !before ||
        !owner ||
        decision.receiptRef !== intent.receiptRef ||
        decision.receiptVersion !== intent.receiptVersion ||
        decision.receiptDigest !== intent.receiptDigest ||
        decision.invocationRef !== intent.invocationRef
      )
        return false;
      const readSession = async () =>
        (
          await unwrap(
            getOwnerSession({ signal: requestSignal(), cache: "no-store" }),
          )
        ).data;
      const changed = await readSession();
      if (
        !active() ||
        changed.generation === before.generation ||
        changed.version !==
          (before.renewalMode === "BACKEND_REFRESH" ? before.version + 1 : 1)
      )
        return false;
      const bootstrap = await unwrap(
        getBootstrapState({ signal: requestSignal(), cache: "no-store" }),
      );
      if (
        !active() ||
        ownerSessionRevision(bootstrap.etag) !== before.sessionRevision ||
        interactiveOwner(bootstrap.data) !== owner
      )
        return false;
      const started = performance.now();
      const verified = await readSession();
      if (
        !active() ||
        metadata.value !== before ||
        browserSessionIdentity(changed) !== browserSessionIdentity(verified) ||
        [changed, verified].some(
          (value) =>
            value.sessionRevision !== before.sessionRevision ||
            value.renewalMode !== before.renewalMode ||
            value.absoluteExpiresAt !== before.absoluteExpiresAt ||
            value.accessExpiresAt !== before.accessExpiresAt,
        )
      )
        return false;
      acceptMetadata(verified, performance.now() - started);
      startRenewal();
      try {
        // Только сигнал. Вторая вкладка сама перечитывает свой серверный
        // сеанс и не может принять новое поколение через этот канал.
        renewalChannel?.postMessage({ type: "session-recheck" });
      } catch {
        // После закрытия канала остаётся штатная сверка при возврате.
      }
      return true;
    })().catch(() => false);
    const check = transition.then((accepted) => {
      if (!accepted && isCurrentSession(current)) setUnauthenticated();
      if (metadataRequest === check) metadataRequest = undefined;
    });
    metadataRequest = check;
    return transition;
  }
  async function performLoginCompletion(): Promise<LoginCompletion> {
    const current = ++generation;
    sessionStartedAt = Date.now();
    pendingEmailConfirmation.value = undefined;
    phase.value = "checking";
    problem.value = undefined;
    try {
      const callbackURL = new URL(window.location.href);
      window.history.replaceState(
        window.history.state,
        "",
        window.location.pathname,
      );
      const input = authorizationCallback(callbackURL);
      if (input.state !== window.sessionStorage.getItem(authorizationStateKey))
        throw new AuthorizationCallbackError("mismatch");
      const returnPath = takeLoginReturnPath(
        window.sessionStorage,
        input.state,
      );
      const intent: OidcIntent = consumePendingBrowserIntent(
        window.sessionStorage,
      );
      const started = performance.now();
      const response = await withOwnerSessionRetry(() =>
        unwrap(
          completeOwnerAuthorization({ body: input, signal: requestSignal() }),
        ),
      );
      if (current !== generation)
        throw new Error("OIDC callback was superseded");
      const bootstrap = await withOwnerSessionRetry(() =>
        unwrap(
          getBootstrapState({ signal: requestSignal(), cache: "no-store" }),
        ),
      );
      if (current !== generation)
        throw new Error("OIDC callback bootstrap was superseded");
      if (
        ownerSessionRevision(bootstrap.etag) !== response.data.sessionRevision
      )
        throw new Error("Browser session revision does not match bootstrap");
      requireRuntimeOrganizationRef(bootstrap.data.organizationRef);
      acceptMetadata(response.data, performance.now() - started);
      window.sessionStorage.removeItem(authorizationStateKey);
      const parsedRevision = response.data.sessionRevision;
      revision.value = parsedRevision;
      renewalBus.observeRevision(parsedRevision);
      window.sessionStorage.setItem(sessionRevisionKey, String(parsedRevision));
      verifiedSupportRef = bootstrap.data.supportViewRef;
      authenticatedBootstrap.value = bootstrap.data;
      bootstrapGeneration = current;
      phase.value = "authenticated";
      startRenewal();
      resetUnauthorizedNotification();
      if (intent.kind === "email-reconciliation") {
        pendingEmailConfirmation.value = {
          intent,
          current,
          owner: interactiveOwner(bootstrap.data),
          consumed: false,
          expiresAt: Date.now() + 2 * 60_000,
        };
        return { kind: intent.kind, returnPath: intent.returnPath };
      }
      if (intent.kind === "runtime-secret") {
        pendingRuntimeSecretRevealState.value = {
          expiresAt: Date.now() + runtimeSecretRevealPendingLifetimeMs,
          resourceScope: intent.resourceScope,
          organizationRef: intent.organizationRef,
          secretRef: intent.secretRef,
        };
        return { kind: intent.kind, returnPath: intent.returnPath };
      }
      if (intent.kind === "runtime-secret-draft") {
        return { kind: intent.kind, returnPath: intent.returnPath };
      }
      if (intent.kind === "organization-assistant-environment") {
        window.sessionStorage.setItem(
          "kodex.organization-assistant.environment-resume",
          JSON.stringify(intent),
        );
        return { kind: intent.kind, returnPath: intent.returnPath };
      }
      if (intent.kind === "runtime-environment-policy") {
        recordRuntimeEnvironmentPolicyReauthCompletion(
          intent,
          window.sessionStorage,
        );
        return { kind: intent.kind, returnPath: intent.returnPath };
      }
      return returnPath ? { kind: "login", returnPath } : { kind: "login" };
    } catch (error) {
      const normalized =
        error instanceof AuthorizationCallbackError
          ? new AppProblem({
              status: 401,
              code: "UNAUTHENTICATED",
              kind: "unauthorized",
              retryable: false,
            })
          : asProblem(error);
      if (current === generation) {
        problem.value = normalized;
        const accessPending =
          normalized.status === 403 &&
          normalized.code === "OIDC_ACCESS_PENDING";
        if (accessPending)
          window.sessionStorage.removeItem(authorizationStateKey);
        phase.value = accessPending ? "access-pending" : "error";
      }
      throw error instanceof AuthorizationCallbackError ? normalized : error;
    }
  }

  async function completeLogin(): Promise<LoginCompletion> {
    if (loginCompletionRequest) return await loginCompletionRequest;
    const pending = performLoginCompletion();
    loginCompletionRequest = pending;
    try {
      return await pending;
    } finally {
      if (loginCompletionRequest === pending)
        loginCompletionRequest = undefined;
    }
  }

  function pendingRuntimeSecretReveal(
    address: RuntimeResourceAddress,
    organizationRef: string,
  ): string | undefined {
    const pending = pendingRuntimeSecretRevealState.value;
    if (!pending) return undefined;
    if (pending.expiresAt <= Date.now()) {
      pendingRuntimeSecretRevealState.value = undefined;
      return undefined;
    }
    return pending.organizationRef === organizationRef &&
      runtimeResourceScopeKey(pending.resourceScope) ===
        runtimeResourceScopeKey(runtimeResourceAddressScope(address))
      ? pending.secretRef
      : undefined;
  }

  function hasPendingRuntimeSecretReveal(
    projectRef: RuntimeResourceAddress,
    secretRef: string,
    organizationRef: string,
  ): boolean {
    return (
      pendingRuntimeSecretReveal(projectRef, organizationRef) === secretRef
    );
  }

  function consumePendingRuntimeSecretReveal(
    projectRef: RuntimeResourceAddress,
    secretRef: string,
    organizationRef: string,
  ): boolean {
    if (!hasPendingRuntimeSecretReveal(projectRef, secretRef, organizationRef))
      return false;
    pendingRuntimeSecretRevealState.value = undefined;
    return true;
  }

  async function logout(): Promise<void> {
    if (revision.value < 1) return;
    const startedAt = Date.now();
    loggingOut = true;
    const pendingRenewal = cancelRenewal();
    try {
      await pendingRenewal;
      const key = idempotencyKey();
      for (let attempt = 0; attempt < 2; attempt += 1) {
        try {
          await unwrap(
            deleteOwnerSession({
              headers: {
                "Idempotency-Key": key,
                "X-CSRF-Token": csrfToken(),
                "If-Match": etag(revision.value),
              },
              signal: requestSignal(),
            }),
          );
          finishLogout(startedAt);
          const oidc = runtimeConfig().oidc;
          if (oidc.endSessionUrl) {
            const endSession = new URL(oidc.endSessionUrl);
            endSession.searchParams.set("client_id", oidc.clientId);
            endSession.searchParams.set(
              "post_logout_redirect_uri",
              oidc.postLogoutRedirectUri,
            );
            window.location.assign(endSession.href);
          }
          return;
        } catch (error) {
          const normalized = asProblem(error);
          if (
            phase.value === "unauthenticated" ||
            normalized.kind === "unauthorized" ||
            normalized.code === "OWNER_CONTEXT_CHANGED"
          ) {
            finishLogout(startedAt);
            return;
          }
          if (attempt === 0 && normalized.retryable) continue;
          problem.value = normalized;
          phase.value = normalized.kind === "forbidden" ? "forbidden" : "error";
          return;
        }
      }
    } finally {
      loggingOut = false;
    }
  }

  async function renew(): Promise<void> {
    if (deferSessionTraffic()) return;
    // Повторная попытка уже запланирована. Даже вход в Web Locks может
    // заменить этот таймер более ранним при конкуренции нескольких вкладок.
    if (retrySessionAt > Date.now() && renewalRetryTimer !== undefined) return;
    if (coordinatedRenewalRequest) return await coordinatedRenewalRequest;
    const current = generation;
    const channel = channelEpoch;
    const pending = renewalCoordinator
      .runExclusive(async () => {
        if (channel === channelEpoch && isCurrentSession(current))
          await performRenewal(channel);
      })
      .then((acquired) => {
        if (
          !acquired &&
          channel === channelEpoch &&
          isCurrentSession(current) &&
          canRenewSession()
        )
          scheduleRenewal(1_000);
      });
    coordinatedRenewalRequest = pending;
    try {
      await pending;
    } finally {
      if (coordinatedRenewalRequest === pending)
        coordinatedRenewalRequest = undefined;
    }
  }

  async function performRenewal(channel: number): Promise<void> {
    if (!canRenewSession()) return;
    if (renewalRequest) return await renewalRequest;
    if (metadataRequest) await metadataRequest;
    if (channel !== channelEpoch || !canRenewSession()) return;
    if (!metadata.value || !timing) return await refreshMetadata();
    const now = Date.now();
    if (timing.deadline <= now) return await checkExpiredSession(now);
    if (retrySessionAt > Date.now()) {
      if (renewalRetryTimer === undefined)
        scheduleRenewal(retrySessionAt - Date.now());
      return;
    }
    if (metadata.value.renewalMode === "REAUTHENTICATION") {
      scheduleRenewal(timing.deadline - Date.now());
      return;
    }
    if (timing.renewAt > Date.now()) {
      scheduleRenewal(timing.renewAt - Date.now());
      return;
    }
    const lease = renewalCoordinator.acquire();
    if (!lease.acquired) {
      // Продление уже завершила другая вкладка. Проверяем состояние
      // на сервере, не принимая локальную отметку за подтверждение входа.
      if (restoring() && renewalCoordinator.hasSuccessfulRenewal()) {
        void probe("restore");
        return;
      }
      if (renewalRetryTimer !== undefined)
        window.clearTimeout(renewalRetryTimer);
      renewalRetryTimer = window.setTimeout(
        () => {
          renewalRetryTimer = undefined;
          void renew();
        },
        Math.min(
          lease.retryAfterMs + 25,
          Math.max(0, timing.deadline - Date.now()),
        ),
      );
      return;
    }
    const controller = new AbortController();
    renewalController = controller;
    const current = generation;
    const started = performance.now();
    const pending = (async () => {
      try {
        const response = await unwrap(
          renewOwnerSession({
            headers: { "X-CSRF-Token": csrfToken() },
            signal: AbortSignal.any([requestSignal(), controller.signal]),
          }),
        );
        if (
          controller.signal.aborted ||
          channel !== channelEpoch ||
          !isCurrentSession(current)
        )
          return;
        if (!sameSession(response.data)) return;
        acceptMetadata(response.data, performance.now() - started);
        const completedAt = Date.now();
        renewalFailures = 0;
        const nextRenewalAt = renewalCoordinator.complete(
          Math.max(1_000, timing.renewAt - completedAt),
        );
        renewalBus.publish({
          revision: revision.value,
          completedAt,
          nextRenewalAt,
        });
        if (restoring()) void probe("restore");
        else scheduleRenewal(Math.max(0, nextRenewalAt - Date.now()));
      } catch (error) {
        if (controller.signal.aborted) return;
        if (isCurrentSession(current))
          handleRenewalFailure(error, "renewal", channel);
      } finally {
        renewalCoordinator.release();
      }
    })();
    renewalRequest = pending;
    try {
      await pending;
    } finally {
      if (renewalRequest === pending) renewalRequest = undefined;
      if (renewalController === controller) renewalController = undefined;
    }
  }

  function startRenewal(): void {
    if (loggingOut || !timing) return;
    const delay = Math.max(0, timing.renewAt - Date.now());
    const jitter =
      Math.random() *
      Math.min(1_000, Math.max(0, timing.deadline - Date.now() - delay));
    scheduleRenewal(delay + jitter);
  }

  function scheduleRenewal(delayMs: number): void {
    if (renewalRetryTimer !== undefined) {
      window.clearTimeout(renewalRetryTimer);
      renewalRetryTimer = undefined;
    }
    if (renewalTimer !== undefined) window.clearTimeout(renewalTimer);
    renewalTimer = window.setTimeout(
      () => {
        renewalTimer = undefined;
        void renew();
      },
      Math.min(
        2_147_483_647,
        Math.max(0, delayMs),
        Math.max(0, (timing?.deadline ?? Date.now()) - Date.now()),
      ),
    );
  }

  function cancelRenewal(): Promise<void> | undefined {
    renewalFailures = 0;
    retrySessionAt = 0;
    pauseRenewal();
    return renewalRequest;
  }

  function clearRenewalTimers(): void {
    if (renewalTimer !== undefined) {
      window.clearTimeout(renewalTimer);
      renewalTimer = undefined;
    }
    if (renewalRetryTimer !== undefined) {
      window.clearTimeout(renewalRetryTimer);
      renewalRetryTimer = undefined;
    }
  }

  function pauseRenewal(): void {
    clearRenewalTimers();
    renewalController?.abort();
    renewalCoordinator.release();
  }

  return {
    phase,
    authenticatedBootstrap,
    takeAuthenticatedBootstrap,
    problem,
    loginFailed,
    canLogout,
    connectionIdentity,
    renewedElsewhere,
    refreshMetadata,
    captureOwnerRead,
    setMaintenanceChannel,
    probe,
    beginLogin,
    beginRuntimeSecretRevealReauth,
    beginRuntimeSecretDraftReauth,
    beginRuntimeEnvironmentPolicyReauth,
    beginOrganizationAssistantEnvironmentReauth,
    beginEmailReconciliationReauth,
    hasPendingEmailConfirmation,
    consumePendingEmailConfirmation,
    finishEmailConfirmation,
    completeLogin,
    pendingRuntimeSecretReveal,
    hasPendingRuntimeSecretReveal,
    consumePendingRuntimeSecretReveal,
    renew,
    logout,
    invalidate: setUnauthenticated,
  };
});
