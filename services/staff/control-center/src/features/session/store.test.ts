import { createPinia, disposePinia, setActivePinia, type Pinia } from "pinia";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { setSupportContext } from "@/shared/api/support-context";
import { watch } from "vue";
import type { BootstrapState } from "@/shared/api/generated/openapi/types.gen";
import type { OwnerSessionMetadata } from "@/shared/api/generated/openapi/types.gen";

import {
  rememberMaintenanceLink,
  preferMaintenanceService,
  prefersMaintenanceService,
} from "@/shared/api/maintenance-link";

const api = vi.hoisted(() => ({
  beginOwnerAuthorization: vi.fn(),
  completeOwnerAuthorization: vi.fn(),
  getOwnerSession: vi.fn(),
  getBootstrapState: vi.fn(),
  getRuntimeSecret: vi.fn(),
  deleteOwnerSession: vi.fn(),
  renewOwnerSession: vi.fn(),
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => api);
vi.mock("@/shared/api/client", () => ({
  requestSignal: () => new AbortController().signal,
}));
vi.mock("@/shared/api/mutation", () => ({
  csrfToken: () => "c".repeat(43),
  etag: (version: number) => `"${String(version)}"`,
  idempotencyKey: () => "00000000-0000-4000-8000-000000000000",
}));
vi.mock("@/shared/config/runtime", () => ({
  runtimeConfig: () => ({
    oidc: { authority: "https://identity.example.test/realms/kodex" },
  }),
}));
vi.mock("@/shared/api/problem", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/shared/api/problem")>()),
  asProblem: (error: unknown) => error,
  resetUnauthorizedNotification: vi.fn(),
  unwrap: async (request: Promise<unknown>) => await request,
}));
import { useSessionStore } from "./store";
import {
  ingressProxyRecoveryCode,
  ingressProxyRecoveryKey,
} from "@/shared/api/proxy-session-recovery";

test("proxy recovery сохраняет BFF identity и durable receipts до validated readback", async () => {
  const session = useSessionStore();
  await session.probe();
  const identity = session.connectionIdentity;
  values.set(ingressProxyRecoveryKey, "1");
  values.set("existing-unknown-receipt", "receipt-fixture");
  api.getOwnerSession.mockRejectedValueOnce({
    code: ingressProxyRecoveryCode,
    kind: "unavailable",
    retryable: false,
  });
  await session.refreshMetadata();
  expect(session.phase).toBe("authenticated");
  expect(session.connectionIdentity).toBe(identity);
  expect(values.get(ingressProxyRecoveryKey)).toBe("1");
  expect(values.get("existing-unknown-receipt")).toBe("receipt-fixture");
  await session.refreshMetadata();
  expect(session.phase).toBe("authenticated");
  expect(values.has(ingressProxyRecoveryKey)).toBe(false);
  expect(values.get("existing-unknown-receipt")).toBe("receipt-fixture");
});

test("не сбрасывает proxy loop guard при невалидном metadata", async () => {
  const session = useSessionStore();
  await session.probe();
  values.set(ingressProxyRecoveryKey, "1");
  api.getOwnerSession.mockResolvedValueOnce({
    data: metadata({ version: 0 }),
  });
  await session.refreshMetadata();
  expect(values.get(ingressProxyRecoveryKey)).toBe("1");
});

const state = "a".repeat(43);
const authorizationUrl = `https://identity.example.test/auth?state=${state}`;
const intentKey = "kodex.oidc.reauth-intent";
let version = 1;
let pinia: Pinia;
let values: Map<string, string>;
const assign = vi.fn();

function metadata(
  overrides: Partial<OwnerSessionMetadata> = {},
): OwnerSessionMetadata {
  const now = Date.now();
  return {
    generation: "11111111-1111-4111-8111-111111111111",
    version,
    sessionRevision: 7,
    serverTime: new Date(now).toISOString(),
    expiresAt: new Date(now + 1_200_000).toISOString(),
    accessExpiresAt: new Date(now + 60_000).toISOString(),
    absoluteExpiresAt: new Date(now + 3_600_000).toISOString(),
    renewAfter: new Date(now + 10_000).toISOString(),
    renewalMode: "BACKEND_REFRESH",
    ...overrides,
  };
}
function callback(code = "one"): void {
  window.location.href = `https://control.example.test/auth/callback?code=${code}&state=${state}`;
  window.sessionStorage.setItem("kodex.session.authorization-state", state);
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-09-06T10:00:00Z"));
  vi.spyOn(Math, "random").mockReturnValue(0);
  vi.clearAllMocks();
  api.getOwnerSession.mockReset();
  api.renewOwnerSession.mockReset();
  version = 1;
  api.beginOwnerAuthorization.mockResolvedValue({ data: { authorizationUrl } });
  api.completeOwnerAuthorization.mockImplementation(() =>
    Promise.resolve({ data: metadata() }),
  );
  api.getOwnerSession.mockImplementation(() =>
    Promise.resolve({ data: metadata() }),
  );
  api.getBootstrapState.mockResolvedValue({
    data: { organizationRef: "org_synthetic" },
    etag: '"7"',
  });
  api.getRuntimeSecret.mockResolvedValue({
    data: {
      ref: "secret_main",
      scopeKind: "PROJECT",
      organizationRef: "org_synthetic",
      projectRef: "project_sales",
    },
  });
  api.renewOwnerSession.mockImplementation(() => {
    version++;
    return Promise.resolve({ data: metadata() });
  });
  api.deleteOwnerSession.mockResolvedValue({ data: undefined });
  values = new Map();
  const storage = {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => values.set(key, value),
    removeItem: (key: string) => values.delete(key),
  };
  const location = {
    href: "https://control.example.test/auth/callback",
    pathname: "/auth/callback",
    assign,
  };
  const browser = Object.assign(new EventTarget(), {
    clearTimeout: globalThis.clearTimeout,
    setTimeout: globalThis.setTimeout,
    clearInterval: globalThis.clearInterval,
    setInterval: globalThis.setInterval,
    localStorage: storage,
    sessionStorage: storage,
    location,
    history: {
      state: null,
      replaceState: vi.fn((_data: unknown, _title: string, path: string) => {
        location.href = new URL(path, location.href).toString();
      }),
    },
  });
  vi.stubGlobal("window", browser);
  vi.stubGlobal(
    "document",
    Object.assign(new EventTarget(), { visibilityState: "visible" }),
  );
  vi.stubGlobal("BroadcastChannel", undefined);
  pinia = createPinia();
  setActivePinia(pinia);
});
afterEach(() => {
  disposePinia(pinia);
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("BFF session lifecycle", () => {
  test("подтверждённый канал обслуживания переживает всё окно повторов 502", async () => {
    const session = useSessionStore();
    const initial = metadata({
      accessExpiresAt: new Date(Date.now() + 180_000).toISOString(),
    });
    api.getOwnerSession.mockResolvedValueOnce({ data: initial });
    api.renewOwnerSession.mockRejectedValue({
      status: 502,
      kind: "unavailable",
      retryable: true,
    });
    await session.probe();
    const identity = session.connectionIdentity;
    await session.setMaintenanceChannel(true);
    await vi.advanceTimersByTimeAsync(100_000);
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
    window.dispatchEvent(new Event("focus"));
    window.dispatchEvent(new Event("online"));
    document.dispatchEvent(new Event("visibilitychange"));
    window.dispatchEvent(new Event("kodex:session-probe-requested"));
    await session.refreshMetadata();
    await session.renew();
    expect(api.getOwnerSession).toHaveBeenCalledOnce();
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
    expect(session.connectionIdentity).toBe(identity);
    expect(session.phase).toBe("authenticated");
    expect(api.getBootstrapState).toHaveBeenCalledOnce();
  });

  test("возврат сверяет текущие метаданные и возобновляет продление по сроку сервера", async () => {
    const session = useSessionStore();
    await session.probe();
    await session.setMaintenanceChannel(true);
    await vi.advanceTimersByTimeAsync(15_000);
    version = 2;
    await session.setMaintenanceChannel(false);
    expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
    expect(session.connectionIdentity).toBe(metadata().generation + ":2");
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(api.renewOwnerSession).toHaveBeenCalledOnce();
  });

  test.each(["доступ", "сеанс"])(
    "при истечении срока остаётся только панель восстановления — %s",
    async (boundary) => {
      const session = useSessionStore();
      const expires = new Date(Date.now() + 20_000).toISOString();
      api.getOwnerSession.mockResolvedValueOnce({
        data: metadata(
          boundary === "доступ"
            ? { accessExpiresAt: expires }
            : { expiresAt: expires },
        ),
      });
      await session.probe();
      const proof = "a".repeat(64);
      rememberMaintenanceLink(proof);
      preferMaintenanceService(proof);
      await session.setMaintenanceChannel(true);
      await vi.advanceTimersByTimeAsync(19_999);
      expect(session.phase).toBe("authenticated");
      await vi.advanceTimersByTimeAsync(1);
      expect(session.phase).toBe("maintenance");
      expect(session.connectionIdentity).toBe("");
      expect(session.authenticatedBootstrap).toBeUndefined();
      expect(prefersMaintenanceService()).toBe(true);
      expect(api.renewOwnerSession).not.toHaveBeenCalled();
      await session.probe("maintenance");
      expect(session.phase).toBe("authenticated");
      expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
      expect(api.getBootstrapState).toHaveBeenCalledTimes(2);
      await vi.advanceTimersByTimeAsync(10_000);
      expect(api.renewOwnerSession).toHaveBeenCalledOnce();
    },
  );

  test.each(["чтение", "продление"])(
    "поздний 502 не срывает повторную передачу панели — %s",
    async (operation) => {
      const session = useSessionStore();
      await session.probe();
      let fail!: (error: unknown) => void;
      const pending = new Promise((_, reject) => {
        fail = reject;
      });
      if (operation === "чтение") {
        api.getOwnerSession.mockReturnValueOnce(pending);
        void session.refreshMetadata();
      } else {
        api.renewOwnerSession.mockReturnValueOnce(pending);
        await vi.advanceTimersByTimeAsync(10_000);
      }
      await session.setMaintenanceChannel(true);
      const back = session.setMaintenanceChannel(false);
      await session.setMaintenanceChannel(true);
      fail({ status: 502, kind: "unavailable", retryable: true });
      await back;
      await vi.advanceTimersByTimeAsync(20_000);
      expect(session.phase).toBe("authenticated");
      expect(api.getOwnerSession).toHaveBeenCalledTimes(
        operation === "чтение" ? 2 : 1,
      );
      expect(api.renewOwnerSession.mock.calls).toHaveLength(
        operation === "чтение" ? 0 : 1,
      );
      await session.setMaintenanceChannel(false);
      await vi.advanceTimersByTimeAsync(10_000);
      expect(api.renewOwnerSession.mock.calls).toHaveLength(
        operation === "чтение" ? 1 : 2,
      );
    },
  );

  test("поздний ответ продления не заменяет проверку основного сеанса", async () => {
    const session = useSessionStore();
    await session.probe();
    let finish!: (value: { data: OwnerSessionMetadata }) => void;
    api.renewOwnerSession.mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      }),
    );
    await vi.advanceTimersByTimeAsync(10_000);
    await session.setMaintenanceChannel(true);
    const back = session.setMaintenanceChannel(false);
    finish({ data: metadata({ version: 99 }) });
    await back;
    expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
    expect(session.connectionIdentity).toBe(metadata().generation + ":1");
    await vi.advanceTimersByTimeAsync(10_000);
    expect(api.renewOwnerSession.mock.calls).toHaveLength(2);
  });

  test("пауза 429 на чтении сохраняется при смене канала без досрочного PUT", async () => {
    const session = useSessionStore();
    await session.probe();
    api.getOwnerSession.mockRejectedValueOnce({
      status: 429,
      kind: "unavailable",
      retryable: true,
      retryAfterSeconds: 12,
    });
    await session.refreshMetadata();
    await session.setMaintenanceChannel(true);
    await vi.advanceTimersByTimeAsync(11_000);
    await session.setMaintenanceChannel(false);
    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(999);
    expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(api.getOwnerSession).toHaveBeenCalledTimes(3);
    expect(api.renewOwnerSession.mock.calls).toHaveLength(0);
  });

  test("приостановка относится только к вкладке обслуживания", async () => {
    const session = useSessionStore();
    const otherPinia = createPinia();
    try {
      const other = useSessionStore(otherPinia);
      await session.probe();
      await other.probe();
      await session.setMaintenanceChannel(true);
      await vi.advanceTimersByTimeAsync(10_000);
      expect(api.renewOwnerSession.mock.calls).toHaveLength(1);
      expect(session.connectionIdentity).toBe(metadata().generation + ":1");
      expect(other.connectionIdentity).toBe(metadata().generation + ":2");
      await session.setMaintenanceChannel(false);
      expect(session.connectionIdentity).toBe(other.connectionIdentity);
      await vi.advanceTimersByTimeAsync(10_000);
      expect(api.renewOwnerSession.mock.calls).toHaveLength(2);
    } finally {
      disposePinia(otherPinia);
    }
  });

  test("кеш переходов не открывает старую оболочку и не продлевает вход", async () => {
    const session = useSessionStore();
    await session.probe();
    await session.setMaintenanceChannel(true);
    for (const phase of ["pagehide", "pageshow"])
      window.dispatchEvent(
        Object.assign(new Event(phase), { persisted: true }),
      );
    await vi.advanceTimersByTimeAsync(12_000);
    expect(session.phase).toBe("maintenance");
    expect(session.connectionIdentity).toBe("");
    expect(api.getOwnerSession).toHaveBeenCalledOnce();
    expect(api.renewOwnerSession.mock.calls).toHaveLength(0);
  });

  test("смена поколения при возврате закрывает прежнюю сессию", async () => {
    const session = useSessionStore();
    await session.probe();
    await session.setMaintenanceChannel(true);
    api.getOwnerSession.mockResolvedValueOnce({
      data: metadata({ generation: "22222222-2222-4222-8222-222222222222" }),
    });
    await session.setMaintenanceChannel(false);
    expect(session.phase).toBe("unauthenticated");
    expect(session.connectionIdentity).toBe("");
    await vi.advanceTimersByTimeAsync(20_000);
    expect(api.renewOwnerSession.mock.calls).toHaveLength(0);
  });

  test("передача на канал отменяет запланированный повтор, а отзыв удаляет отметку", async () => {
    const session = useSessionStore();
    await session.probe();
    const proof = "a".repeat(64);
    rememberMaintenanceLink(proof);
    preferMaintenanceService(proof);
    api.renewOwnerSession.mockRejectedValueOnce({
      status: 502,
      kind: "unavailable",
      retryable: true,
    });
    await vi.advanceTimersByTimeAsync(10_000);
    await session.setMaintenanceChannel(true);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(api.renewOwnerSession.mock.calls).toHaveLength(1);
    expect(session.phase).toBe("authenticated");
    session.invalidate();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(prefersMaintenanceService()).toBe(false);
    expect(session.phase).toBe("unauthenticated");
    expect(api.getOwnerSession).toHaveBeenCalledOnce();
  });

  test("при возврате на отдельный канал приложение ждёт проверенной пары ответов", async () => {
    const session = useSessionStore();
    const proof = "a".repeat(64);
    rememberMaintenanceLink(proof);
    preferMaintenanceService(proof);
    await session.probe("resume-service");
    expect(session.phase).toBe("maintenance");
    expect(session.authenticatedBootstrap).toBeUndefined();
    expect(api.getBootstrapState).not.toHaveBeenCalled();
    expect(api.getOwnerSession).not.toHaveBeenCalled();
    api.getBootstrapState.mockRejectedValueOnce({
      status: 502,
      kind: "unavailable",
      retryable: true,
    });
    await session.probe("maintenance");
    expect(session.phase).toBe("error");
    expect(session.authenticatedBootstrap).toBeUndefined();
    expect(prefersMaintenanceService()).toBe(true);
    await session.probe("maintenance");
    expect(session.phase).toBe("authenticated");
    expect(prefersMaintenanceService()).toBe(false);
  });

  test.each(["другое окно", "истечение", "без переключения"])(
    "проверка связи не подменяет вход — %s",
    async (scenario) => {
      const session = useSessionStore();
      const proof = "a".repeat(64);
      rememberMaintenanceLink(proof);
      if (scenario !== "без переключения") preferMaintenanceService(proof);
      if (scenario === "другое окно") rememberMaintenanceLink("b".repeat(64));
      if (scenario === "истечение") vi.setSystemTime(Date.now() + 600000);
      await session.probe("resume-service");
      expect(api.getBootstrapState).toHaveBeenCalledOnce();
      expect(api.getOwnerSession).toHaveBeenCalledOnce();
      expect(session.phase).toBe("authenticated");
      expect(prefersMaintenanceService()).toBe(false);
    },
  );

  test("материализует проверенный bootstrap до authenticated", async () => {
    const session = useSessionStore();
    const observed: Array<string | undefined> = [];
    const stop = watch(
      () => session.phase,
      (phase) => {
        if (phase === "authenticated")
          observed.push(session.authenticatedBootstrap?.organizationRef);
      },
      { flush: "sync" },
    );
    await session.probe();
    expect(observed).toEqual(["org_synthetic"]);
    expect(session.authenticatedBootstrap?.organizationRef).toBe(
      "org_synthetic",
    );
    session.invalidate();
    expect(session.authenticatedBootstrap).toBeUndefined();
    stop();
  });

  test("поздний bootstrap отменённого probe не принимает новую owner-сессию", async () => {
    let resolve!: (value: { data: BootstrapState; etag: string }) => void;
    api.getBootstrapState.mockImplementationOnce(
      () =>
        new Promise((ready) => {
          resolve = ready;
        }),
    );
    const session = useSessionStore();
    const pending = session.probe();
    session.invalidate();
    resolve({
      data: { organizationRef: "org_foreign" } as BootstrapState,
      etag: '"7"',
    });
    await pending;
    expect(session.phase).toBe("unauthenticated");
    expect(session.authenticatedBootstrap).toBeUndefined();
  });

  test("bootstrap другой sessionRevision не становится anchor", async () => {
    api.getBootstrapState.mockResolvedValueOnce({
      data: { organizationRef: "org_foreign" },
      etag: '"8"',
    });
    const session = useSessionStore();
    await session.probe();
    expect(session.phase).toBe("error");
    expect(session.authenticatedBootstrap).toBeUndefined();
  });
  test.each([false, true])(
    "после ошибки bootstrap фоновый ответ не открывает интерфейс (был вход %s)",
    async (signedIn) => {
      const session = useSessionStore();
      if (signedIn) {
        await session.probe();
        session.takeAuthenticatedBootstrap();
      }
      api.getBootstrapState.mockRejectedValueOnce({
        status: 502,
        kind: "unavailable",
        retryable: false,
      });
      await session.probe();
      expect(session.phase).toBe("error");
      const calls = api.getOwnerSession.mock.calls.length;
      window.dispatchEvent(new Event("kodex:session-probe-requested"));
      window.dispatchEvent(new Event("focus"));
      await session.refreshMetadata();
      await vi.advanceTimersByTimeAsync(0);
      expect(session.phase).toBe("error");
      expect(session.connectionIdentity).toBe("");
      expect(api.getOwnerSession).toHaveBeenCalledTimes(calls);
      await session.probe("maintenance");
      expect(session.phase).toBe("authenticated");
      expect(session.authenticatedBootstrap?.organizationRef).toBe(
        "org_synthetic",
      );
    },
  );

  test("две вкладки делят один refresh и завершаются на исходной absolute границе", async () => {
    const absolute = Date.now() + 60_000;
    const initial = metadata({
      expiresAt: new Date(absolute).toISOString(),
      absoluteExpiresAt: new Date(absolute).toISOString(),
    });
    api.getOwnerSession.mockResolvedValue({ data: initial });
    api.renewOwnerSession.mockImplementation(() =>
      Promise.resolve({
        data: {
          ...initial,
          version: 2,
          serverTime: new Date(Date.now()).toISOString(),
          renewAfter: new Date(absolute).toISOString(),
        },
      }),
    );
    const first = useSessionStore();
    const otherPinia = createPinia();
    const second = useSessionStore(otherPinia);
    try {
      await Promise.all([first.probe(), second.probe()]);
      await vi.advanceTimersByTimeAsync(59_999);
      expect(api.renewOwnerSession).toHaveBeenCalledOnce();
      expect(first.phase).toBe("authenticated");
      expect(second.phase).toBe("authenticated");
      await vi.advanceTimersByTimeAsync(1);
      expect(first.phase).toBe("unauthenticated");
      expect(second.phase).toBe("unauthenticated");
      expect(api.renewOwnerSession).toHaveBeenCalledOnce();
    } finally {
      disposePinia(otherPinia);
    }
  });
  test("probe читает metadata, ждёт server renewAfter и останавливается после invalidation", async () => {
    const session = useSessionStore();
    await session.probe();
    expect(session.phase).toBe("authenticated");
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(9_999);
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(api.renewOwnerSession).toHaveBeenCalledOnce();
    session.invalidate();
    await vi.advanceTimersByTimeAsync(600_000);
    expect(api.renewOwnerSession).toHaveBeenCalledOnce();
  });
  test("после 429 на PUT обе вкладки выдерживают Retry-After даже при фокусе", async () => {
    api.renewOwnerSession.mockRejectedValueOnce({
      status: 429,
      code: "RATE_LIMITED",
      kind: "unavailable",
      retryable: true,
      retryAfterSeconds: 7,
    });
    const first = useSessionStore();
    const otherPinia = createPinia();
    const second = useSessionStore(otherPinia);
    try {
      await Promise.all([first.probe(), second.probe()]);
      const initial = first.connectionIdentity;
      await vi.advanceTimersByTimeAsync(10_000);
      window.dispatchEvent(new Event("focus"));
      await vi.advanceTimersByTimeAsync(6_999);
      expect(api.renewOwnerSession).toHaveBeenCalledOnce();
      expect(first.connectionIdentity).toBe(initial);
      expect(second.connectionIdentity).toBe(initial);
      await vi.advanceTimersByTimeAsync(100);
      expect(api.renewOwnerSession).toHaveBeenCalledTimes(2);
      expect(first.phase).toBe("authenticated");
      expect(second.phase).toBe("authenticated");
    } finally {
      disposePinia(otherPinia);
    }
  });
  test("отличает замеченное в другой вкладке продление от собственного", async () => {
    const session = useSessionStore();
    await session.probe();
    expect(session.renewedElsewhere).toBe(false);
    version++;
    await session.refreshMetadata();
    expect(session.renewedElsewhere).toBe(true);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(api.renewOwnerSession).toHaveBeenCalledOnce();
    expect(session.renewedElsewhere).toBe(false);
  });
  test("повтор GET после 429 не продлевает сеанс и не опережает Retry-After", async () => {
    const session = useSessionStore();
    await session.probe();
    api.getOwnerSession.mockRejectedValueOnce({
      status: 429,
      code: "RATE_LIMITED",
      kind: "unavailable",
      retryable: true,
      retryAfterSeconds: 4,
    });
    await session.refreshMetadata();
    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(3_999);
    expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(api.getOwnerSession).toHaveBeenCalledTimes(3);
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
  });
  test("длинная пауза после 429 не переносит окончание сеанса", async () => {
    api.getOwnerSession.mockResolvedValue({
      data: metadata({
        expiresAt: new Date(Date.now() + 12_000).toISOString(),
      }),
    });
    api.renewOwnerSession.mockRejectedValueOnce({
      status: 429,
      code: "RATE_LIMITED",
      kind: "unavailable",
      retryable: true,
      retryAfterSeconds: 20,
    });
    const session = useSessionStore();
    await session.probe();
    await vi.advanceTimersByTimeAsync(32_000);
    expect(api.renewOwnerSession).toHaveBeenCalledOnce();
    expect(session.phase).toBe("unauthenticated");
  });
  test("не повторяет окончательный forbidden", async () => {
    api.renewOwnerSession.mockRejectedValue({
      kind: "forbidden",
      retryable: false,
    });
    const session = useSessionStore();
    await session.probe();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(session.phase).toBe("forbidden");
    await vi.advanceTimersByTimeAsync(600_000);
    expect(api.renewOwnerSession).toHaveBeenCalledOnce();
  });
  test("ограничивает число повторов и увеличивает интервал", async () => {
    api.renewOwnerSession.mockRejectedValue({
      kind: "unavailable",
      retryable: true,
    });
    const session = useSessionStore();
    await session.probe();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(api.renewOwnerSession).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(api.renewOwnerSession).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(4_999);
    expect(api.renewOwnerSession).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1 + 15_000 + 60_000);
    expect(api.renewOwnerSession).toHaveBeenCalledTimes(5);
    expect(session.phase).toBe("error");
    await vi.advanceTimersByTimeAsync(600_000);
    expect(api.renewOwnerSession).toHaveBeenCalledTimes(5);
  });
  test("legacy bearer не объявляется backend refresh и требует входа по ceiling", async () => {
    api.getOwnerSession.mockResolvedValue({
      data: metadata({ renewalMode: "REAUTHENTICATION" }),
    });
    const session = useSessionStore();
    await session.probe();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
    expect(session.phase).toBe("unauthenticated");
  });
  test("auth hint выполняет один authoritative GET без продления сессии", async () => {
    const session = useSessionStore();
    await session.probe();
    let complete!: (value: unknown) => void;
    api.getOwnerSession.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          complete = resolve;
        }),
    );
    for (let i = 0; i < 5; i++)
      window.dispatchEvent(new Event("kodex:session-probe-requested"));
    expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
    complete({ data: metadata() });
    await vi.advanceTimersByTimeAsync(0);
    expect(session.phase).toBe("authenticated");
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
    session.$dispose();
    window.dispatchEvent(new Event("kodex:session-probe-requested"));
    await vi.advanceTimersByTimeAsync(0);
    expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
  });
  test.each(["unauthorized", "forbidden"])(
    "auth hint %s завершает authoritative boundary без storm",
    async (kind) => {
      const session = useSessionStore();
      await session.probe();
      api.getOwnerSession.mockRejectedValue({ kind, retryable: false });
      window.dispatchEvent(new Event("kodex:session-probe-requested"));
      await vi.advanceTimersByTimeAsync(0);
      expect(session.phase).toBe(
        kind === "unauthorized" ? "unauthenticated" : "forbidden",
      );
      await vi.advanceTimersByTimeAsync(60_000);
      expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
      expect(api.renewOwnerSession).not.toHaveBeenCalled();
    },
  );
  test.each(["ok", "changed", "logout", "denied"])(
    "после возврата из кеша заново сверяет пару ответов до открытия экрана (%s)",
    async (result) => {
      const session = useSessionStore();
      await session.probe();
      session.takeAuthenticatedBootstrap();
      function transition(type: string) {
        window.dispatchEvent(
          Object.assign(new Event(type), { persisted: true }),
        );
      }
      transition("pagehide");
      expect(session.phase).toBe("checking");
      expect(session.connectionIdentity).toBe("");
      await vi.advanceTimersByTimeAsync(8_000);
      document.dispatchEvent(new Event("visibilitychange"));
      window.dispatchEvent(new Event("focus"));
      expect(api.getOwnerSession).toHaveBeenCalledOnce();
      expect(api.renewOwnerSession).not.toHaveBeenCalled();
      let finish!: () => void;
      api.getBootstrapState.mockReturnValueOnce(
        new Promise((resolve, reject) => {
          finish = () =>
            result === "denied"
              ? reject(
                  Object.assign(new Error("Forbidden"), {
                    kind: "forbidden",
                    retryable: false,
                  }),
                )
              : resolve({
                  data: { organizationRef: "org_after" },
                  etag: '"7"',
                });
        }),
      );
      if (result === "changed")
        api.getOwnerSession.mockResolvedValueOnce({
          data: metadata({
            generation: "22222222-2222-4222-8222-222222222222",
          }),
        });
      transition("pageshow");
      window.dispatchEvent(new Event("focus"));
      await vi.advanceTimersByTimeAsync(0);
      expect(session.phase).toBe("checking");
      expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
      expect(api.getBootstrapState).toHaveBeenCalledTimes(2);
      if (result === "logout") session.invalidate();
      finish();
      await vi.advanceTimersByTimeAsync(0);
      expect(session.phase).toBe(
        result === "ok"
          ? "authenticated"
          : result === "denied"
            ? "forbidden"
            : "unauthenticated",
      );
      expect(session.takeAuthenticatedBootstrap()?.organizationRef).toBe(
        result === "ok" ? "org_after" : undefined,
      );
      expect(api.renewOwnerSession).not.toHaveBeenCalled();
    },
  );
  test("фокус после сбоя фонового чтения восстанавливает и сессию, и права", async () => {
    const session = useSessionStore();
    await session.probe();
    session.takeAuthenticatedBootstrap();
    api.getOwnerSession.mockRejectedValueOnce({
      kind: "unknown",
      retryable: false,
    });
    await session.refreshMetadata();
    expect(session.phase).toBe("error");
    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(0);
    expect(session.phase).toBe("authenticated");
    expect(api.getBootstrapState).toHaveBeenCalledTimes(2);
    expect(session.takeAuthenticatedBootstrap()?.organizationRef).toBe(
      "org_synthetic",
    );
  });
  test("возврат из кеша не отменяет Retry-After и не продлевает срок", async () => {
    const session = useSessionStore();
    await session.probe();
    api.getOwnerSession.mockRejectedValueOnce({
      status: 429,
      kind: "unavailable",
      retryable: true,
      retryAfterSeconds: 4,
    });
    await session.refreshMetadata();
    for (const type of ["pagehide", "pageshow"])
      window.dispatchEvent(Object.assign(new Event(type), { persisted: true }));
    await vi.advanceTimersByTimeAsync(3999);
    expect(session.phase).toBe("checking");
    expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
    expect(api.getBootstrapState).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(1);
    expect(session.phase).toBe("authenticated");
    expect(api.getOwnerSession).toHaveBeenCalledTimes(3);
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
  });
  test("возврат после завершения просмотра не смешивает данные участника и владельца", async () => {
    const session = useSessionStore();
    api.getBootstrapState.mockResolvedValueOnce({
      data: { organizationRef: "org_synthetic", supportViewRef: "support_old" },
      etag: '"7"',
    });
    await session.probe();
    session.takeAuthenticatedBootstrap();
    for (const type of ["pagehide", "pageshow"])
      window.dispatchEvent(Object.assign(new Event(type), { persisted: true }));
    await vi.advanceTimersByTimeAsync(0);
    expect(session.connectionIdentity).toBe("");
    expect(session.authenticatedBootstrap).toBeUndefined();
    expect(session.phase).toBe("unauthenticated");
  });
  test.each(["ok", "changed", "unauthorized"])(
    "после сна дольше access токена ждёт продления без показа прежнего экрана (%s)",
    async (result) => {
      const session = useSessionStore();
      await session.probe();
      session.takeAuthenticatedBootstrap();
      window.dispatchEvent(
        Object.assign(new Event("pagehide"), { persisted: true }),
      );
      await vi.advanceTimersByTimeAsync(61_000);
      const renew = vi.fn(() => {
        expect(session.phase).toBe("checking");
        expect(session.connectionIdentity).toBe("");
        if (result === "unauthorized")
          throw Object.assign(new Error("Unauthorized"), {
            kind: "unauthorized",
          });
        return Promise.resolve({
          data: metadata({
            generation:
              result === "changed"
                ? "22222222-2222-4222-8222-222222222222"
                : metadata().generation,
          }),
        });
      });
      api.renewOwnerSession.mockImplementationOnce(renew);
      api.getOwnerSession.mockImplementationOnce(() => {
        if (!renew.mock.calls.length)
          throw Object.assign(new Error("Unauthorized"), {
            kind: "unauthorized",
          });
        return Promise.resolve({ data: metadata() });
      });
      window.dispatchEvent(
        Object.assign(new Event("pageshow"), { persisted: true }),
      );
      await vi.advanceTimersByTimeAsync(0);
      expect(renew).toHaveBeenCalledOnce();
      expect(api.getBootstrapState).toHaveBeenCalledTimes(
        result === "ok" ? 2 : 1,
      );
      expect(session.phase).toBe(
        result === "ok" ? "authenticated" : "unauthenticated",
      );
    },
  );
  test("повторный возврат отменяет поздний ответ первой проверки", async () => {
    const session = useSessionStore();
    await session.probe();
    session.takeAuthenticatedBootstrap();
    let fail!: () => void;
    api.getBootstrapState.mockReturnValueOnce(
      new Promise((_, reject) => {
        fail = () => reject(new Error("Document suspended"));
      }),
    );
    for (let i = 0; i < 2; i++) {
      for (const type of ["pagehide", "pageshow"])
        window.dispatchEvent(
          Object.assign(new Event(type), { persisted: true }),
        );
      await vi.advanceTimersByTimeAsync(0);
    }
    fail();
    await vi.advanceTimersByTimeAsync(0);
    expect(api.getBootstrapState).toHaveBeenCalledTimes(3);
    expect(session.phase).toBe("authenticated");
    expect(session.takeAuthenticatedBootstrap()?.organizationRef).toBe(
      "org_synthetic",
    );
  });
  test.each([false, true])(
    "после сна отличает успешное продление другой вкладки от паузы после 429 (ограничение %s)",
    async (limited) => {
      const first = useSessionStore();
      const otherPinia = createPinia();
      try {
        await first.probe();
        first.takeAuthenticatedBootstrap();
        window.dispatchEvent(
          Object.assign(new Event("pagehide"), { persisted: true }),
        );
        const second = useSessionStore(otherPinia);
        api.getOwnerSession.mockResolvedValueOnce({
          data: metadata({
            renewAfter: new Date(Date.now() + 59_000).toISOString(),
          }),
        });
        await second.probe();
        if (limited)
          api.renewOwnerSession.mockRejectedValueOnce({
            kind: "unavailable",
            retryable: true,
            status: 429,
            retryAfterSeconds: 8,
          });
        await vi.advanceTimersByTimeAsync(61_000);
        expect(api.renewOwnerSession).toHaveBeenCalledOnce();
        window.dispatchEvent(
          Object.assign(new Event("pageshow"), { persisted: true }),
        );
        await vi.advanceTimersByTimeAsync(0);
        expect(first.phase).toBe(limited ? "checking" : "authenticated");
        expect(api.getBootstrapState).toHaveBeenCalledTimes(limited ? 2 : 3);
        if (limited) {
          await vi.advanceTimersByTimeAsync(5_999);
          expect(first.phase).toBe("checking");
          expect(api.renewOwnerSession).toHaveBeenCalledOnce();
          await vi.advanceTimersByTimeAsync(30);
          expect(first.phase).toBe("authenticated");
          expect(api.getBootstrapState).toHaveBeenCalledTimes(3);
          expect(api.renewOwnerSession).toHaveBeenCalledTimes(2);
        }
      } finally {
        disposePinia(otherPinia);
      }
    },
  );
  test.each([false, true])(
    "проверка продления другой вкладкой после прежнего срока простоя сохраняет абсолютную границу (%s)",
    async (absolute) => {
      const first = useSessionStore();
      const otherPinia = createPinia();
      try {
        const expiresAt = new Date(Date.now() + 60_000).toISOString();
        api.getOwnerSession.mockResolvedValueOnce({
          data: metadata({
            expiresAt,
            ...(absolute ? { absoluteExpiresAt: expiresAt } : {}),
          }),
        });
        await first.probe();
        first.takeAuthenticatedBootstrap();
        window.dispatchEvent(
          Object.assign(new Event("pagehide"), { persisted: true }),
        );
        const second = useSessionStore(otherPinia);
        api.getOwnerSession.mockResolvedValueOnce({
          data: metadata({
            renewAfter: new Date(Date.now() + 59_000).toISOString(),
          }),
        });
        await second.probe();
        await vi.advanceTimersByTimeAsync(61_000);
        window.dispatchEvent(
          Object.assign(new Event("pageshow"), { persisted: true }),
        );
        await vi.advanceTimersByTimeAsync(0);
        expect(first.phase).toBe(
          absolute ? "unauthenticated" : "authenticated",
        );
        expect(api.getBootstrapState).toHaveBeenCalledTimes(absolute ? 2 : 3);
        expect(api.renewOwnerSession).toHaveBeenCalledOnce();
      } finally {
        disposePinia(otherPinia);
      }
    },
  );
  test("продление другой вкладкой завершилось при ожидании аренды на границе прежнего простоя", async () => {
    const first = useSessionStore();
    const otherPinia = createPinia();
    try {
      api.getOwnerSession.mockResolvedValueOnce({
        data: metadata({
          expiresAt: new Date(Date.now() + 60_000).toISOString(),
        }),
      });
      await first.probe();
      first.takeAuthenticatedBootstrap();
      window.dispatchEvent(
        Object.assign(new Event("pagehide"), { persisted: true }),
      );
      const second = useSessionStore(otherPinia);
      api.getOwnerSession.mockResolvedValueOnce({
        data: metadata({
          renewAfter: new Date(Date.now() + 59_000).toISOString(),
        }),
      });
      await second.probe();
      api.renewOwnerSession.mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            setTimeout(() => resolve({ data: metadata() }), 600);
          }),
      );
      await vi.advanceTimersByTimeAsync(59_500);
      window.dispatchEvent(
        Object.assign(new Event("pageshow"), { persisted: true }),
      );
      await vi.advanceTimersByTimeAsync(0);
      expect(first.phase).toBe("checking");
      await vi.advanceTimersByTimeAsync(500);
      expect(first.phase).toBe("authenticated");
      expect(api.getBootstrapState).toHaveBeenCalledTimes(3);
      expect(api.renewOwnerSession).toHaveBeenCalledOnce();
    } finally {
      disposePinia(otherPinia);
    }
  });
  test("возврат во вкладку читает generation/version без продления idle", async () => {
    const session = useSessionStore();
    await session.probe();
    const before = session.connectionIdentity;
    version = 2;
    window.dispatchEvent(new Event("pageshow"));
    await vi.advanceTimersByTimeAsync(0);
    expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
    expect(session.connectionIdentity).not.toBe(before);
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
  });
  test("отклоняет несовпадение CP revision и metadata", async () => {
    api.getOwnerSession.mockResolvedValue({
      data: metadata({ sessionRevision: 8 }),
    });
    const session = useSessionStore();
    await session.probe();
    expect(session.phase).toBe("error");
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
  });
  test("уважает Retry-After при проверке сессии и не повторяет соседний запрос раньше", async () => {
    api.getBootstrapState.mockRejectedValueOnce({
      status: 429,
      code: "RATE_LIMITED",
      kind: "unavailable",
      retryable: true,
      retryAfterSeconds: 2,
    });
    const session = useSessionStore();
    const pending = session.probe();
    await vi.advanceTimersByTimeAsync(1999);
    expect(api.getBootstrapState).toHaveBeenCalledTimes(1);
    expect(api.getOwnerSession).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    await pending;
    expect(session.phase).toBe("authenticated");
  });
  test("при долгом ограничении не блокирует форму входа и не повторяет проверку", async () => {
    api.getOwnerSession.mockRejectedValueOnce({
      status: 429,
      code: "RATE_LIMITED",
      kind: "unavailable",
      retryable: true,
      retryAfterSeconds: 60,
    });
    const session = useSessionStore();
    await session.probe();
    expect(session.phase).toBe("error");
    expect(api.getOwnerSession).toHaveBeenCalledTimes(1);
    expect(session.authenticatedBootstrap).toBeUndefined();
  });
  test.each([true, false])(
    "поздняя проверка входа не закрывает восстановленное окно, успешный ответ %s",
    async (success) => {
      const session = useSessionStore();
      const proof = "a".repeat(64);
      rememberMaintenanceLink(proof);
      preferMaintenanceService(proof);
      await session.probe("resume-service");
      const controller = new AbortController();
      if (!success)
        api.getBootstrapState.mockRejectedValueOnce({
          status: 503,
          kind: "unavailable",
          retryable: true,
        });
      const pending = session.probe("maintenance", controller.signal);
      expect(api.getBootstrapState).toHaveBeenCalledOnce();
      controller.abort();
      await pending;
      expect(session.phase).toBe("maintenance");
      expect(session.authenticatedBootstrap).toBeUndefined();
      expect(prefersMaintenanceService()).toBe(true);
      await session.probe("maintenance", controller.signal);
      expect(api.getBootstrapState).toHaveBeenCalledOnce();
      await session.probe();
      expect(session.phase).toBe("authenticated");
      expect(prefersMaintenanceService()).toBe(false);
    },
  );
  test("панель обслуживания не мигает и не повторяет фоновый запрос при изоляции", async () => {
    const session = useSessionStore();
    const unavailable = { status: 502, kind: "unavailable", retryable: true };
    api.getBootstrapState.mockRejectedValueOnce({
      ...unavailable,
      retryable: false,
    });
    await session.probe();
    expect(session.phase).toBe("error");
    api.getBootstrapState.mockRejectedValueOnce(unavailable);
    const refresh = session.probe("maintenance");
    expect(session.phase).toBe("error");
    expect(session.problem).toBeDefined();
    await refresh;
    expect(api.getBootstrapState).toHaveBeenCalledTimes(2);
    expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
    expect(session.phase).toBe("error");
    await session.probe("maintenance");
    expect(session.phase).toBe("authenticated");
    expect(session.problem).toBeUndefined();
    await session.probe("maintenance");
    expect(api.getBootstrapState).toHaveBeenCalledTimes(3);
  });
  test("повторяет временно недоступный probe", async () => {
    api.getBootstrapState.mockRejectedValueOnce({
      kind: "unavailable",
      retryable: true,
    });
    const session = useSessionStore();
    const pending = session.probe();
    await vi.advanceTimersByTimeAsync(250);
    await pending;
    expect(api.getBootstrapState).toHaveBeenCalledTimes(2);
    expect(session.phase).toBe("authenticated");
  });
  test.each(["getItem", "removeItem"] as const)(
    "блокировка %s после входа не удерживает личный экран при выходе",
    async (operation) => {
      const session = useSessionStore();
      await session.probe();
      vi.spyOn(window.localStorage, operation).mockImplementation(() => {
        throw new DOMException("storage disabled", "SecurityError");
      });
      await expect(session.logout()).resolves.toBeUndefined();
      expect(api.deleteOwnerSession).toHaveBeenCalledOnce();
      expect(session.phase).toBe("unauthenticated");
      expect(session.connectionIdentity).toBe("");
      expect(session.authenticatedBootstrap).toBeUndefined();
    },
  );
  test("запрет очистки хранилища не отменяет выход из соседней вкладки", async () => {
    const session = useSessionStore();
    await session.probe();
    vi.spyOn(window.sessionStorage, "removeItem").mockImplementation(() => {
      throw new DOMException("storage disabled", "SecurityError");
    });
    window.dispatchEvent(
      Object.assign(new Event("storage"), {
        key: "kodex.session.logout",
        newValue: String(Date.now()),
      }),
    );
    expect(session.phase).toBe("unauthenticated");
    expect(session.authenticatedBootstrap).toBeUndefined();
    expect(api.deleteOwnerSession).not.toHaveBeenCalled();
  });
  test("время старого выхода фиксируется до запроса, даже если ответ задержан", async () => {
    const session = useSessionStore();
    await session.probe();
    const startedAt = Date.now();
    const write = vi.spyOn(window.localStorage, "setItem");
    api.deleteOwnerSession.mockImplementationOnce(async () => {
      await vi.advanceTimersByTimeAsync(200);
      return { data: undefined };
    });
    await session.logout();
    expect(write).toHaveBeenCalledWith(
      "kodex.session.logout",
      String(startedAt),
    );
    expect(values.has("kodex.session.logout")).toBe(false);
  });
  test.each(["maintenance", "error"] as const)(
    "выход отменяет фоновый ответ при восстановлении из состояния %s",
    async (from) => {
      const session = useSessionStore();
      if (from === "maintenance") {
        const proof = "a".repeat(64);
        rememberMaintenanceLink(proof);
        preferMaintenanceService(proof);
        await session.probe("resume-service");
      } else {
        api.getBootstrapState.mockRejectedValueOnce({
          kind: "unavailable",
          status: 503,
          retryable: false,
        });
        await session.probe();
      }
      expect(session.phase).toBe(from);
      let complete!: (value: { data: OwnerSessionMetadata }) => void;
      api.getOwnerSession.mockReturnValueOnce(
        new Promise((resolve) => {
          complete = resolve;
        }),
      );
      const pending = session.probe("maintenance");
      window.dispatchEvent(
        Object.assign(new Event("storage"), {
          key: "kodex.session.logout",
          newValue: String(Date.now() - 1),
        }),
      );
      complete({ data: metadata({ version: 99 }) });
      await pending;
      expect(session.phase).toBe(from);
      expect(session.connectionIdentity).toBe("");
      expect(session.authenticatedBootstrap).toBeUndefined();
      expect(api.deleteOwnerSession).not.toHaveBeenCalled();
      await session.probe("maintenance");
      expect(session.phase).toBe("authenticated");
      expect(api.getOwnerSession).toHaveBeenCalledTimes(
        from === "maintenance" ? 2 : 3,
      );
    },
  );
  test.each(["probe", "refreshMetadata"] as const)(
    "ответ старого %s после подтверждённого выхода не открывает вкладку",
    async (operation) => {
      const session = useSessionStore();
      if (operation === "refreshMetadata") await session.probe();
      let complete!: (value: { data: OwnerSessionMetadata }) => void;
      api.getOwnerSession.mockReturnValueOnce(
        new Promise((resolve) => {
          complete = resolve;
        }),
      );
      const pending = session[operation]();
      api.getOwnerSession.mockRejectedValue({
        kind: "unauthorized",
        status: 401,
        retryable: false,
      });
      window.dispatchEvent(
        Object.assign(new Event("storage"), {
          key: "kodex.session.logout",
          newValue: String(Date.now() - 1),
        }),
      );
      complete({ data: metadata({ version: 99 }) });
      await pending;
      await vi.advanceTimersByTimeAsync(0);
      expect(session.phase).toBe("unauthenticated");
      expect(session.connectionIdentity).toBe("");
      expect(session.authenticatedBootstrap).toBeUndefined();
      expect(api.deleteOwnerSession).not.toHaveBeenCalled();
    },
  );
  test("завершает соседнюю вкладку и отбрасывает запоздалый ответ без повторного выхода", async () => {
    const session = useSessionStore();
    await session.probe();
    let complete!: (value: { data: OwnerSessionMetadata }) => void;
    api.getOwnerSession.mockReturnValueOnce(
      new Promise((resolve) => {
        complete = resolve;
      }),
    );
    const pending = session.refreshMetadata();
    const closedAt = String(Date.now());
    const signal = () =>
      window.dispatchEvent(
        Object.assign(new Event("storage"), {
          key: "kodex.session.logout",
          newValue: closedAt,
        }),
      );
    signal();
    complete({ data: metadata({ version: 99 }) });
    await pending;
    expect(session.phase).toBe("unauthenticated");
    expect(session.connectionIdentity).toBe("");
    expect(api.deleteOwnerSession).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    await session.probe();
    signal();
    expect(session.connectionIdentity).toBe("");
    await vi.advanceTimersByTimeAsync(0);
    expect(session.phase).toBe("authenticated");
    expect(api.getBootstrapState).toHaveBeenCalledTimes(3);
  });
  test("успешный выход передаёт только время и не зависит от доступности хранилища", async () => {
    const postMessage = vi.fn();
    vi.stubGlobal(
      "BroadcastChannel",
      class extends EventTarget {
        postMessage = postMessage;
        close() {}
      },
    );
    const session = useSessionStore();
    await session.probe();
    const store = window.localStorage.setItem.bind(window.localStorage);
    vi.spyOn(window.localStorage, "setItem").mockImplementation(
      (key, value) => {
        if (key === "kodex.session.logout") throw new Error("storage disabled");
        store(key, value);
      },
    );
    await session.logout();
    expect(session.phase).toBe("unauthenticated");
    expect(postMessage).toHaveBeenCalledWith({
      type: "session-logout",
      startedAt: Date.now(),
    });
  });
  test("при смене поколения нельзя оставить данные прежнего профиля", async () => {
    const session = useSessionStore();
    await session.probe();
    api.getOwnerSession.mockResolvedValueOnce({
      data: metadata({ generation: "22222222-2222-4222-8222-222222222222" }),
    });
    await session.refreshMetadata();
    expect(session.phase).toBe("unauthenticated");
    expect(session.authenticatedBootstrap).toBeUndefined();
  });
  test("продление не подменяет поколение сеанса", async () => {
    const session = useSessionStore();
    await session.probe();
    api.renewOwnerSession.mockResolvedValueOnce({
      data: metadata({ generation: "22222222-2222-4222-8222-222222222222" }),
    });
    await vi.advanceTimersByTimeAsync(10_000);
    expect(api.renewOwnerSession).toHaveBeenCalledOnce();
    expect(session.phase).toBe("unauthenticated");
    expect(session.authenticatedBootstrap).toBeUndefined();
  });
  test("берёт CP revision с сервера для logout и очищает локальные recovery", async () => {
    values.set("kodex.configuration.git-source-attempts", "safe-intent");
    values.set("kodex.oidc.runtime-secret-draft-suggestion", "safe-intent");
    values.set("kodex.session.revision", "99");
    const session = useSessionStore();
    await session.probe();
    await session.logout();
    expect(api.deleteOwnerSession.mock.calls[0]?.[0]).toMatchObject({
      headers: { "If-Match": '"7"' },
    });
    expect(values.has("kodex.configuration.git-source-attempts")).toBe(false);
    expect(values.has("kodex.oidc.runtime-secret-draft-suggestion")).toBe(
      false,
    );
    expect(session.connectionIdentity).toBe("");
  });
  test("считает logout завершённым при уже закрытой browser Session", async () => {
    const session = useSessionStore();
    await session.probe();
    api.deleteOwnerSession.mockImplementationOnce(() => {
      session.invalidate();
      return Promise.reject(
        Object.assign(new Error("OWNER_CONTEXT_CHANGED"), {
          code: "OWNER_CONTEXT_CHANGED",
          kind: "unknown",
          retryable: false,
        }),
      );
    });

    await expect(session.logout()).resolves.toBeUndefined();
    expect(session.phase).toBe("unauthenticated");
    expect(session.connectionIdentity).toBe("");
  });
  test("повторяет неизвестный logout с тем же ключом и завершает локальную Session", async () => {
    const session = useSessionStore();
    await session.probe();
    api.deleteOwnerSession
      .mockRejectedValueOnce({
        kind: "unavailable",
        code: "UNKNOWN",
        retryable: true,
      })
      .mockResolvedValueOnce({ data: undefined });

    await expect(session.logout()).resolves.toBeUndefined();

    expect(api.deleteOwnerSession).toHaveBeenCalledTimes(2);
    for (const call of api.deleteOwnerSession.mock.calls)
      expect(call[0]).toMatchObject({
        headers: {
          "Idempotency-Key": "00000000-0000-4000-8000-000000000000",
        },
      });
    expect(session.phase).toBe("unauthenticated");
  });
  test("показывает bounded reauth после двух неизвестных исходов logout", async () => {
    const session = useSessionStore();
    await session.probe();
    api.deleteOwnerSession.mockRejectedValue({
      kind: "unavailable",
      code: "UNKNOWN",
      retryable: true,
    });

    await expect(session.logout()).resolves.toBeUndefined();

    expect(api.deleteOwnerSession).toHaveBeenCalledTimes(2);
    expect(session.phase).toBe("error");
    expect(session.problem).toBeDefined();
  });
  test("объединяет redirect и передаёт браузеру только authorization URL", async () => {
    let complete!: (value: { data: { authorizationUrl: string } }) => void;
    api.beginOwnerAuthorization.mockReturnValueOnce(
      new Promise((resolve) => {
        complete = resolve;
      }),
    );
    const session = useSessionStore();
    const first = session.beginLogin("/integrations?section=grants");
    const second = session.beginLogin("/projects");
    await vi.advanceTimersByTimeAsync(0);
    expect(api.beginOwnerAuthorization).toHaveBeenCalledOnce();
    expect(session.phase).toBe("checking");
    complete({ data: { authorizationUrl } });
    await Promise.all([first, second]);
    expect(assign).toHaveBeenCalledExactlyOnceWith(authorizationUrl);
    expect(api.beginOwnerAuthorization.mock.calls[0]?.[0]).toMatchObject({
      body: {},
    });
    expect(values.get("kodex.session.authorization-state")).toBe(state);
    expect([...values.values()].join(" ")).not.toContain("access_token");
    callback();
    expect(await session.completeLogin()).toEqual({
      kind: "login",
      returnPath: "/integrations?section=grants",
    });
    expect(values.has("kodex.session.login-return")).toBe(false);
  });
  test("показывает ошибку redirect без автоматического повтора", async () => {
    const failure = { kind: "unavailable", retryable: true };
    api.beginOwnerAuthorization.mockRejectedValueOnce(failure);
    const session = useSessionStore();
    await expect(session.beginLogin()).rejects.toBe(failure);
    expect(session.phase).toBe("error");
    expect(session.loginFailed).toBe(true);
    expect(api.beginOwnerAuthorization).toHaveBeenCalledOnce();
  });
  test("объединяет callback и повторяет только тот же code/state", async () => {
    callback();
    api.completeOwnerAuthorization.mockRejectedValueOnce({
      kind: "unavailable",
      retryable: true,
    });
    const session = useSessionStore();
    const first = session.completeLogin();
    const second = session.completeLogin();
    await vi.advanceTimersByTimeAsync(250);
    expect(await Promise.all([first, second])).toEqual([
      { kind: "login" },
      { kind: "login" },
    ]);
    expect(api.completeOwnerAuthorization).toHaveBeenCalledTimes(2);
    for (const call of api.completeOwnerAuthorization.mock.calls)
      expect(call[0]).toMatchObject({ body: { code: "one", state } });
    expect(window.location.href).not.toContain("code=");
    expect(values.has("kodex.session.authorization-state")).toBe(false);
  });
  test("отсутствующий pending callback требует нового входа без callback POST", async () => {
    callback();
    values.delete("kodex.session.authorization-state");
    const session = useSessionStore();
    await expect(session.completeLogin()).rejects.toMatchObject({
      status: 401,
      code: "UNAUTHENTICATED",
      kind: "unauthorized",
      retryable: false,
    });
    expect(session.problem?.kind).toBe("unauthorized");
    expect(api.completeOwnerAuthorization).not.toHaveBeenCalled();
    expect(api.beginOwnerAuthorization).not.toHaveBeenCalled();
  });
  test.each([
    { kind: "unauthorized", code: "UNAUTHENTICATED", retryable: false },
    { kind: "unknown", code: "UNKNOWN", retryable: false },
  ])(
    "не повторяет non-retryable callback и сохраняет исходный $kind",
    async (error) => {
      callback();
      api.completeOwnerAuthorization.mockRejectedValueOnce(error);
      const session = useSessionStore();
      await expect(session.completeLogin()).rejects.toBe(error);
      expect(session.problem).toEqual(error);
      expect(api.completeOwnerAuthorization).toHaveBeenCalledOnce();
      expect(api.beginOwnerAuthorization).not.toHaveBeenCalled();
    },
  );
  test("отклоняет чужой state и повторный callback", async () => {
    callback();
    values.set("kodex.session.authorization-state", "b".repeat(43));
    const session = useSessionStore();
    await expect(session.completeLogin()).rejects.toMatchObject({
      code: "UNAUTHENTICATED",
      kind: "unauthorized",
      retryable: false,
    });
    expect(api.completeOwnerAuthorization).not.toHaveBeenCalled();
    callback();
    await session.completeLogin();
    await expect(session.completeLogin()).rejects.toMatchObject({
      code: "UNAUTHENTICATED",
      kind: "unauthorized",
      retryable: false,
    });
    expect(api.completeOwnerAuthorization).toHaveBeenCalledOnce();
  });
  test("связывает fresh Reveal purpose с точным секретом и расходует local intent один раз", async () => {
    const session = useSessionStore();
    await session.beginRuntimeSecretRevealReauth({
      organizationRef: "org_synthetic",
      projectRef: "project_sales",
      secretRef: "secret_main",
    });
    expect(api.beginOwnerAuthorization).toHaveBeenCalledWith(
      expect.objectContaining({
        body: {
          freshAuthentication: true,
          purpose: {
            kind: "RUNTIME_SECRET_REVEAL",
            scopeKind: "PROJECT",
            organizationRef: "org_synthetic",
            projectRef: "project_sales",
            secretRef: "secret_main",
          },
        },
      }),
    );
    callback();
    expect(await session.completeLogin()).toEqual({
      kind: "runtime-secret",
      returnPath: "/projects/project_sales/secrets",
    });
    expect(
      session.consumePendingRuntimeSecretReveal(
        "project_sales",
        "secret_main",
        "org_synthetic",
      ),
    ).toBe(true);
    expect(
      session.consumePendingRuntimeSecretReveal(
        "project_sales",
        "secret_main",
        "org_synthetic",
      ),
    ).toBe(false);
  });
  test("ORG Reveal не переносит projectRef и расходуется только в той же организации", async () => {
    const scope = {
      kind: "ORGANIZATION",
      organizationRef: "org_synthetic",
    } as const;
    api.getRuntimeSecret.mockResolvedValue({
      data: {
        ref: "secret_main",
        scopeKind: "ORGANIZATION",
        organizationRef: scope.organizationRef,
        projectRef: "",
      },
    });
    const session = useSessionStore();
    await session.beginRuntimeSecretRevealReauth({
      projectRef: scope,
      organizationRef: scope.organizationRef,
      secretRef: "secret_main",
    });
    expect(api.beginOwnerAuthorization).toHaveBeenCalledWith(
      expect.objectContaining({
        body: {
          freshAuthentication: true,
          purpose: {
            kind: "RUNTIME_SECRET_REVEAL",
            scopeKind: "ORGANIZATION",
            organizationRef: scope.organizationRef,
            secretRef: "secret_main",
          },
        },
      }),
    );
    callback();
    await session.completeLogin();
    expect(
      session.consumePendingRuntimeSecretReveal(
        scope,
        "secret_main",
        "org_foreign",
      ),
    ).toBe(false);
    expect(
      session.consumePendingRuntimeSecretReveal(
        scope,
        "secret_main",
        scope.organizationRef,
      ),
    ).toBe(true);
    expect(
      session.consumePendingRuntimeSecretReveal(
        scope,
        "secret_main",
        scope.organizationRef,
      ),
    ).toBe(false);
  });
  test("Reveal отклоняет чужой authoritative owner tuple до fresh-login", async () => {
    api.getRuntimeSecret.mockResolvedValue({
      data: {
        ref: "secret_main",
        scopeKind: "PROJECT",
        organizationRef: "org_foreign",
        projectRef: "project_sales",
      },
    });
    const session = useSessionStore();
    await expect(
      session.beginRuntimeSecretRevealReauth({
        projectRef: "project_sales",
        organizationRef: "org_synthetic",
        secretRef: "secret_main",
      }),
    ).rejects.toThrow("scope mismatch");
    expect(api.beginOwnerAuthorization).not.toHaveBeenCalled();
    expect(values.has(intentKey)).toBe(false);
  });
  test("сохраняет receipt-bound Email purpose и после расхода читает metadata", async () => {
    const input = {
      receiptRef: "receipt_synthetic",
      receiptVersion: 7,
      receiptDigest: "a".repeat(64),
      connectionRef: "connection_synthetic",
      invocationRef: "invocation_synthetic",
    };
    const session = useSessionStore();
    await session.beginEmailReconciliationReauth(input);
    expect(api.beginOwnerAuthorization).toHaveBeenCalledWith(
      expect.objectContaining({
        body: {
          freshAuthentication: true,
          purpose: {
            kind: "EMAIL_EFFECT_RECONCILIATION",
            receiptRef: input.receiptRef,
            receiptVersion: 7,
            receiptDigest: input.receiptDigest,
          },
        },
      }),
    );
    expect(session.hasPendingEmailConfirmation(input)).toBe(false);
    callback();
    expect(await session.completeLogin()).toMatchObject({
      kind: "email-reconciliation",
    });
    expect(
      session.hasPendingEmailConfirmation({ ...input, receiptVersion: 8 }),
    ).toBe(false);
    expect(
      session.hasPendingEmailConfirmation(input, Date.now() + 120_000),
    ).toBe(false);
    expect(session.consumePendingEmailConfirmation(input)).toBe(true);
    expect(session.consumePendingEmailConfirmation(input)).toBe(false);
    version++;
    await session.finishEmailConfirmation();
    await vi.advanceTimersByTimeAsync(0);
    expect(api.getOwnerSession).toHaveBeenCalledOnce();
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
  });
  describe("после подтверждённого решения по почтовой квитанции", () => {
    const input = {
      receiptRef: "receipt_synthetic",
      receiptVersion: 7,
      receiptDigest: "a".repeat(64),
      connectionRef: "connection_synthetic",
      invocationRef: "invocation_synthetic",
    };
    const decision = {
      ref: "decision",
      version: 1,
      receiptRef: input.receiptRef,
      receiptVersion: input.receiptVersion,
      receiptDigest: input.receiptDigest,
      invocationRef: input.invocationRef,
      actorRef: "user",
      outcome: "NO_EFFECT_CONFIRMED" as const,
      createdAt: "2026-09-06T10:00:00Z",
      expiresAt: "2026-09-06T10:02:00Z",
    };
    const owner = {
      organizationRef: "org_synthetic",
      currentUser: { ref: "user", displayName: "User" },
      platformRole: "OWNER",
      nextActions: ["OPEN"],
      initialized: true,
      onboardingComplete: true,
      webOnlyReady: true,
    };
    const rotated = "22222222-2222-4222-8222-222222222222";
    const current = () => metadata({ generation: rotated, version: 2 });
    async function prepared() {
      const session = useSessionStore();
      api.getBootstrapState.mockResolvedValue({ data: owner, etag: '"7"' });
      await session.beginEmailReconciliationReauth(input);
      callback();
      await session.completeLogin();
      session.takeAuthenticatedBootstrap();
      expect(session.consumePendingEmailConfirmation(input)).toBe(true);
      api.getOwnerSession.mockResolvedValue({ data: current() });
      return session;
    }
    afterEach(() => setSupportContext(""));

    test("отправляет только запрос повторного чтения без полномочий и данных решения", async () => {
      const postMessage = vi.fn();
      vi.stubGlobal(
        "BroadcastChannel",
        class extends EventTarget {
          postMessage = postMessage;
          close() {}
        },
      );
      const session = await prepared();
      expect(await session.finishEmailConfirmation(decision)).toBe(true);
      expect(postMessage.mock.calls).toEqual([[{ type: "session-recheck" }]]);
    });

    test("вторая вкладка игнорирует данные события и перечитывает сеанс после старого ответа", async () => {
      const channel = new EventTarget();
      vi.stubGlobal(
        "BroadcastChannel",
        class {
          addEventListener = channel.addEventListener.bind(channel);
          removeEventListener = channel.removeEventListener.bind(channel);
          close() {}
        },
      );
      const session = useSessionStore();
      await session.probe();
      const signal = () =>
        channel.dispatchEvent(
          new MessageEvent("message", {
            data: { type: "session-recheck", generation: rotated },
          }),
        );
      signal();
      await vi.advanceTimersByTimeAsync(0);
      expect(session.phase).toBe("authenticated");
      let complete!: (value: { data: OwnerSessionMetadata }) => void;
      api.getOwnerSession
        .mockImplementationOnce(
          () =>
            new Promise((resolve) => {
              complete = resolve;
            }),
        )
        .mockResolvedValueOnce({ data: current() });
      const previous = session.refreshMetadata();
      signal();
      complete({ data: metadata() });
      await previous;
      await vi.advanceTimersByTimeAsync(0);
      expect(session.phase).toBe("unauthenticated");
      expect(session.connectionIdentity).toBe("");
      expect(api.deleteOwnerSession).not.toHaveBeenCalled();
      expect(api.getOwnerSession).toHaveBeenCalledTimes(4);
    });

    test("принимает только одно новое поколение после двух сверок сеанса и bootstrap", async () => {
      const session = await prepared();
      expect(await session.finishEmailConfirmation(decision)).toBe(true);
      expect(session.phase).toBe("authenticated");
      expect(session.connectionIdentity).toBe(rotated + ":2");
      expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
      expect(api.getBootstrapState).toHaveBeenCalledTimes(2);
      expect(session.consumePendingEmailConfirmation(input)).toBe(false);
      api.getOwnerSession.mockResolvedValue({ data: metadata({ version: 3 }) });
      await session.refreshMetadata();
      expect(session.phase).toBe("unauthenticated");
    });
    test.each([
      ["субъект", { currentUser: { ref: "other" } }],
      ["организация", { organizationRef: "other" }],
      ["роль", { platformRole: "MEMBER" }],
      ["права", { nextActions: [] }],
      ["просмотр", { supportViewRef: "view" }],
    ])(
      "закрывает сеанс, если изменились данные bootstrap — %s",
      async (_, patch) => {
        const session = await prepared();
        api.getBootstrapState.mockResolvedValue({
          data: { ...owner, ...patch },
          etag: '"7"',
        });
        expect(await session.finishEmailConfirmation(decision)).toBe(false);
        expect(session.phase).toBe("unauthenticated");
      },
    );
    test.each([
      "другая квитанция",
      "ревизия",
      "номер версии",
      "другое семейство",
      "смена поколения",
      "ошибка чтения",
    ])("отвергает неподтверждённое решение — %s", async (reason) => {
      const session = await prepared();
      if (reason === "ревизия")
        api.getBootstrapState.mockResolvedValue({ data: owner, etag: '"8"' });
      if (reason === "номер версии")
        api.getOwnerSession.mockResolvedValue({
          data: { ...current(), version: 3 },
        });
      if (reason === "другое семейство")
        api.getOwnerSession.mockResolvedValue({
          data: { ...current(), absoluteExpiresAt: "2026-09-06T11:30:00Z" },
        });
      if (reason === "смена поколения")
        api.getOwnerSession
          .mockResolvedValueOnce({ data: current() })
          .mockResolvedValueOnce({ data: metadata() });
      if (reason === "ошибка чтения")
        api.getBootstrapState.mockRejectedValueOnce(new Error("Unavailable"));
      const value =
        reason === "другая квитанция"
          ? { ...decision, receiptRef: "other" }
          : decision;
      expect(await session.finishEmailConfirmation(value)).toBe(false);
      expect(session.phase).toBe("unauthenticated");
    });
    test.each(["выход", "просмотр", "выход в соседней вкладке", "новый вход"])(
      "не возвращает старое решение после гонки — %s",
      async (event) => {
        const session = await prepared();
        let resolve!: (result: { data: OwnerSessionMetadata }) => void;
        api.getOwnerSession
          .mockResolvedValueOnce({ data: current() })
          .mockImplementationOnce(
            () =>
              new Promise((done) => {
                resolve = done;
              }),
          );
        const pending = session.finishEmailConfirmation(decision);
        await vi.advanceTimersByTimeAsync(0);
        expect(resolve).toBeTypeOf("function");
        if (event === "выход") await session.logout();
        if (event === "просмотр") setSupportContext("active");
        if (event === "выход в соседней вкладке")
          window.dispatchEvent(
            Object.assign(new Event("storage"), {
              key: "kodex.session.logout",
              newValue: String(Date.now()),
            }),
          );
        if (event === "новый вход") {
          api.getOwnerSession.mockResolvedValue({
            data: metadata({ version: 5 }),
          });
          await session.probe();
        }
        resolve({ data: current() });
        expect(await pending).toBe(false);
        expect(session.phase).toBe(
          event === "новый вход" ? "authenticated" : "unauthenticated",
        );
        expect(session.connectionIdentity).not.toBe(rotated + ":2");
      },
    );
  });
  test("политика окружения запрашивает fresh login без secret purpose", async () => {
    const session = useSessionStore();
    await session.beginRuntimeEnvironmentPolicyReauth({
      environmentRef: "environment_main",
      operation: "PUBLISH",
      projectRef: "project_sales",
    });
    expect(api.beginOwnerAuthorization).toHaveBeenCalledWith(
      expect.objectContaining({ body: { freshAuthentication: true } }),
    );
    callback();
    expect(await session.completeLogin()).toEqual({
      kind: "runtime-environment-policy",
      returnPath: "/projects/project_sales/environments/environment_main",
    });
    expect(
      session.hasPendingRuntimeSecretReveal(
        "project_sales",
        "environment_main",
        "org_synthetic",
      ),
    ).toBe(false);
  });
  test("не исполняет callback с подменённым return path", async () => {
    const session = useSessionStore();
    await session.beginRuntimeSecretRevealReauth({
      organizationRef: "org_synthetic",
      projectRef: "project_sales",
      secretRef: "secret_main",
    });
    const intent = JSON.parse(values.get(intentKey) ?? "{}") as Record<
      string,
      unknown
    >;
    values.set(
      intentKey,
      JSON.stringify({ ...intent, returnPath: "https://foreign.test" }),
    );
    callback();
    await expect(session.completeLogin()).rejects.toThrow("state is invalid");
    expect(api.completeOwnerAuthorization).not.toHaveBeenCalled();
  });
  test("отменяет renewal до logout и игнорирует поздний metadata ответ после invalidate", async () => {
    let aborted = false;
    api.renewOwnerSession.mockImplementationOnce(
      (options: { signal: AbortSignal }) =>
        new Promise((_, reject) => {
          options.signal.addEventListener("abort", () => {
            aborted = true;
            reject(new DOMException("aborted", "AbortError"));
          });
        }),
    );
    const session = useSessionStore();
    await session.probe();
    await vi.advanceTimersByTimeAsync(10_000);
    await session.logout();
    expect(aborted).toBe(true);
    expect(session.phase).toBe("unauthenticated");
    await session.probe();
    let complete!: (value: { data: OwnerSessionMetadata }) => void;
    api.getOwnerSession.mockReturnValueOnce(
      new Promise((resolve) => {
        complete = resolve;
      }),
    );
    const pending = session.refreshMetadata();
    session.invalidate();
    complete({ data: metadata({ version: 99 }) });
    await pending;
    expect(session.phase).toBe("unauthenticated");
    expect(session.connectionIdentity).toBe("");
  });
});

describe("проверка чтения без перехода на вход", () => {
  const owner = {
    organizationRef: "org_synthetic",
    currentUser: { ref: "usr_owner" },
    platformRole: "OWNER",
    nextActions: [],
  } as unknown as BootstrapState;
  async function pause() {
    const session = useSessionStore();
    api.getBootstrapState.mockResolvedValue({ data: owner, etag: '"7"' });
    await session.probe();
    api.getOwnerSession.mockClear();
    api.getBootstrapState.mockClear();
    return {
      session,
      guard: session.captureOwnerRead(owner),
      read: vi.fn().mockResolvedValue(true),
    };
  }
  test.each(["без сверки", "отказ", "успех", "обслуживание"])(
    "срок после отказа прокси на PUT продления — %s",
    async (cause) => {
      const { session, read } = await pause();
      api.renewOwnerSession.mockRejectedValueOnce({
        code: ingressProxyRecoveryCode,
        kind: "unavailable",
        retryable: false,
      });
      await vi.advanceTimersByTimeAsync(10_000);
      expect(session.problem?.code).toBe(ingressProxyRecoveryCode);
      const guard = session.captureOwnerRead(owner);
      if (cause === "обслуживание") await session.setMaintenanceChannel(true);
      if (cause === "успех" || cause === "отказ") {
        read.mockResolvedValue(cause === "успех");
        api.getOwnerSession.mockImplementation(() =>
          Promise.resolve({
            data: metadata({
              renewAfter: new Date(Date.now() + 1_200_000).toISOString(),
            }),
          }),
        );
        expect(await guard.verify(new AbortController().signal, read)).toBe(
          cause === "успех",
        );
      }
      if (cause !== "обслуживание") {
        await vi.advanceTimersByTimeAsync(guard.deadline - Date.now() - 1);
        expect(session.phase).toBe("authenticated");
      }
      await vi.advanceTimersByTimeAsync(guard.deadline - Date.now());
      expect(api.renewOwnerSession).toHaveBeenCalledOnce();
      expect(session.phase).toBe(
        cause === "успех"
          ? "authenticated"
          : cause === "обслуживание"
            ? "maintenance"
            : "unauthenticated",
      );
    },
  );
  test("продление после отказа прокси возобновляется по последнему проверенному сроку", async () => {
    const { session, read } = await pause();
    api.renewOwnerSession.mockRejectedValueOnce({
      code: ingressProxyRecoveryCode,
      kind: "unavailable",
      retryable: false,
    });
    await vi.advanceTimersByTimeAsync(10000);
    expect(api.renewOwnerSession).toHaveBeenCalledOnce();
    expect(session.problem?.code).toBe(ingressProxyRecoveryCode);
    const guard = session.captureOwnerRead(owner);
    expect(await guard.verify(new AbortController().signal, read)).toBe(true);
    expect(api.renewOwnerSession).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(9999);
    expect(api.renewOwnerSession).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(1);
    expect(api.renewOwnerSession).toHaveBeenCalledTimes(2);
    expect(session.problem).toBeUndefined();
    expect(session.phase).toBe("authenticated");
  });
  test("проверяет текущего владельца и ресурс между двумя GET без записи и смены фазы", async () => {
    const { session, guard, read } = await pause();
    expect(await guard.verify(new AbortController().signal, read)).toBe(true);
    expect(session.phase).toBe("authenticated");
    expect(read).toHaveBeenCalledOnce();
    expect(api.getOwnerSession).toHaveBeenCalledTimes(2);
    expect(api.getBootstrapState).toHaveBeenCalledOnce();
    expect(api.getBootstrapState).toHaveBeenCalledWith(
      expect.objectContaining({ cache: "no-store" }),
    );
    expect(api.renewOwnerSession).not.toHaveBeenCalled();
    expect(api.beginOwnerAuthorization).not.toHaveBeenCalled();
  });
  test.each([
    { currentUser: { ref: "usr_other" } },
    { organizationRef: "org_other" },
    { supportViewRef: "sup_other" },
    { platformRole: "MEMBER" },
    { nextActions: ["CREATE_PROJECT"] },
  ])("закрывает прежний экран при смене прав %o", async (change) => {
    const { session, guard, read } = await pause();
    api.getBootstrapState.mockResolvedValueOnce({
      data: { ...owner, ...change },
      etag: '"7"',
    });
    expect(await guard.verify(new AbortController().signal, read)).toBe(false);
    expect(read).not.toHaveBeenCalled();
    expect(session.phase).toBe("unauthenticated");
  });
  test.each(["generation", "sessionRevision", "aborted", "expired"])(
    "проверка после чтения решения исключает %s",
    async (cause) => {
      const { guard, read } = await pause();
      const controller = new AbortController();
      read.mockImplementationOnce(() => {
        if (cause === "aborted") controller.abort();
        else if (cause === "expired") vi.setSystemTime(guard.deadline);
        else
          api.getOwnerSession.mockResolvedValueOnce({
            data: metadata(
              cause === "sessionRevision"
                ? { sessionRevision: 8 }
                : { generation: "22222222-2222-4222-8222-222222222222" },
            ),
          });
        return Promise.resolve(true);
      });
      expect(await guard.verify(controller.signal, read)).toBe(false);
      expect(read).toHaveBeenCalledOnce();
    },
  );
});
