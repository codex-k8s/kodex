import { effectScope, ref, nextTick, type EffectScope } from "vue";
import { usePersonalConnectionDisplay } from "./personal-connection-display";
import { afterEach, describe, expect, it, vi } from "vitest";
import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import type {
  PersonalIntegrationConnection,
  PersonalIntegrationCredential,
} from "@/shared/api/generated/openapi/types.gen";
import {
  personalConnectionAllows,
  usePersonalConnections,
  type PersonalConnectionsAPI,
} from "./personal-connections";

const connection: PersonalIntegrationConnection = {
  credentialDelivery: { kind: "TOKEN" },
  connectionRef: "int_fixture01",
  connectionVersion: 7,
  name: "Личный GitLab",
  definitionKey: "gitlab",
  policy: "INITIATOR_REQUIRED",
  available: true,
  enabled: true,
};
const credential: PersonalIntegrationCredential = {
  credentialDelivery: { kind: "TOKEN" },
  bindingGeneration: 2,
  connectionRef: connection.connectionRef,
  connectionVersion: 7,
  bindingRef: "ipc_fixture01",
  version: 3,
  policy: "INITIATOR_REQUIRED",
  state: "CHECK_REQUIRED",
  credentialConfigured: true,
  verifiedCapabilityKeys: [],
  deniedCapabilityKeys: [],
};
function required<T>(value: T | undefined): T {
  if (value === undefined) throw new Error("Fixture value is absent");
  return value;
}
const scopes: EffectScope[] = [];
function fixture(entries: PersonalIntegrationConnection[] = [connection]) {
  const port = {
    loadPersonalConnections: vi
      .fn<PersonalConnectionsAPI["loadPersonalConnections"]>()
      .mockResolvedValue({
        items: structuredClone(entries),
        nextPageToken: "",
      }),
    createPersonalConnection: vi
      .fn<PersonalConnectionsAPI["createPersonalConnection"]>()
      .mockResolvedValue({
        ...credential,
        version: 1,
        state: "NOT_CONFIGURED",
        credentialConfigured: false,
      }),
    savePersonalConnection: vi
      .fn<PersonalConnectionsAPI["savePersonalConnection"]>()
      .mockResolvedValue(credential),
    readPersonalCheck: vi.fn<PersonalConnectionsAPI["readPersonalCheck"]>(),
    testPersonalConnection: vi
      .fn<PersonalConnectionsAPI["testPersonalConnection"]>()
      .mockResolvedValue({ ...credential, version: 4, state: "CHECKING" }),
    revokePersonalConnection: vi
      .fn<PersonalConnectionsAPI["revokePersonalConnection"]>()
      .mockResolvedValue({
        ...credential,
        version: 4,
        state: "REVOKED",
        credentialConfigured: false,
      }),
  };
  const scope = effectScope();
  scopes.push(scope);
  const model = scope.run(() => usePersonalConnections(port));
  if (!model) throw new Error("Fixture scope is inactive");
  return { port, scope, model };
}
afterEach(() => {
  for (const scope of scopes.splice(0)) scope.stop();
  resetOwnerRequests();
});

describe("личные подключения: жизненный цикл UI", () => {
  it("связывает неподтверждённый результат только с проверенной версией и снимает при повторе", async () => {
    const { model, port } = fixture([{ ...connection, credential }]);
    await model.load();
    expect(model.unconfirmedChecks.value.size).toBe(0);
    await model.execute(connection.connectionRef, "TEST");
    const result = { ...credential, version: 5 };
    port.readPersonalCheck.mockResolvedValueOnce(result);
    await model.refreshCheck(connection.connectionRef);
    expect([...model.unconfirmedChecks.value]).toEqual([
      connection.connectionRef,
    ]);
    expect(model.success.value).toBeUndefined();
    port.loadPersonalConnections.mockResolvedValueOnce({
      items: [{ ...connection, credential: result }],
      nextPageToken: "",
    });
    await model.load();
    expect(model.unconfirmedChecks.value.size).toBe(1);
    expect(port.testPersonalConnection).toHaveBeenCalledOnce();
    port.testPersonalConnection.mockResolvedValueOnce({
      ...result,
      version: 6,
      state: "CHECKING",
    });
    await model.execute(connection.connectionRef, "TEST");
    expect(model.unconfirmedChecks.value.size).toBe(0);
    port.readPersonalCheck.mockResolvedValueOnce({
      ...result,
      version: 7,
      state: "INVALID",
    });
    await model.refreshCheck(connection.connectionRef);
    expect(model.unconfirmedChecks.value.size).toBe(0);
  });

  it.each([
    { bindingGeneration: 3 },
    { bindingRef: "ipc_other_01" },
    { connectionVersion: 8 },
    { version: 6 },
  ])(
    "не переносит неудачу на другую привязку или версию %o",
    async (change) => {
      const { model, port } = fixture([{ ...connection, credential }]);
      await model.load();
      await model.execute(connection.connectionRef, "TEST");
      port.loadPersonalConnections.mockResolvedValueOnce({
        items: [
          {
            ...connection,
            credential: { ...credential, version: 5, ...change },
          },
        ],
        nextPageToken: "",
      });
      await model.load();
      expect(model.unconfirmedChecks.value.size).toBe(0);
    },
  );

  it("обновляет одну проверку, сохраняя загруженные страницы без повтора записи", async () => {
    const second = { ...connection, connectionRef: "int_second01" };
    const { model, port } = fixture([second, { ...connection, credential }]);
    await model.load();
    await model.execute(connection.connectionRef, "TEST");
    const ready = {
      ...credential,
      state: "READY",
      version: 5,
      verifiedCapabilityKeys: ["gitlab.project.list"],
    } as const;
    port.readPersonalCheck.mockResolvedValueOnce({
      ...ready,
      verifiedCapabilityKeys: [...ready.verifiedCapabilityKeys],
    });
    await model.refreshCheck(connection.connectionRef);
    await model.refreshCheck(connection.connectionRef);
    expect(port.testPersonalConnection).toHaveBeenCalledOnce();
    expect(port.readPersonalCheck).toHaveBeenCalledOnce();
    expect(port.loadPersonalConnections).toHaveBeenCalledOnce();
    expect(model.items.value).toEqual([
      second,
      { ...connection, credential: ready },
    ]);
    expect(model.success.value).toBeUndefined();
  });

  it("не возвращает личное подключение в интерфейс при смене пользователя во время проверки", async () => {
    const { model, port } = fixture([
      { ...connection, credential: { ...credential, state: "CHECKING" } },
    ]);
    await model.load();
    port.readPersonalCheck.mockResolvedValueOnce(credential);
    const pending = model.refreshCheck(connection.connectionRef);
    resetOwnerRequests();
    await pending;
    expect(model.items.value).toHaveLength(0);
    expect(port.readPersonalCheck.mock.calls[0]?.[2].aborted).toBe(true);
  });

  it("сохраняет UNKNOWN у старого receipt и требует readback до следующего setup/test", async () => {
    const retained = { ...credential, version: 4 };
    delete retained.credentialDelivery;
    delete retained.bindingGeneration;
    const before = JSON.stringify(retained);
    const { port, model } = fixture([{ ...connection, credential }]);
    port.savePersonalConnection.mockResolvedValueOnce(retained);
    await model.load();
    model.edit(required(model.items.value[0]));
    model.credentialValue.value = "synthetic-private-key";
    await model.execute(connection.connectionRef, "SAVE");
    expect(port.savePersonalConnection).toHaveBeenCalledOnce();
    expect(model.requiresRefresh.value).toBe(true);
    expect(model.success.value).toBeUndefined();
    expect(model.credentialValue.value).toBe("");
    const current = required(model.items.value[0]);
    expect(current.credential?.credentialDelivery).toBeUndefined();
    expect(personalConnectionAllows(current, "SAVE")).toBe(false);
    expect(personalConnectionAllows(current, "TEST")).toBe(false);
    expect(personalConnectionAllows(current, "REVOKE")).toBe(true);
    await model.execute(connection.connectionRef, "SAVE");
    expect(port.savePersonalConnection).toHaveBeenCalledOnce();
    expect(JSON.stringify(retained)).toBe(before);
  });

  it("не отправляет plaintext после Create receipt с неизвестным kind", async () => {
    const unknown = {
      ...credential,
      version: 1,
      state: "NOT_CONFIGURED" as const,
      credentialConfigured: false,
    };
    delete unknown.credentialDelivery;
    delete unknown.bindingGeneration;
    const { port, model } = fixture();
    port.createPersonalConnection.mockResolvedValueOnce(unknown);
    await model.load();
    model.edit(required(model.items.value[0]));
    model.credentialValue.value = "synthetic-private-key";
    await model.execute(connection.connectionRef, "SAVE");
    expect(port.createPersonalConnection).toHaveBeenCalledOnce();
    expect(port.savePersonalConnection).not.toHaveBeenCalled();
    expect(model.requiresRefresh.value).toBe(true);
    expect(model.credentialValue.value).toBe("");
  });

  it("не выбирает generic TOKEN setup для broker identity или отсутствующих metadata", () => {
    const missing = { ...connection };
    delete missing.credentialDelivery;
    expect(personalConnectionAllows(missing, "SAVE")).toBe(false);
    const delivery = {
      kind: "BROKER_IDENTITY",
      brokerPurpose: "KUBERNETES_TARGET",
    } as const;
    const broker = {
      ...connection,
      credentialDelivery: delivery,
      credential: {
        ...credential,
        credentialDelivery: delivery,
        brokerIdentity: { ref: "bir_fixture01", revision: 1 },
      },
    };
    expect(personalConnectionAllows(broker, "SAVE")).toBe(false);
    expect(personalConnectionAllows(broker, "TEST")).toBe(true);
    expect(personalConnectionAllows(broker, "REVOKE")).toBe(true);
  });

  it("создаёт собственную metadata, сохраняет ключ один раз и очищает поле до ответа", async () => {
    const { port, model } = fixture();
    await model.load();
    model.edit(required(model.items.value[0]));
    model.credentialValue.value = "synthetic-private-key";
    const pending = model.execute(connection.connectionRef, "SAVE");
    expect(model.credentialValue.value).toBe("");
    expect(model.editingRef.value).toBe("");
    await pending;
    expect(port.createPersonalConnection).toHaveBeenCalledOnce();
    expect(port.savePersonalConnection).toHaveBeenCalledOnce();
    expect(port.savePersonalConnection.mock.calls[0]?.slice(0, 3)).toEqual([
      connection,
      {
        ...credential,
        version: 1,
        state: "NOT_CONFIGURED",
        credentialConfigured: false,
      },
      "synthetic-private-key",
    ]);
    expect(JSON.stringify(model.items.value)).not.toContain(
      "synthetic-private-key",
    );
    expect(model.success.value).toBe("SAVE");
  });
  it("после потерянного ответа не повторяет write и требует readback", async () => {
    const { port, model } = fixture([{ ...connection, credential }]);
    await model.load();
    model.edit(required(model.items.value[0]));
    model.credentialValue.value = "synthetic-private-key";
    port.savePersonalConnection.mockRejectedValueOnce(
      new Error("lost response"),
    );
    await model.execute(connection.connectionRef, "SAVE");
    expect(model.requiresRefresh.value).toBe(true);
    expect(model.credentialValue.value).toBe("");
    await model.execute(connection.connectionRef, "TEST");
    expect(port.testPersonalConnection).not.toHaveBeenCalled();
    expect(port.savePersonalConnection).toHaveBeenCalledOnce();
    await model.load();
    expect(model.requiresRefresh.value).toBe(false);
  });
  it("не разрешает вторую проверку CHECKING и сохраняет отзыв при отключённом adapter", async () => {
    const { port, model } = fixture([{ ...connection, credential }]);
    await model.load();
    await model.execute(connection.connectionRef, "TEST");
    await model.execute(connection.connectionRef, "TEST");
    expect(port.testPersonalConnection).toHaveBeenCalledOnce();
    const disabled = {
      ...required(model.items.value[0]),
      available: false,
      policy: "PROJECT_SHARED" as const,
    };
    model.items.value = [disabled];
    expect(personalConnectionAllows(disabled, "SAVE")).toBe(false);
    expect(personalConnectionAllows(disabled, "TEST")).toBe(false);
    await model.execute(connection.connectionRef, "REVOKE");
    expect(port.revokePersonalConnection).toHaveBeenCalledOnce();
    expect(model.items.value[0]?.credential?.state).toBe("REVOKED");
  });
  it("очищает поле при отмене, смене подключения и остановке scope", async () => {
    const second = { ...connection, connectionRef: "int_fixture02" };
    const { model, scope } = fixture([connection, second]);
    await model.load();
    model.edit(required(model.items.value[0]));
    model.credentialValue.value = "synthetic-private-key";
    model.edit(required(model.items.value[1]));
    expect(model.credentialValue.value).toBe("");
    model.credentialValue.value = "another-synthetic-key";
    model.closeEditor();
    expect(model.credentialValue.value).toBe("");
    model.edit(required(model.items.value[0]));
    model.credentialValue.value = "final-synthetic-key";
    scope.stop();
    expect(model.items.value).toEqual([]);
    expect(model.credentialValue.value).toBe("");
  });
  it("отклоняет устаревший ответ чтения после смены owner и не изменяет новую сессию", async () => {
    const old = fixture();
    let resolve!: (page: {
      items: PersonalIntegrationConnection[];
      nextPageToken: string;
    }) => void;
    old.port.loadPersonalConnections.mockReturnValueOnce(
      new Promise((done) => {
        resolve = done;
      }),
    );
    const pending = old.model.load();
    resetOwnerRequests();
    const fresh = fixture([{ ...connection, name: "Новая сессия" }]);
    await fresh.model.load();
    resolve({ items: [connection], nextPageToken: "" });
    await pending;
    expect(old.model.items.value).toEqual([]);
    expect(old.model.unavailable.value).toBe(true);
    expect(fresh.model.items.value[0]?.name).toBe("Новая сессия");
  });
  it("после pagehide не применяет старый ACK и возобновляет только чтение", async () => {
    const { port, model } = fixture([{ ...connection, credential }]);
    await model.load();
    let resolve!: (value: PersonalIntegrationCredential) => void;
    port.testPersonalConnection.mockReturnValueOnce(
      new Promise((done) => {
        resolve = done;
      }),
    );
    const pending = model.execute(connection.connectionRef, "TEST");
    model.suspend();
    resolve({ ...credential, version: 4, state: "CHECKING" });
    await pending;
    expect(model.requiresRefresh.value).toBe(true);
    expect(model.items.value[0]?.credential?.version).toBe(3);
    expect(model.success.value).toBeUndefined();
    await model.load();
    expect(model.requiresRefresh.value).toBe(false);
  });
  it("проверяет UTF-8 лимит и не создаёт пустую привязку при неверном ключе", async () => {
    const { port, model } = fixture();
    await model.load();
    model.edit(required(model.items.value[0]));
    model.credentialValue.value = "я".repeat(8193);
    await model.execute(connection.connectionRef, "SAVE");
    expect(port.createPersonalConnection).not.toHaveBeenCalled();
  });
  it("не принимает повторяющиеся строки и зацикленный cursor", async () => {
    const { port, model } = fixture();
    port.loadPersonalConnections.mockResolvedValueOnce({
      items: [connection],
      nextPageToken: "page2",
    });
    await model.load();
    port.loadPersonalConnections.mockResolvedValueOnce({
      items: [{ ...connection, connectionRef: "int_fixture02" }],
      nextPageToken: "page2",
    });
    await model.load(true);
    expect(model.problem.value).toBeDefined();
    expect(model.items.value).toHaveLength(1);
    port.loadPersonalConnections.mockResolvedValueOnce({
      items: [connection, connection],
      nextPageToken: "",
    });
    await model.load();
    expect(model.problem.value).toBeDefined();
    expect(model.items.value).toHaveLength(1);
  });
});

describe("Личные подключения и срок подтверждения", () => {
  it("пересчитывает ближайший срок, сохраняет источник и освобождает таймер при закрытии", async () => {
    vi.useFakeTimers();
    const scope = effectScope();
    try {
      const delivery = {
        kind: "BROKER_IDENTITY",
        brokerPurpose: "SSH_TARGET",
      } as const;
      const ready = { ...credential, state: "READY" as const };
      const list = ref<PersonalIntegrationConnection[]>([
        {
          ...connection,
          credential: {
            ...ready,
            verifiedCapabilityKeys: ["gitlab.identity.read"],
            expiresAt: new Date(Date.now() + 1000).toISOString(),
          },
        },
        {
          ...connection,
          definitionKey: "ssh-managed",
          credentialDelivery: delivery,
          credential: {
            ...ready,
            credentialDelivery: delivery,
            verifiedCapabilityKeys: ["ssh.target.inspect"],
            expiresAt: new Date(Date.now() + 2000).toISOString(),
          },
        },
      ]);
      const view = required(
        scope.run(() => usePersonalConnectionDisplay(() => list.value)),
      );
      expect(vi.getTimerCount()).toBe(1);
      vi.advanceTimersByTime(1000);
      expect(view.value.map((item) => item.credential?.state)).toEqual([
        "EXPIRED",
        "READY",
      ]);
      expect(personalConnectionAllows(required(view.value[0]), "TEST")).toBe(
        false,
      );
      expect(list.value[0]?.credential?.verifiedCapabilityKeys).toEqual([
        "gitlab.identity.read",
      ]);
      expect(vi.getTimerCount()).toBe(1);
      vi.advanceTimersByTime(1000);
      expect(view.value[1]?.credential?.state).toBe("CHECK_REQUIRED");
      expect(vi.getTimerCount()).toBe(0);
      const refreshed = required(list.value[1]?.credential);
      refreshed.expiresAt = new Date(Date.now() + 300000).toISOString();
      await nextTick();
      expect(view.value[1]?.credential?.state).toBe("READY");
      expect(vi.getTimerCount()).toBe(1);
      scope.stop();
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      scope.stop();
      vi.useRealTimers();
    }
  });
  it("проверяет повторно истекшее подтверждение SSH только при согласованном способе доставки", () => {
    const delivery = {
      kind: "BROKER_IDENTITY",
      brokerPurpose: "SSH_TARGET",
    } as const;
    const expired = {
      ...connection,
      definitionKey: "ssh-execute",
      credentialDelivery: delivery,
      credential: {
        ...credential,
        credentialDelivery: delivery,
        state: "EXPIRED" as const,
      },
    };
    expect(personalConnectionAllows(expired, "TEST")).toBe(true);
    expect(
      personalConnectionAllows(
        { ...expired, credentialDelivery: { kind: "TOKEN" } },
        "TEST",
      ),
    ).toBe(false);
    expect(
      personalConnectionAllows({ ...expired, enabled: false }, "TEST"),
    ).toBe(false);
    expect(
      personalConnectionAllows(
        { ...expired, credential: { ...expired.credential, state: "REVOKED" } },
        "TEST",
      ),
    ).toBe(false);
  });
});
