import { createDeferred } from "@/test-utils/create-deferred";
import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ProviderAccount, ProviderAccountPage } from "./model";
import { KnownMutationRejection } from "@/shared/api/mutation-rejection";

const api = vi.hoisted(() => ({
  authorizeProviderApiKey: vi.fn(),
  createProviderAccount: vi.fn(),
  deleteProviderAccountRecord: vi.fn(),
  loadProviderAccount: vi.fn(),
  loadProviderAccounts: vi.fn(),
  loadProviderDefinitions: vi.fn(),
  reauthorizeProviderDevice: vi.fn(),
  revokeProviderAccount: vi.fn(),
  setProviderAccountEnabled: vi.fn(),
  startDeviceAuthorization: vi.fn(),
  pollDeviceAuthorization: vi.fn(),
  verifyAccountAuthorization: vi.fn(),
}));
vi.mock("./api", () => api);
vi.mock("@/shared/api/client", () => ({
  requestSignal: () => new AbortController().signal,
}));

import { usePersonalProviderAccountsStore, useProvidersStore } from "./store";

function account(overrides: Partial<ProviderAccount> = {}): ProviderAccount {
  return {
    ref: "pacc_primary",
    version: 1,
    definitionKey: "openai-codex",
    name: "Основная запись",
    externalAccountMasked: "ow***er",
    state: "AUTHORIZED",
    enabled: true,
    ready: true,
    maximumConcurrentExecutions: 10,
    nextActions: ["DISABLE", "REVOKE", "CONFIGURE_CREDENTIAL", "TEST"],
    createdAt: "2026-08-30T08:00:00Z",
    updatedAt: "2026-08-30T08:00:00Z",
    ...overrides,
  };
}

function deferred<T>() {
  const { promise, resolve } = createDeferred<T>();
  return { promise, resolve };
}

describe("providers store", () => {
  beforeEach(() => {
    const values = new Map<string, string>();
    vi.stubGlobal("window", {
      sessionStorage: {
        getItem: (key: string) => values.get(key) ?? null,
        setItem: (key: string, value: string) => values.set(key, value),
        removeItem: (key: string) => values.delete(key),
      },
    });
    setActivePinia(createPinia());
    vi.clearAllMocks();
    api.loadProviderDefinitions.mockResolvedValue({
      items: [],
      nextPageToken: "",
    });
  });
  afterEach(() => {
    useProvidersStore().stopAllPolling();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });
  it("после известного 412 читает свежую account projection до нового действия", async () => {
    const store = useProvidersStore();
    const previous = account({ nextActions: ["DELETE"] });
    const fresh = { ...previous, version: 2 };
    store.accounts = [previous];
    api.deleteProviderAccountRecord.mockRejectedValueOnce(
      new KnownMutationRejection(412),
    );
    api.loadProviderAccount.mockResolvedValueOnce(fresh);
    await expect(store.remove(previous)).rejects.toMatchObject({ status: 412 });
    expect(store.accounts).toEqual([fresh]);
    expect(store.busyRefs).toEqual([]);
    expect(api.deleteProviderAccountRecord).toHaveBeenCalledTimes(1);
    api.deleteProviderAccountRecord.mockResolvedValueOnce(fresh);
    await store.remove(fresh);
    expect(api.deleteProviderAccountRecord.mock.calls[1]?.[0]).toMatchObject({
      version: 2,
    });
    expect(api.deleteProviderAccountRecord.mock.calls[1]?.[1]).not.toBe(
      api.deleteProviderAccountRecord.mock.calls[0]?.[1],
    );
  });
  it("после отказа refresh не оставляет stale account доступной для команды", async () => {
    const store = useProvidersStore();
    const previous = account({ nextActions: ["DELETE"] });
    store.accounts = [previous];
    api.deleteProviderAccountRecord.mockRejectedValueOnce(
      new KnownMutationRejection(412),
    );
    api.loadProviderAccount.mockRejectedValueOnce(new Error("Access revoked"));
    await expect(store.remove(previous)).rejects.toThrow("Access revoked");
    expect(store.accounts).toEqual([]);
    expect(store.busyRefs).toEqual([]);
  });

  it("открывает пустую выдачу без соединения и не включает допуск по снимку", async () => {
    api.loadProviderAccounts.mockResolvedValueOnce({
      items: [],
      nextPageToken: "",
      nextActions: ["CREATE_CONNECTION"],
    });
    const store = useProvidersStore();
    await store.openCatalog(32, 7);
    expect(api.loadProviderAccounts).toHaveBeenCalledOnce();
    expect(api.loadProviderAccounts.mock.calls[0]?.[5]).toBe(32);
    expect(api.loadProviderDefinitions.mock.calls[0]?.[3]).toBe(7);
    expect(store.loading).toBe(false);
    expect(store.problem).toBeUndefined();
    expect(store.snapshotReady).toBe(false);
    expect(store.accounts).toEqual([]);
  });

  it("снимок, пришедший во время чтения, отменяет запоздалый ответ", async () => {
    const read = deferred<ProviderAccountPage>();
    api.loadProviderAccounts.mockReturnValueOnce(read.promise);
    const store = useProvidersStore();
    const pending = store.openCatalog(15, 8);
    expect(store.loading).toBe(true);
    store.applySnapshot([account({ version: 3 })], "", [], []);
    read.resolve({ items: [account()], nextPageToken: "", nextActions: [] });
    await pending;
    await store.openCatalog(15, 8);
    expect(api.loadProviderAccounts).toHaveBeenCalledOnce();
    expect(store.accounts[0]?.version).toBe(3);
    expect(store.snapshotReady).toBe(true);
  });

  it("не повторяет чтение явно недоступного каталога", async () => {
    const store = useProvidersStore();
    store.applyUnavailableCatalog();
    await store.openCatalog(15, 8);
    expect(api.loadProviderAccounts).not.toHaveBeenCalled();
    expect(store.catalogUnavailable).toBe(true);
  });

  it("не позволяет устаревшему поиску перезаписать новый", async () => {
    const first = deferred<ProviderAccountPage>();
    const second = deferred<ProviderAccountPage>();
    api.loadProviderAccounts
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise);
    const store = useProvidersStore();

    const oldLoad = store.load("old");
    const newLoad = store.load("new");
    second.resolve({
      items: [account({ name: "NEW" })],
      nextPageToken: "",
      nextActions: ["CREATE_CONNECTION"],
    });
    await newLoad;
    first.resolve({
      items: [account({ name: "OLD" })],
      nextPageToken: "",
      nextActions: [],
    });
    await oldLoad;

    expect(store.accounts.map((item) => item.name)).toEqual(["NEW"]);
    expect(store.pageNextActions).toEqual(["CREATE_CONNECTION"]);
  });

  it("сохраняет обе страницы при ошибке курсора и запрашивает повтор только после команды", async () => {
    const store = useProvidersStore();
    store.applySnapshot([account()], "a", [], [], "d");
    api.loadProviderAccounts.mockResolvedValueOnce({
      items: [],
      nextPageToken: "a",
      nextActions: [],
    });
    api.loadProviderDefinitions.mockResolvedValueOnce({
      items: [],
      nextPageToken: "d",
    });
    await Promise.all([store.loadMore(), store.loadMoreDefinitions()]);
    expect(store.accountsPageFailed).toBe(true);
    expect(store.definitionsPageFailed).toBe(true);
    expect(store.accounts).toEqual([account()]);
    expect(store.accountsNextPageToken).toBe("a");
    expect(store.definitionsNextPageToken).toBe("d");
    api.loadProviderAccounts.mockResolvedValueOnce({
      items: [account({ ref: "pacc_other" })],
      nextPageToken: "",
      nextActions: [],
    });
    await Promise.all([
      store.loadMore(),
      store.loadMore(),
      store.loadMoreDefinitions(),
      store.loadMoreDefinitions(),
    ]);
    expect(store.accountsPageFailed).toBe(false);
    expect(store.definitionsPageFailed).toBe(false);
    expect(store.accounts).toHaveLength(2);
    expect(api.loadProviderAccounts).toHaveBeenCalledTimes(2);
    expect(api.loadProviderDefinitions).toHaveBeenCalledTimes(2);
  });
  it("обновлённый снимок не принимает старую страницу даже с тем же курсором", async () => {
    const store = useProvidersStore();
    store.applySnapshot([account()], "a", [], [], "d");
    const accounts = deferred<ProviderAccountPage>();
    const definitions = deferred<{ items: never[]; nextPageToken: string }>();
    api.loadProviderAccounts.mockReturnValueOnce(accounts.promise);
    api.loadProviderDefinitions.mockReturnValueOnce(definitions.promise);
    const pending = Promise.all([
      store.loadMore(),
      store.loadMoreDefinitions(),
    ]);
    store.applySnapshot([account({ version: 2 })], "a", [], [], "d");
    accounts.resolve({
      items: [account({ ref: "pacc_old" })],
      nextPageToken: "",
      nextActions: [],
    });
    definitions.resolve({ items: [], nextPageToken: "" });
    await pending;
    expect(store.accounts).toEqual([account({ version: 2 })]);
    expect(store.accountsNextPageToken).toBe("a");
    expect(store.definitionsNextPageToken).toBe("d");
    expect(store.loadingMore || store.definitionsLoadingMore).toBe(false);
  });

  it("добавляет cursor-страницу без дублей", async () => {
    api.loadProviderAccounts
      .mockResolvedValueOnce({
        items: [account()],
        nextPageToken: "next",
        nextActions: [],
      })
      .mockResolvedValueOnce({
        items: [
          account({ version: 2 }),
          account({ ref: "pacc_second", name: "Вторая" }),
        ],
        nextPageToken: "",
        nextActions: [],
      });
    const store = useProvidersStore();

    await store.load();
    await store.loadMore();

    expect(store.accounts).toHaveLength(2);
    expect(
      store.accounts.find((item) => item.ref === "pacc_primary")?.version,
    ).toBe(2);
    expect(api.loadProviderAccounts).toHaveBeenLastCalledWith(
      "",
      "next",
      expect.any(AbortSignal),
      undefined,
      undefined,
      20,
      false,
    );
  });

  it("держит личный список отдельно от общих аккаунтов", async () => {
    const shared = useProvidersStore();
    const personal = usePersonalProviderAccountsStore();
    shared.applySnapshot([account()], "", []);
    api.loadProviderAccounts.mockResolvedValue({
      items: [account({ ref: "pacc_private", personal: true })],
      nextPageToken: "",
      nextActions: ["CREATE_CONNECTION"],
    });

    await personal.load();

    expect(api.loadProviderAccounts).toHaveBeenLastCalledWith(
      "",
      undefined,
      expect.any(AbortSignal),
      undefined,
      undefined,
      20,
      true,
    );
    expect(shared.accounts.map((item) => item.ref)).toEqual(["pacc_primary"]);
    expect(personal.accounts.map((item) => item.ref)).toEqual(["pacc_private"]);
  });

  it("после публикации заменяет снимок каталога и отбрасывает ответ после потери доступа", async () => {
    const store = useProvidersStore();
    const entry = {
      key: "opencode-new",
      name: "Новый",
      description: "",
      authorizationMethods: [],
      modelIds: [],
      defaultModelId: "",
      available: false,
      ready: false,
      readinessBlockers: [],
    };
    store.applySnapshot([account()], "", [], [entry], "old");
    api.loadProviderDefinitions.mockResolvedValueOnce({
      items: [{ ...entry, available: true }],
      nextPageToken: "fresh",
    });
    await store.refreshPublishedDefinitions(7);
    store.restoreSnapshot();
    expect(store.definitions[0]?.available).toBe(true);
    expect(store.definitionsNextPageToken).toBe("fresh");
    expect(store.accounts).toHaveLength(1);
    expect(api.loadProviderAccounts).not.toHaveBeenCalled();
    const pending = deferred<{
      items: (typeof entry)[];
      nextPageToken: string;
    }>();
    api.loadProviderDefinitions.mockReturnValueOnce(pending.promise);
    const read = store.refreshPublishedDefinitions();
    store.applyUnavailableCatalog();
    pending.resolve({ items: [entry], nextPageToken: "stale" });
    await read;
    expect(store.snapshotDefinitions[0]?.available).toBe(true);
    expect(store.definitionsNextPageToken).toBe("");
    expect(store.definitionsLoadingMore).toBe(false);
  });

  it("добавляет cursor-страницу definitions без дублей", async () => {
    api.loadProviderAccounts.mockResolvedValue({
      items: [],
      nextPageToken: "",
      nextActions: [],
    });
    api.loadProviderDefinitions
      .mockResolvedValueOnce({
        items: [
          {
            key: "openai-codex",
            name: "OpenAI Codex",
            description: "Provider",
            authorizationMethods: ["DEVICE_CODE"],
            modelIds: ["gpt-5.6"],
            defaultModelId: "gpt-5.6",
            available: true,
            ready: true,
            readinessBlockers: [],
          },
        ],
        nextPageToken: "definitions-next",
      })
      .mockResolvedValueOnce({
        items: [
          {
            key: "openai-codex",
            name: "OpenAI Codex updated",
            description: "Provider",
            authorizationMethods: ["DEVICE_CODE", "API_KEY"],
            modelIds: ["gpt-5.6"],
            defaultModelId: "gpt-5.6",
            available: true,
            ready: true,
            readinessBlockers: [],
          },
        ],
        nextPageToken: "",
      });
    const store = useProvidersStore();

    await store.load();
    await store.loadMoreDefinitions();

    expect(store.definitions).toHaveLength(1);
    expect(store.definitions[0]?.name).toBe("OpenAI Codex updated");
    expect(api.loadProviderDefinitions).toHaveBeenLastCalledWith(
      "",
      "definitions-next",
      expect.any(AbortSignal),
      20,
    );
  });

  it("закрыто отклоняет создание без server-owned nextAction", async () => {
    const store = useProvidersStore();

    await expect(
      store.create({ definitionKey: "openai-codex", name: "Запись" }),
    ).rejects.toThrow("Provider account creation is unavailable");
    expect(api.createProviderAccount).not.toHaveBeenCalled();

    store.pageNextActions = ["CREATE_CONNECTION"];
    api.createProviderAccount.mockResolvedValue(account());
    await store.create({ definitionKey: "openai-codex", name: "Запись" });
    expect(api.createProviderAccount).toHaveBeenCalledOnce();
  });

  it("не сохраняет API key в Pinia state и закрыто отклоняет отсутствующее действие", async () => {
    const allowed = account();
    api.authorizeProviderApiKey.mockResolvedValue(allowed);
    const store = useProvidersStore();
    store.accounts = [allowed];

    await store.authorizeApiKey(allowed, "must-never-enter-store");
    await store.authorizeApiKey(
      account({ nextActions: [] }),
      "must-not-be-sent",
    );

    expect(api.authorizeProviderApiKey).toHaveBeenCalledTimes(1);
    expect(JSON.stringify(store.$state)).not.toContain(
      "must-never-enter-store",
    );
    expect(JSON.stringify(store.$state)).not.toContain("must-not-be-sent");
  });

  it("polling pending device flow не зависит от отсутствующего UI action", async () => {
    vi.useFakeTimers();
    const pending = account({
      state: "PENDING_AUTHORIZATION",
      nextActions: ["REVOKE"],
      authorization: {
        ref: "pauth_one",
        method: "DEVICE_CODE",
        state: "PENDING",
        expiresAt: "2099-08-30T08:10:00Z",
      },
    });
    const authorized = account({ version: 2 });
    api.startDeviceAuthorization.mockResolvedValue(pending);
    api.pollDeviceAuthorization.mockResolvedValue(authorized);
    const store = useProvidersStore();
    const configurable = account();
    store.accounts = [configurable];

    await store.startDevice(configurable);
    expect(store.pollingRefs).toEqual([pending.ref]);
    await vi.advanceTimersByTimeAsync(4_000);

    expect(api.pollDeviceAuthorization).toHaveBeenCalledWith(pending);
    expect(api.verifyAccountAuthorization).not.toHaveBeenCalled();
    expect(store.pollingRefs).toEqual([]);
    expect(store.accounts[0]?.state).toBe("AUTHORIZED");
  });

  it("сохраняет элементы управления и совпадающий снимок при фоновом polling", async () => {
    vi.useFakeTimers();
    const pending = account({
      state: "PENDING_AUTHORIZATION",
      authorization: {
        ref: "pauth_pending",
        method: "DEVICE_CODE",
        state: "PENDING",
        expiresAt: "2099-08-30T08:10:00Z",
      },
    });
    const response = deferred<ProviderAccount>();
    api.pollDeviceAuthorization.mockReturnValue(response.promise);
    const store = useProvidersStore();
    store.accounts = [pending];
    store.resumeDeviceAuthorizationPolling();
    const accounts = store.accounts;
    const polling = store.pollingRefs;

    await vi.advanceTimersByTimeAsync(4_000);
    expect(store.busyRefs).toEqual([]);
    const manual = store.refreshAuthorization(pending);
    response.resolve(structuredClone(pending));
    await manual;

    expect(api.pollDeviceAuthorization).toHaveBeenCalledTimes(1);
    expect(store.accounts).toBe(accounts);
    expect(store.pollingRefs).toBe(polling);
    store.stopAllPolling();
  });

  it("возобновляет polling после загрузки без UI action", async () => {
    vi.useFakeTimers();
    const pending = account({
      state: "PENDING_AUTHORIZATION",
      enabled: false,
      ready: false,
      nextActions: ["REVOKE"],
      authorization: {
        ref: "pauth_loaded",
        method: "DEVICE_CODE",
        state: "PENDING",
        expiresAt: "2099-08-30T08:10:00Z",
      },
    });
    const failed = account({
      ...pending,
      version: 2,
      state: "REAUTHORIZATION_REQUIRED",
      nextActions: ["CONFIGURE_CREDENTIAL", "REVOKE"],
      authorization: {
        ref: "pauth_loaded",
        method: "DEVICE_CODE",
        state: "FAILED",
        expiresAt: "2099-08-30T08:10:00Z",
      },
    });
    api.loadProviderAccounts.mockResolvedValue({
      items: [pending],
      nextPageToken: "",
      nextActions: [],
    });
    api.pollDeviceAuthorization.mockResolvedValue(failed);
    const store = useProvidersStore();

    await store.load();
    expect(store.pollingRefs).toEqual([pending.ref]);
    await vi.advanceTimersByTimeAsync(4_000);

    expect(api.pollDeviceAuthorization).toHaveBeenCalledWith(pending);
    expect(store.accounts).toEqual([failed]);
    expect(store.pollingRefs).toEqual([]);
  });

  it("сразу сверяет просроченный PENDING с materializer после загрузки", async () => {
    vi.useFakeTimers();
    const pending = account({
      state: "PENDING_AUTHORIZATION",
      enabled: false,
      ready: false,
      nextActions: ["REFRESH_AUTHORIZATION", "REVOKE"],
      authorization: {
        ref: "pauth_expired",
        method: "DEVICE_CODE",
        state: "PENDING",
        expiresAt: "2020-01-01T00:00:00Z",
      },
    });
    const failed = account({
      ...pending,
      version: 2,
      state: "REAUTHORIZATION_REQUIRED",
      nextActions: ["CONFIGURE_CREDENTIAL", "REVOKE"],
      authorization: {
        ref: "pauth_expired",
        method: "DEVICE_CODE",
        state: "FAILED",
        expiresAt: "2020-01-01T00:00:00Z",
      },
    });
    api.loadProviderAccounts.mockResolvedValue({
      items: [pending],
      nextPageToken: "",
      nextActions: [],
    });
    api.pollDeviceAuthorization.mockResolvedValue(failed);
    const store = useProvidersStore();

    await store.load();
    await vi.advanceTimersByTimeAsync(0);

    expect(api.pollDeviceAuthorization).toHaveBeenCalledWith(pending);
    expect(store.accounts).toEqual([failed]);
    expect(store.pollingRefs).toEqual([]);
  });

  it("использует reauthorize для expired device flow и delete для API key", async () => {
    const expired = account({
      state: "REAUTHORIZATION_REQUIRED",
      nextActions: ["CONFIGURE_CREDENTIAL", "REVOKE"],
      authorization: {
        ref: "pauth_old",
        method: "DEVICE_CODE",
        state: "FAILED",
      },
    });
    const pending = account({
      version: 2,
      state: "PENDING_AUTHORIZATION",
      nextActions: ["REFRESH_AUTHORIZATION", "REVOKE"],
      authorization: {
        ref: "pauth_new",
        method: "DEVICE_CODE",
        state: "PENDING",
      },
    });
    api.reauthorizeProviderDevice.mockResolvedValue(pending);
    const apiKey = account({
      nextActions: ["DELETE", "REVOKE"],
      authorization: {
        ref: "pauth_key",
        method: "API_KEY",
        state: "AUTHORIZED",
      },
    });
    api.deleteProviderAccountRecord.mockResolvedValue({
      ...apiKey,
      state: "REVOKED",
    });
    const store = useProvidersStore();

    await store.startDevice(expired);
    await store.remove(apiKey);

    expect(api.reauthorizeProviderDevice).toHaveBeenCalledWith(
      expired,
      expect.any(String),
    );
    expect(api.startDeviceAuthorization).not.toHaveBeenCalled();
    expect(api.deleteProviderAccountRecord).toHaveBeenCalledWith(
      apiKey,
      expect.any(String),
    );
    expect(api.revokeProviderAccount).not.toHaveBeenCalled();
  });
  it("не подменяет отзыв API-key командой удаления", async () => {
    const item = account({
      nextActions: ["REVOKE"],
      authorization: {
        ref: "pauth_key",
        method: "API_KEY",
        state: "AUTHORIZED",
      },
    });
    api.revokeProviderAccount.mockResolvedValue({ ...item, state: "REVOKED" });
    const store = useProvidersStore();
    await store.revoke(item);
    expect(api.revokeProviderAccount).toHaveBeenCalledWith(item);
    expect(api.deleteProviderAccountRecord).not.toHaveBeenCalled();
    await store.remove(item);
    expect(api.deleteProviderAccountRecord).not.toHaveBeenCalled();
  });

  it.each(["start", "refresh"])(
    "не возобновляет polling после закрытия во время %s",
    async (operation) => {
      vi.useFakeTimers();
      const pending = account({
        state: "PENDING_AUTHORIZATION",
        nextActions: ["REFRESH_AUTHORIZATION", "CONFIGURE_CREDENTIAL"],
        authorization: {
          ref: "pauth_pending",
          method: "DEVICE_CODE",
          state: "PENDING",
          expiresAt: "2099-08-30T08:10:00Z",
        },
      });
      const response = deferred<ProviderAccount>();
      const store = useProvidersStore();
      store.accounts = [pending];
      api.startDeviceAuthorization.mockReturnValue(response.promise);
      api.pollDeviceAuthorization.mockReturnValue(response.promise);
      const result =
        operation === "start"
          ? store.startDevice(pending)
          : store.refreshAuthorization(pending);
      store.stopAllPolling();
      response.resolve({ ...pending, version: 2 });
      await result;
      await vi.advanceTimersByTimeAsync(12_000);
      expect(store.pollingRefs).toEqual([]);
      expect(
        api.startDeviceAuthorization.mock.calls.length +
          api.pollDeviceAuthorization.mock.calls.length,
      ).toBe(1);
    },
  );

  it("не отправляет параллельную мутацию одной учётной записи", async () => {
    const response = deferred<ProviderAccount>();
    const current = account();
    api.setProviderAccountEnabled.mockReturnValue(response.promise);
    const store = useProvidersStore();
    const first = store.setEnabled(current, false);
    await expect(store.setEnabled(current, false)).rejects.toThrow(
      "Provider account mutation is already in progress",
    );
    response.resolve({ ...current, enabled: false, version: 2 });
    await first;
    expect(api.setProviderAccountEnabled).toHaveBeenCalledOnce();
  });
});
