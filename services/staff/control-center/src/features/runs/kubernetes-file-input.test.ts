import { computed, effectScope, ref, type EffectScope } from "vue";
import { afterEach, expect, it, vi } from "vitest";
import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import { AppProblem } from "@/shared/api/problem";
import { fileInputFixture } from "@/shared/lib/kubernetes-file-input.test-support";
import { useKubernetesFileInputs } from "./kubernetes-file-input";
let scope: EffectScope | undefined;
afterEach(() => {
  scope?.stop();
  resetOwnerRequests();
  vi.useRealTimers();
});
function harness() {
  const value = fileInputFixture(),
    context = ref({
      invocationRef: value.invocationRef,
      runRef: "run_synthetic",
      nodeRef: "nod_synthetic",
      active: true,
    });
  const port = {
    listKubernetesFileCleanup: vi
      .fn()
      .mockRejectedValue(new Error("Unavailable")),
    listKubernetesFileInputs: vi.fn().mockResolvedValue([value]),
    readKubernetesFileInput: vi.fn().mockResolvedValue(value),
  };
  scope = effectScope();
  const model = scope.run(() =>
    useKubernetesFileInputs(
      computed(() => context.value),
      port,
    ),
  );
  if (!model) throw Error("Synthetic FILE scope is missing");
  return { model, context, port, value };
}
it("discovers metadata before terminal and polls without a preparation mutation", async () => {
  vi.useFakeTimers();
  const h = harness();
  await vi.advanceTimersByTimeAsync(0);
  expect(h.model.items.value).toHaveLength(1);
  expect(h.port.listKubernetesFileInputs).toHaveBeenCalledTimes(1);
  await vi.advanceTimersByTimeAsync(2000);
  expect(h.port.listKubernetesFileInputs).toHaveBeenCalledTimes(2);
  h.context.value.active = false;
  await vi.advanceTimersByTimeAsync(8000);
  expect(h.port.listKubernetesFileInputs).toHaveBeenCalledTimes(2);
});
for (const status of [401, 403, 404])
  it(`clears cached metadata on denied refresh ${String(status)} and permits explicit fresh recovery`, async () => {
    const h = harness();
    await vi.waitFor(() => expect(h.model.items.value).toHaveLength(1));
    h.port.listKubernetesFileInputs.mockRejectedValueOnce(
      new AppProblem({
        status,
        title: "Unavailable",
        code: "FORBIDDEN",
        kind: "forbidden",
        retryable: false,
      }),
    );
    await h.model.refresh();
    expect(h.model.items.value).toEqual([]);
    expect(h.model.problem.value).toBeDefined();
    await h.model.refresh();
    expect(h.model.items.value).toHaveLength(1);
  });
it("discards a late response after invocation change and aborts on owner invalidation", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.items.value).toHaveLength(1));
  let release: (
    value: ReturnType<typeof fileInputFixture>[],
  ) => void = () => {};
  h.port.listKubernetesFileInputs.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        release = resolve;
      }),
  );
  const old = h.model.refresh();
  h.context.value.invocationRef = "inv_foreign00";
  h.port.listKubernetesFileInputs.mockResolvedValue([]);
  await Promise.resolve();
  release([h.value]);
  await old;
  expect(h.model.items.value).toEqual([]);
  resetOwnerRequests();
  expect(h.model.items.value).toEqual([]);
  expect(h.model.inactive.value).toBe(true);
});

it("source denial can discover only cleanup metadata and never restores artifact provenance", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.items.value).toHaveLength(1));
  const minimal = {
    sourceRef: h.value.sourceRef,
    invocationRef: h.value.invocationRef,
    cleanup: {
      version: 1,
      repairGeneration: 0,
      outstandingCount: 1,
      outstandingBytes: 2048,
      exhaustedCount: 1,
      eligibleExhaustedCount: 1,
    },
  };
  h.port.listKubernetesFileInputs.mockRejectedValueOnce(
    new AppProblem({
      status: 403,
      code: "FORBIDDEN",
      kind: "forbidden",
      retryable: false,
    }),
  );
  h.port.listKubernetesFileCleanup.mockResolvedValueOnce([minimal]);
  await h.model.refresh();
  expect(h.model.items.value).toEqual([]);
  expect(h.model.cleanupItems.value).toEqual([minimal]);
  expect(h.model.problem.value).toBeUndefined();
});

it("проверяет конкретный источник и удаляет данные при отказе", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.items.value).toEqual([h.value]));
  await h.model.refresh("kfs_foreign00");
  expect(h.port.readKubernetesFileInput).not.toHaveBeenCalled();
  await h.model.refresh(h.value.sourceRef);
  expect(h.port.readKubernetesFileInput).toHaveBeenCalledWith(
    h.value.invocationRef,
    h.value.sourceRef,
    expect.any(AbortSignal),
  );
  expect(h.model.items.value).toEqual([h.value]);
  expect(h.port.listKubernetesFileInputs).toHaveBeenCalledTimes(1);
  if (process.env.KODEX_TEST_FILE_PAIR === "1")
    console.log("FILE_SOURCE", JSON.stringify(h.model.items.value[0]));
  h.port.readKubernetesFileInput.mockRejectedValueOnce(
    new Error("Unavailable"),
  );
  await h.model.refresh(h.value.sourceRef);
  expect(h.model.items.value).toEqual([]);
  expect(h.model.cleanupItems.value).toEqual([]);
});

it("повторная отрисовка не отменяет проверку доступа к завершённому вызову", async () => {
  vi.useFakeTimers();
  const h = harness();
  await vi.advanceTimersByTimeAsync(0);
  h.context.value = { ...h.context.value, active: false };
  await vi.advanceTimersByTimeAsync(8000);
  h.context.value = { ...h.context.value };
  await vi.advanceTimersByTimeAsync(0);
  expect(h.port.listKubernetesFileInputs).toHaveBeenCalledTimes(1);
  h.port.listKubernetesFileInputs.mockRejectedValueOnce(
    new AppProblem({
      status: 403,
      code: "FORBIDDEN",
      kind: "forbidden",
      retryable: false,
    }),
  );
  h.port.listKubernetesFileCleanup.mockResolvedValueOnce([]);
  await vi.advanceTimersByTimeAsync(7000);
  expect(h.model.items.value).toEqual([]);
  expect(h.port.listKubernetesFileCleanup).toHaveBeenCalledTimes(1);
});

it("при проверке одного источника убирает соседнюю строку с отозванным доступом", async () => {
  const h = harness();
  await vi.waitFor(() => expect(h.model.items.value).toHaveLength(1));
  h.port.listKubernetesFileInputs.mockResolvedValueOnce([
    h.value,
    { ...h.value, sourceRef: "kfs_second000" },
  ]);
  await h.model.refresh();
  expect(h.model.items.value).toHaveLength(2);
  await h.model.refresh(h.value.sourceRef);
  expect(h.model.items.value).toEqual([h.value]);
});
