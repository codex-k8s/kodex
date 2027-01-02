import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { memoryStorage } from "@/test-utils/memory-storage";
import { createPinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  defineComponent,
  nextTick,
  ssrContextKey,
  type ComputedRef,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { createMemoryHistory, createRouter } from "vue-router";

import * as sdk from "@/shared/api/generated/openapi/sdk.gen";
import { usePlatformStore } from "@/features/platform/store";
import IntegrationsPage from "./IntegrationsPage.vue";
import { credentialPolicySupported } from "@/features/integrations/credential-policy";
import type {
  IntegrationConnection,
  IntegrationDefinition,
} from "@/shared/api/generated/openapi/types.gen";
import { selectProjectRef } from "@/shared/project-context";

vi.mock("@/shared/config/runtime", () => ({
  runtimeConfig: () => ({ requestTimeoutMs: 10000 }),
}));

const connection: IntegrationConnection = {
  ref: "int_fixture_connected",
  version: 6,
  name: "Подключение",
  definitionKey: "context7",
  definitionVersion: "1.0.0",
  definitionDigest: "a".repeat(64),
  state: "CONNECTED",
  credentialPolicy: "PROJECT_SHARED",
  credentialsConfigured: true,
  credentialsHint: "configured",
  capabilities: [],
  grants: [],
  nextActions: [],
  publicConfiguration: {},
};

type Platform = ReturnType<typeof usePlatformStore>;
interface State {
  connections: ComputedRef<IntegrationConnection[]>;
  connectionDefinitions: ComputedRef<Record<string, IntegrationDefinition>>;
  openEdit(connection: IntegrationConnection): Promise<void>;
  dialog: Ref<boolean>;
  connectionCursor: Ref<string>;
  integrationsLoaded: Ref<boolean>;
  grantCount: ComputedRef<number | undefined>;
  grantsLoading: ComputedRef<boolean>;
  connectionLoading: Ref<boolean>;
  grantConnection: ComputedRef<IntegrationConnection | undefined>;
  grantFilterConnection: ComputedRef<IntegrationConnection | undefined>;
  wizardConnectionLoading: Ref<boolean>;
  selectGrantConnection(ref: string): Promise<void>;
  selectGrantFilter(ref: string): Promise<void>;
  applyConnectionSnapshot(): boolean;
}
const disposers: (() => void)[] = [];
beforeEach(() => {
  vi.stubGlobal(
    "window",
    Object.assign(new EventTarget(), { sessionStorage: memoryStorage() }),
  );
  selectProjectRef(undefined);
});
afterEach(() => {
  for (const dispose of disposers.splice(0)) dispose();
  selectProjectRef(undefined);
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function snapshot(
  platform: Platform,
  items: IntegrationConnection[],
  scope?: string,
  nextPageToken = "",
  definitionCursor = "",
) {
  platform.applyPlatformSnapshot("INTEGRATION_CONNECTION", scope, {
    definitions: {
      definitions: [],
      coreReady: true,
      nextActions: [],
      page: { nextPageToken: definitionCursor },
    },
    connections: { connections: items, page: { nextPageToken } },
  });
}

async function mount(seed?: (platform: Platform) => void) {
  const pinia = createPinia();
  const platform = usePlatformStore(pinia);
  seed?.(platform);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/integrations", component: IntegrationsPage }],
  });
  await router.push("/integrations");
  await router.isReady();
  let state!: State;
  const source = IntegrationsPage as unknown as {
    setup(props: Record<string, never>, context: SetupContext): State;
  };
  const renderer = createNoopRenderer();
  const app = renderer.createApp(
    defineComponent({
      setup(_props, context) {
        state = source.setup({}, context);
        return () => null;
      },
    }),
  );
  app.use(pinia);
  app.use(router);
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      missingWarn: false,
      messages: { ru: {} },
    }),
  );
  app.provide(ssrContextKey, {});
  app.mount({});
  disposers.push(() => app.unmount());
  await nextTick();
  return { platform, state };
}

describe("Список организационных подключений из realtime", () => {
  it.each(["мастер", "фильтр"])(
    "сверяет строку вне первой страницы после обновления списка — %s",
    async (mode) => {
      const { state, platform } = await mount((p) =>
        snapshot(p, [connection], undefined, "page2"),
      );
      const selected: IntegrationConnection = {
        ...connection,
        ref: "int_beyond",
        nextActions: ["MANAGE_GRANTS"],
      };
      const read = vi.spyOn(sdk, "getIntegrationConnection").mockResolvedValue({
        data: selected,
        request: new Request(
          "https://kodex.test/api/v1/integration-connections/int_beyond",
        ),
        response: new Response(),
      });
      const target =
        mode === "мастер" ? state.grantConnection : state.grantFilterConnection;
      if (mode === "мастер") await state.selectGrantConnection(selected.ref);
      else await state.selectGrantFilter(selected.ref);
      expect(target.value).toEqual(selected);
      expect(Object.keys(platform.connections)).toEqual([connection.ref]);
      snapshot(platform, [{ ...connection, version: 7 }], undefined, "page2");
      await vi.waitFor(() => expect(read).toHaveBeenCalledTimes(2));
      expect(target.value).toEqual(selected);
      expect(state.connectionCursor.value).toBe("page2");
      expect(state.connections.value.map((v) => v.ref)).toEqual([
        connection.ref,
      ]);
      snapshot(
        platform,
        [{ ...selected, version: 8, nextActions: [] }],
        undefined,
        "page3",
      );
      await nextTick();
      expect(target.value?.nextActions).toEqual([]);
      snapshot(platform, []);
      await nextTick();
      expect(target.value).toBeUndefined();
      expect(read).toHaveBeenCalledTimes(2);
    },
  );
  it("после отказа повторного чтения не использует оставшиеся в списке старые права", async () => {
    const { state, platform } = await mount((p) =>
      snapshot(p, [connection], undefined, "page2"),
    );
    const selected: IntegrationConnection = {
      ...connection,
      ref: "int_outside",
      nextActions: ["MANAGE_GRANTS"],
    };
    const read = vi
      .spyOn(platform, "readConnection")
      .mockResolvedValueOnce(selected)
      .mockRejectedValueOnce(new Error("Access denied"));
    await state.selectGrantConnection(selected.ref);
    expect(state.grantConnection.value).toEqual(selected);
    snapshot(platform, [{ ...connection, version: 7 }], undefined, "page2");
    await vi.waitFor(() => expect(state.grantConnection.value).toBeUndefined());
    expect(read).toHaveBeenCalledTimes(2);
  });

  it("не принимает версию старше уже видимой в каталоге", async () => {
    const { state, platform } = await mount((p) => snapshot(p, [connection]));
    vi.spyOn(platform, "readConnection").mockResolvedValue({
      ...connection,
      version: connection.version - 1,
      nextActions: ["MANAGE_GRANTS"],
    });
    await state.selectGrantConnection(connection.ref);
    expect(state.grantConnection.value).toBeUndefined();
  });

  it.each(["смена", "отзыв", "выход", "ошибка", "проект"])(
    "отбрасывает запоздалый результат проверки подключения — %s",
    async (event) => {
      const { state, platform } = await mount((p) =>
        snapshot(p, [connection], undefined, "next"),
      );
      const current = { ...connection, ref: "int_later" };
      let resolve!: (value: IntegrationConnection) => void;
      const pending = new Promise<IntegrationConnection>((done) => {
        resolve = done;
      });
      const read = vi
        .spyOn(platform, "readConnection")
        .mockResolvedValueOnce(current)
        .mockReturnValueOnce(pending)
        .mockResolvedValue(connection);
      await state.selectGrantConnection(current.ref);
      snapshot(platform, [connection], undefined, "next2");
      await nextTick();
      expect(state.wizardConnectionLoading.value).toBe(true);
      if (event === "проект") selectProjectRef("prj_other");
      if (event === "смена") await state.selectGrantConnection(connection.ref);
      if (event === "отзыв") platform.applyRealtimeAvailability([], undefined);
      if (event === "выход") platform.clearOwnerState();
      resolve(event === "ошибка" ? connection : current);
      await vi.waitFor(() =>
        expect(state.wizardConnectionLoading.value).toBe(false),
      );
      expect(state.grantConnection.value?.ref).toBe(
        event === "смена" ? connection.ref : undefined,
      );
      expect(read).toHaveBeenCalledTimes(event === "смена" ? 3 : 2);
    },
  );

  it.each(["снимок", "отзыв", "выход"])(
    "однократное чтение при задержке, очистка списка после события %s",
    async (event) => {
      vi.useFakeTimers();
      const read = vi
        .spyOn(sdk, "listIntegrationConnections")
        .mockResolvedValue({
          data: { items: [connection], nextPageToken: "" },
          response: new Response(),
          request: new Request(
            "https://kodex.test/api/v1/integration-connections",
          ),
        });
      const { state, platform } = await mount();
      expect(read).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(5000);
      expect(read).toHaveBeenCalledTimes(1);
      expect(state.connections.value).toEqual([connection]);
      expect(state.grantsLoading.value).toBe(false);
      if (event === "отзыв") platform.applyRealtimeAvailability([], undefined);
      if (event === "выход") platform.clearOwnerState();
      if (event === "снимок") snapshot(platform, []);
      await vi.advanceTimersByTimeAsync(30000);
      expect(state.connections.value).toEqual([]);
      expect(read).toHaveBeenCalledTimes(1);
    },
  );

  it.each(["отзыв", "выход", "снимок"])(
    "не запускает отложенное чтение после события %s",
    async (event) => {
      vi.useFakeTimers();
      const read = vi.spyOn(sdk, "listIntegrationConnections");
      const { state, platform } = await mount();
      if (event === "отзыв") platform.applyRealtimeAvailability([], undefined);
      if (event === "выход") platform.clearOwnerState();
      if (event === "снимок") snapshot(platform, []);
      await vi.advanceTimersByTimeAsync(5000);
      expect(read).not.toHaveBeenCalled();
      expect(state.connections.value).toEqual([]);
    },
  );

  it("отличает ожидание первого снимка от пустого списка разрешений", async () => {
    const { state, platform } = await mount();
    expect(state.grantsLoading.value).toBe(true);
    expect(state.grantCount.value).toBeUndefined();
    snapshot(platform, []);
    await nextTick();
    expect(state.grantsLoading.value).toBe(false);
    expect(state.grantCount.value).toBe(0);
    state.connectionLoading.value = true;
    expect(state.grantsLoading.value).toBe(true);
    expect(state.grantCount.value).toBeUndefined();
  });

  it("показывает уже полученный глобальный снимок при открытии страницы", async () => {
    const { state } = await mount((platform) =>
      snapshot(platform, [connection]),
    );
    expect(state.connections.value).toEqual([connection]);
    expect(state.integrationsLoaded.value).toBe(true);
  });

  it("использует текущую точную subscription scope, не только all-projects marker", async () => {
    selectProjectRef("prj_current_fixture");
    const { state } = await mount((platform) =>
      snapshot(platform, [connection], "prj_current_fixture"),
    );
    expect(state.connections.value).toEqual([connection]);
  });

  it("получает поздний снимок, даже когда store уже содержал тот же ref/version", async () => {
    const { platform, state } = await mount((value) => {
      value.connections[connection.ref] = connection;
    });
    expect(state.connections.value).toEqual([]);
    snapshot(platform, [connection]);
    await nextTick();
    expect(state.connections.value).toEqual([connection]);
  });

  it("различает отсутствующий и авторитетный пустой снимок и обновляет cursor при rejoin", async () => {
    const { platform, state } = await mount();
    expect(state.integrationsLoaded.value).toBe(false);
    snapshot(platform, []);
    await nextTick();
    expect(state.integrationsLoaded.value).toBe(true);
    snapshot(platform, [connection], undefined, "cursor_first");
    await nextTick();
    expect(state.connectionCursor.value).toBe("cursor_first");
    snapshot(platform, [connection], undefined, "cursor_rejoined");
    await nextTick();
    expect(state.connectionCursor.value).toBe("cursor_rejoined");
  });

  it("удаляет показанные строки после authoritative availability revoke без polling", async () => {
    const { platform, state } = await mount((value) =>
      snapshot(value, [connection]),
    );
    platform.applyRealtimeAvailability([], undefined);
    await nextTick();
    expect(state.connections.value).toEqual([]);
    expect(state.connectionCursor.value).toBe("");
    expect(state.integrationsLoaded.value).toBe(false);
  });

  it("не принимает снимок чужого project scope", async () => {
    const { platform, state } = await mount((value) =>
      snapshot(value, [connection]),
    );
    expect(() =>
      snapshot(
        platform,
        [{ ...connection, ref: "int_foreign_fixture" }],
        "prj_foreign_fixture",
      ),
    ).toThrow();
    await nextTick();
    expect(state.connections.value).toEqual([connection]);
  });

  it("не переносит подключения прежнего owner lifetime после reset и нового snapshot", async () => {
    const { platform, state } = await mount((value) =>
      snapshot(value, [connection]),
    );
    platform.clearOwnerState();
    await nextTick();
    expect(state.connections.value).toEqual([]);
    expect(state.integrationsLoaded.value).toBe(false);
    const next = { ...connection, ref: "int_next_owner_fixture" };
    snapshot(platform, [next]);
    await nextTick();
    expect(state.connections.value).toEqual([next]);
    expect(
      state.connections.value.some((item) => item.ref === connection.ref),
    ).toBe(false);
  });
});

const connectedPackage: IntegrationDefinition = {
  key: "jira-server-dc",
  name: "Jira",
  nextActions: [],
  description: "Тест",
  category: "work-management",
  version: 1,
  builtIn: true,
  available: true,
  capabilities: [],
  configurationFields: [],
  schemaVersion: "1",
  definitionVersion: connection.definitionVersion,
  origin: "SHIPPED",
  digest: connection.definitionDigest,
  adapter: "JIRA",
  adapterOwner: "integration-gateway",
  executionRoute: "MANAGED_MCP",
  adapterReadiness: "READY",
  credentialSecretKey: "token",
  connectionCount: 1,
  healthyConnectionCount: 0,
};
function packageResponse(items: IntegrationDefinition[], nextPageToken = "") {
  return {
    data: { items, coreReady: true, nextActions: [], nextPageToken },
    error: undefined,
    response: new Response(),
    request: new Request("https://kodex.test/api/v1/integration-definitions"),
  };
}
describe("Пакет подключения за пределами первой страницы", () => {
  it.each([
    ["jira-server-dc", "JIRA"],
    ["gitlab", "GITLAB"],
    ["confluence-server-dc", "CONFLUENCE"],
  ] as const)(
    "догружает %s для правки и режима ключа, не расширяя права",
    async (key, adapter) => {
      vi.useFakeTimers();
      const item: IntegrationConnection = {
        ...connection,
        definitionKey: key,
        state: "DISABLED",
        nextActions: ["EDIT"],
      };
      const read = vi
        .spyOn(sdk, "listIntegrationDefinitions")
        .mockResolvedValueOnce(
          packageResponse([{ ...connectedPackage, key: "other" }], "next"),
        )
        .mockResolvedValueOnce(
          packageResponse([{ ...connectedPackage, key, adapter }]),
        );
      const { state, platform } = await mount((value) =>
        snapshot(value, [item], undefined, "", "catalog"),
      );
      await vi.advanceTimersByTimeAsync(1);
      expect(read).toHaveBeenCalledTimes(2);
      expect(platform.definitions[key]).toBeUndefined();
      expect(platform.integrationDefinitionNextPageToken).toBe("catalog");
      const definition = state.connectionDefinitions.value[key];
      expect(credentialPolicySupported(item, definition)).toBe(true);
      expect(
        credentialPolicySupported(
          { ...item, definitionDigest: "b".repeat(64) },
          definition,
        ),
      ).toBe(false);
      expect(
        credentialPolicySupported({ ...item, nextActions: [] }, definition),
      ).toBe(false);
      const fresh = vi
        .spyOn(platform, "readConnection")
        .mockResolvedValueOnce({ ...item, nextActions: [] })
        .mockResolvedValueOnce(item);
      await state.openEdit(item);
      expect(state.dialog.value).toBe(false);
      await state.openEdit(item);
      expect(state.dialog.value).toBe(true);
      expect(fresh).toHaveBeenCalledTimes(2);
      snapshot(platform, [item]);
      await nextTick();
      expect(state.connectionDefinitions.value[key]).toBeUndefined();
    },
  );

  it.each(["отзыв", "смена проекта", "новый снимок", "выход"])(
    "не принимает позднюю догрузку после события %s",
    async (event) => {
      vi.useFakeTimers();
      type Page = ReturnType<typeof packageResponse>;
      let resolve!: (value: Page) => void;
      const pending = new Promise<Page>((done) => {
        resolve = done;
      });
      vi.spyOn(sdk, "listIntegrationDefinitions").mockReturnValueOnce(pending);
      const item = { ...connection, definitionKey: connectedPackage.key };
      const { platform, state } = await mount((value) =>
        snapshot(value, [item], undefined, "", "catalog"),
      );
      if (event === "отзыв") platform.applyRealtimeAvailability([], undefined);
      if (event === "новый снимок") snapshot(platform, []);
      if (event === "выход") platform.clearOwnerState();
      if (event === "смена проекта") selectProjectRef("prj_other");
      resolve(packageResponse([connectedPackage]));
      await vi.advanceTimersByTimeAsync(1);
      expect(
        state.connectionDefinitions.value[connectedPackage.key],
      ).toBeUndefined();
    },
  );
});
