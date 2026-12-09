import { describe, expect, it, vi } from "vitest";

import {
  recordLoginReturnPath,
  safeLoginReturnPath,
  takeLoginReturnPath,
} from "./login-return";

function storageFixture() {
  const entries = new Map<string, string>();
  return {
    getItem: (key: string) => entries.get(key) ?? null,
    setItem: (key: string, value: string) => entries.set(key, value),
    removeItem: (key: string) => entries.delete(key),
  };
}

describe("Путь после входа", () => {
  it("оставляет вкладку и ссылку на выбранный ресурс", () => {
    const path = "/integrations?section=grants&connectionRef=int_example_01";
    expect(safeLoginReturnPath(path + "&unknown=example#section-link")).toBe(
      path,
    );
    expect(
      safeLoginReturnPath("/integrations?section=grants&section=catalog"),
    ).toBe("/integrations");
  });

  it.each([
    "/",
    "/auth/callback",
    "/api/v1/session",
    "/oauth2/sign_in",
    "https://outside.invalid/integrations",
    "//outside.invalid/integrations",
    "/integrations/../other",
    "/projects/%2Foutside.invalid",
  ])("отбрасывает путь вне допустимого формата (%s)", (path) => {
    expect(safeLoginReturnPath(path)).toBeUndefined();
  });

  it("выдаёт адрес только один раз и для той же попытки входа", () => {
    const storage = storageFixture();
    const path = "/organization/role-images";
    recordLoginReturnPath(storage, { state: "first", path });
    expect(takeLoginReturnPath(storage, "new")).toBeUndefined();
    expect(takeLoginReturnPath(storage, "first")).toBeUndefined();
    recordLoginReturnPath(storage, { state: "new", path });
    expect(takeLoginReturnPath(storage, "new")).toBe(path);
    expect(takeLoginReturnPath(storage, "new")).toBeUndefined();
  });

  it("возвращает в выбранную сессию чата после повторного входа", () => {
    const path = "/projects/prj_fixture/runs/run_fixture?chat=1&sessionRef=ses_fixture";
    const storage = storageFixture();
    recordLoginReturnPath(storage, { state: "fresh", path });
    expect(takeLoginReturnPath(storage, "fresh")).toBe(path);
    expect(safeLoginReturnPath(path + "&sessionRef=ses_other")).toBe(
      "/projects/prj_fixture/runs/run_fixture?chat=1",
    );
  });

  it("не блокирует вход при недоступном хранилище подсказки", () => {
    const blocked = vi.fn(() => {
      throw new Error("Unavailable");
    });
    const storage = { getItem: blocked, setItem: blocked, removeItem: blocked };
    expect(() =>
      recordLoginReturnPath(storage, { state: "first", path: "/integrations" }),
    ).not.toThrow();
    expect(takeLoginReturnPath(storage, "first")).toBeUndefined();
  });
});
