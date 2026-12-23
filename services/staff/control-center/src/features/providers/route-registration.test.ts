import { effectScope, ref } from "vue";
import { describe, expect, it, vi } from "vitest";
import { AppProblem } from "@/shared/api/problem";
import { decodeProviderRouteRegistration } from "./route-registration";
import { useProviderRouteRegistrations } from "./useProviderRouteRegistrations";

const api = vi.hoisted(() => ({
  listProviderRouteRegistrations: vi.fn(),
  cancelProviderRouteRegistration: vi.fn(),
}));
vi.mock("./route-registration-api", () => api);
vi.mock("@/shared/api/mutation", () => ({
  idempotencyKey: () => "stable-attempt-key",
}));

const submitted = decodeProviderRouteRegistration({
  ref: "preg_0123456789ABCDEFGHIJKLMN",
  version: 1,
  providerId: "test-model-provider",
  definitionKey: "opencode-test-model-provider",
  registrationSha256: "a".repeat(64),
  state: "SUBMITTED",
  submittedAt: "2026-12-14T09:00:00Z",
  updatedAt: "2026-12-14T09:00:00Z",
});

describe("заявки на маршруты провайдеров", () => {
  it("отклоняет чужой definition key и неизвестное состояние", () => {
    expect(() =>
      decodeProviderRouteRegistration({
        ...submitted,
        definitionKey: "opencode-other",
      }),
    ).toThrow();
    expect(() =>
      decodeProviderRouteRegistration({ ...submitted, state: "READY" }),
    ).toThrow();
  });

  it("следит за публикацией до подтверждения и прекращает чтение при отзыве доступа", async () => {
    vi.useFakeTimers();
    const scope = effectScope();
    try {
      const enabled = ref(true);
      const onPublished = vi.fn();
      api.listProviderRouteRegistrations
        .mockReset()
        .mockResolvedValueOnce({ items: [submitted], canDecide: true })
        .mockResolvedValueOnce({
          canDecide: true,
          items: [{ ...submitted, state: "APPROVED", version: 2 }],
        })
        .mockResolvedValueOnce({
          canDecide: true,
          items: [{ ...submitted, state: "PUBLISHED", version: 4 }],
        });
      const state = scope.run(() =>
        useProviderRouteRegistrations(
          () => "owner",
          () => enabled.value,
          onPublished,
        ),
      );
      await vi.advanceTimersByTimeAsync(10000);
      expect(state?.items.value[0]?.state).toBe("APPROVED");
      expect(onPublished).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(60000);
      expect(state?.items.value[0]?.state).toBe("PUBLISHED");
      expect(onPublished).toHaveBeenCalledTimes(1);
      state?.accept({ ...submitted, ref: "preg_other" });
      enabled.value = false;
      await vi.advanceTimersByTimeAsync(60000);
      expect(state?.items.value).toEqual([]);
      expect(api.listProviderRouteRegistrations).toHaveBeenCalledTimes(3);
    } finally {
      scope.stop();
      vi.useRealTimers();
    }
  });

  it("отменяет чтение и не применяет старый снимок при смене организации", async () => {
    api.listProviderRouteRegistrations.mockReset();
    let response: ((items: (typeof submitted)[]) => void) | undefined;
    api.listProviderRouteRegistrations
      .mockReturnValueOnce(
        new Promise((resolve) => {
          response = resolve;
        }),
      )
      .mockResolvedValueOnce({ items: [], canDecide: false });
    const owner = ref("first");
    const scope = effectScope();
    const registrations = scope.run(() =>
      useProviderRouteRegistrations(
        () => owner.value,
        () => true,
      ),
    );
    if (!registrations) throw new Error("Registration state scope missing");
    const firstSignal: unknown =
      api.listProviderRouteRegistrations.mock.calls[0]?.[0];
    owner.value = "second";
    response?.([submitted]);
    await vi.waitFor(() => expect(registrations.loading.value).toBe(false));
    expect(firstSignal).toMatchObject({ aborted: true });
    expect(registrations.items.value).toEqual([]);
    scope.stop();
  });

  it("отменяет только текущую неподтверждённую редакцию", async () => {
    api.listProviderRouteRegistrations.mockReset();
    api.listProviderRouteRegistrations.mockResolvedValue({
      items: [submitted],
      canDecide: true,
    });
    api.cancelProviderRouteRegistration.mockReset();
    api.cancelProviderRouteRegistration.mockResolvedValue({
      ...submitted,
      state: "CANCELLED",
      version: 2,
    });
    const scope = effectScope();
    const registrations = scope.run(() =>
      useProviderRouteRegistrations(
        () => "owner",
        () => true,
      ),
    );
    if (!registrations) throw new Error("Registration state scope missing");
    await vi.waitFor(() =>
      expect(registrations.items.value).toEqual([submitted]),
    );
    await registrations.cancel({ ...submitted, version: 2 });
    expect(api.cancelProviderRouteRegistration).not.toHaveBeenCalled();
    await registrations.cancel(submitted);
    expect(api.cancelProviderRouteRegistration).toHaveBeenCalledWith(
      submitted,
      "stable-attempt-key",
      expect.any(AbortSignal),
    );
    expect(registrations.items.value[0]?.state).toBe("CANCELLED");
    await registrations.cancel(submitted);
    expect(api.cancelProviderRouteRegistration).toHaveBeenCalledTimes(1);
    scope.stop();
  });

  it("убирает прежние заявки при отзыве доступа", async () => {
    api.listProviderRouteRegistrations.mockReset();
    api.listProviderRouteRegistrations
      .mockResolvedValueOnce({ items: [submitted], canDecide: true })
      .mockRejectedValueOnce(
        new AppProblem({
          status: 403,
          code: "FORBIDDEN",
          retryable: false,
          kind: "forbidden",
        }),
      );
    const scope = effectScope();
    const registrations = scope.run(() =>
      useProviderRouteRegistrations(
        () => "owner",
        () => true,
      ),
    );
    if (!registrations) throw new Error("Registration state scope missing");
    await vi.waitFor(() =>
      expect(registrations.items.value).toEqual([submitted]),
    );
    await registrations.refresh();
    expect(registrations.items.value).toEqual([]);
    expect(registrations.problem.value?.status).toBe(403);
    scope.stop();
  });
});
