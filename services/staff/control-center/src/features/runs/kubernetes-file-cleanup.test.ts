import { computed, effectScope, ref, type EffectScope } from "vue";
import { afterEach, expect, it, vi } from "vitest";
import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import { cleanupFixture } from "@/shared/lib/kubernetes-file-input.test-support";
import {
  confirmationState,
  requestConfirmation,
  resolveConfirmation,
} from "@/shared/ui/confirmation";
import { useKubernetesFileCleanup } from "./kubernetes-file-cleanup";
let scope: EffectScope | undefined;
afterEach(() => {
  scope?.stop();
  resetOwnerRequests();
});
function harness(repairAvailable = true) {
  const context = ref({
    invocationRef: "inv_synthetic",
    sourceRef: "kfs_synthetic",
    runRef: "run_synthetic",
    nodeRef: "nod_synthetic",
    active: false,
  });
  const readback = cleanupFixture();
  if (!repairAvailable)
    Reflect.deleteProperty(readback.cleanupView, "repairAvailable");
  const port = {
    readKubernetesFileCleanup: vi.fn().mockResolvedValue(readback),
    repairKubernetesFileCleanup: vi.fn(),
  };
  scope = effectScope();
  const model = scope.run(() =>
    useKubernetesFileCleanup(
      computed(() => context.value),
      port,
    ),
  );
  if (!model) throw Error("Synthetic FILE cleanup scope missing");
  return { model, context, readback, port };
}
it("the legacy readback preserves cleanup status and never enables a repair POST", async () => {
  const h = harness(false);
  await vi.waitFor(() => expect(h.model.current.value).toEqual(h.readback));
  expect(h.model.canRepair.value).toBe(false);
  await h.model.repair(() => Promise.resolve(true));
  expect(h.port.repairKubernetesFileCleanup).not.toHaveBeenCalled();
});
it("lost repair ACK causes one original-key GET and blocks a second POST without receipt", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.canRepair.value).toBe(true));
  h.port.repairKubernetesFileCleanup.mockRejectedValue(new Error("Lost ACK"));
  await h.model.repair(() => Promise.resolve(true));
  expect(h.port.repairKubernetesFileCleanup).toHaveBeenCalledTimes(1);
  const key: unknown = h.port.repairKubernetesFileCleanup.mock.calls[0]?.[3];
  expect(key).toBeTruthy();
  expect(h.port.readKubernetesFileCleanup).toHaveBeenLastCalledWith(
    "inv_synthetic",
    "kfs_synthetic",
    expect.any(AbortSignal),
    key,
  );
  expect(h.model.uncertain.value).toBe(true);
  expect(h.model.canRepair.value).toBe(false);
  await h.model.repair(() => Promise.resolve(true));
  expect(h.port.repairKubernetesFileCleanup).toHaveBeenCalledTimes(1);
});
it("failed readback hides cached counters and explicit fresh GET recovers without POST", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.current.value).toBeDefined());
  h.port.readKubernetesFileCleanup.mockRejectedValueOnce(
    new Error("Forbidden"),
  );
  await h.model.refresh();
  expect(h.model.current.value).toBeUndefined();
  expect(h.model.canRepair.value).toBe(false);
  await h.model.refresh();
  expect(h.model.canRepair.value).toBe(true);
  expect(h.port.repairKubernetesFileCleanup).not.toHaveBeenCalled();
});
it("context change discards a late cleanup mutation and owner invalidation clears counters", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.canRepair.value).toBe(true));
  let release: (v: unknown) => void = () => {};
  h.port.repairKubernetesFileCleanup.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        release = resolve;
      }),
  );
  const pending = h.model.repair(() => Promise.resolve(true));
  await vi.waitFor(() =>
    expect(h.port.repairKubernetesFileCleanup).toHaveBeenCalledTimes(1),
  );
  h.port.readKubernetesFileCleanup.mockRejectedValue(new Error("Not found"));
  h.context.value.sourceRef = "kfs_foreign00";
  await Promise.resolve();
  release(h.readback);
  await pending;
  expect(h.model.current.value).toBeUndefined();
  resetOwnerRequests();
  expect(h.model.inactive.value).toBe(true);
  expect(h.model.canRepair.value).toBe(false);
});

it("до подтверждения не записывает и закрывает диалог при смене цели", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.canRepair.value).toBe(true));
  await h.model.repair(() => Promise.resolve(false));
  expect(h.model.canRepair.value).toBe(true);
  const pending = h.model.repair((view, signal) =>
    requestConfirmation(view.sourceRef, signal),
  );
  expect(confirmationState.open).toBe(true);
  expect(h.model.canRepair.value).toBe(false);
  h.context.value.sourceRef = "kfs_foreign00";
  expect(confirmationState.open).toBe(false);
  resolveConfirmation(true);
  await pending;
  expect(h.port.repairKubernetesFileCleanup).not.toHaveBeenCalled();
});

it("при потере ответа сверяет принятие очистки по исходному ключу без повтора", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.canRepair.value).toBe(true));
  const result = cleanupFixture(true);
  h.port.repairKubernetesFileCleanup.mockRejectedValueOnce(
    new Error("Lost ACK"),
  );
  h.port.readKubernetesFileCleanup.mockResolvedValueOnce(result);
  await h.model.repair((view) => Promise.resolve(view.cleanup.version === 3));
  expect(h.port.repairKubernetesFileCleanup).toHaveBeenCalledTimes(1);
  const key: unknown = h.port.repairKubernetesFileCleanup.mock.calls[0]?.[3];
  expect(key).toBeTruthy();
  expect(h.port.readKubernetesFileCleanup).toHaveBeenLastCalledWith(
    h.context.value.invocationRef,
    h.context.value.sourceRef,
    expect.any(AbortSignal),
    key,
  );
  expect(h.model.current.value).toEqual(result);
  if (process.env.KODEX_TEST_FILE_PAIR === "1")
    console.log("FILE_CLEANUP", JSON.stringify(h.model.current.value));
  expect(h.model.uncertain.value).toBe(false);
  expect(h.model.canRepair.value).toBe(false);
});

it("после потери ответа сохраняет ключ при перерисовке, повторном открытии и до получения квитанции", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.canRepair.value).toBe(true));
  h.port.repairKubernetesFileCleanup.mockRejectedValue(new Error("Lost ACK"));
  await h.model.repair(() => Promise.resolve(true));
  const key: unknown = h.port.repairKubernetesFileCleanup.mock.calls[0]?.[3];
  h.context.value = { ...h.context.value, active: true };
  await vi.waitFor(() => expect(h.model.busy.value).toBe(false));
  expect(h.model.uncertain.value).toBe(true);
  expect(h.port.readKubernetesFileCleanup).toHaveBeenCalledTimes(2);
  scope?.stop();
  const reopened = harness();
  await vi.waitFor(() => expect(reopened.model.current.value).toBeDefined());
  expect(reopened.port.readKubernetesFileCleanup).toHaveBeenCalledWith(
    "inv_synthetic",
    "kfs_synthetic",
    expect.any(AbortSignal),
    key,
  );
  expect(reopened.model.canRepair.value).toBe(false);
  await reopened.model.repair(() => Promise.resolve(true));
  expect(reopened.port.repairKubernetesFileCleanup).not.toHaveBeenCalled();
  reopened.port.readKubernetesFileCleanup.mockResolvedValueOnce(
    cleanupFixture(true),
  );
  await reopened.model.refresh();
  expect(reopened.model.uncertain.value).toBe(false);
  scope?.stop();
  const verified = harness();
  await vi.waitFor(() => expect(verified.model.current.value).toBeDefined());
  expect(verified.port.readKubernetesFileCleanup.mock.calls[0]?.[3]).toBe("");
});

it("смена пользователя исключает перенос ключа неподтверждённой операции", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.canRepair.value).toBe(true));
  h.port.repairKubernetesFileCleanup.mockRejectedValue(new Error("Lost ACK"));
  await h.model.repair(() => Promise.resolve(true));
  expect(h.model.uncertain.value).toBe(true);
  resetOwnerRequests();
  expect(h.model.inactive.value).toBe(true);
  scope?.stop();
  const next = harness();
  await vi.waitFor(() => expect(next.model.canRepair.value).toBe(true));
  expect(next.port.readKubernetesFileCleanup.mock.calls[0]?.[3]).toBe("");
});
