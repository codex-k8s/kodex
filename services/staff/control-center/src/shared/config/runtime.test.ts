import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const validConfig = {
  revision: "a".repeat(64),
  environment: "local",
  apiBaseUrl: "/api/v1",
  realtimeUrl: "/api/v1/realtime",
  requestTimeoutMs: 10_000,
  oidc: {
    authority: "https://sso.kodex.test/realms/kodex",
    clientId: "control-center",
    redirectUri: "/auth/callback",
    postLogoutRedirectUri: "/",
    scope: "openid profile email",
  },
};

describe("runtime config", () => {
  beforeEach(() => {
    vi.resetModules();
    vi.useFakeTimers();
    vi.stubGlobal("location", { origin: "https://control.kodex.test" });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("повторяет краткий network failure и загружает конфигурацию", async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockRejectedValueOnce(new TypeError("network changed"))
      .mockResolvedValueOnce(jsonResponse(validConfig));
    vi.stubGlobal("fetch", fetchMock);
    const { loadRuntimeConfig } = await import("./runtime");

    const loading = loadRuntimeConfig();
    await vi.advanceTimersByTimeAsync(150);

    await expect(loading).resolves.toMatchObject({ environment: "local" });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("повторяет временный gateway failure", async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(new Response(null, { status: 503 }))
      .mockResolvedValueOnce(jsonResponse(validConfig));
    vi.stubGlobal("fetch", fetchMock);
    const { loadRuntimeConfig } = await import("./runtime");

    const loading = loadRuntimeConfig();
    await vi.advanceTimersByTimeAsync(150);

    await expect(loading).resolves.toMatchObject({ environment: "local" });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("не повторяет невалидную конфигурацию", async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
      jsonResponse({
        ...validConfig,
        revision: "invalid",
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const { loadRuntimeConfig } = await import("./runtime");

    await expect(loadRuntimeConfig()).rejects.toThrow(
      "Runtime config revision is invalid",
    );
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("не следует opaque OIDC redirect и не повторяет auth boundary", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue({ ok: false, status: 0, type: "opaqueredirect" });
    vi.stubGlobal("fetch", fetchMock);
    const { loadRuntimeConfig } = await import("./runtime");
    await expect(loadRuntimeConfig()).rejects.toThrow();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0]?.[1]).toMatchObject({ redirect: "manual" });
  });

  it("отклоняет cross-origin OIDC redirect", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>().mockResolvedValue(
        jsonResponse({
          ...validConfig,
          oidc: {
            ...validConfig.oidc,
            redirectUri: "https://attacker.invalid/auth/callback",
          },
        }),
      ),
    );
    const { loadRuntimeConfig } = await import("./runtime");

    await expect(loadRuntimeConfig()).rejects.toThrow(
      "Runtime same-origin URL is invalid",
    );
  });

  it.each(["https://control.kodex.test", "https://inside.kodex.test"])(
    "сохраняет точный адрес возврата после выхода для %s",
    async (origin) => {
      vi.stubGlobal("location", { origin });
      const endSessionUrl = `${validConfig.oidc.authority}/protocol/openid-connect/logout`;
      vi.stubGlobal(
        "fetch",
        vi.fn<typeof fetch>().mockResolvedValue(
          jsonResponse({
            ...validConfig,
            oidc: { ...validConfig.oidc, endSessionUrl },
          }),
        ),
      );
      const { loadRuntimeConfig } = await import("./runtime");

      await expect(loadRuntimeConfig()).resolves.toMatchObject({
        oidc: { endSessionUrl, postLogoutRedirectUri: `${origin}/` },
      });
    },
  );
});

function jsonResponse(value: unknown): Response {
  return new Response(JSON.stringify(value), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}
