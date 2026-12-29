import { afterEach, describe, expect, it, vi } from "vitest";
import {
  scopeSupportRequest,
  setSupportContext,
  supportViewURL,
} from "@/shared/api/support-context";
import { rememberSupportTarget, takeSupportTarget } from "./support-switch";
import { safeLoginReturnPath } from "./login-return";
const actor = {
  currentUser: { ref: "operator", displayName: "Сотрудник" },
  organizationRef: "org",
};
describe("Переход к просмотру участника", () => {
  afterEach(() => {
    setSupportContext("");
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });
  it("оставляет при входе только идентификатор участника и связывает намерение с оператором и организацией", () => {
    const store = new Map<string, string>();
    const storage: Storage = {
      length: 0,
      key: () => null,
      getItem: (key) => store.get(key) ?? null,
      setItem: (key, value) => store.set(key, value),
      removeItem: (key) => store.delete(key),
      clear: () => store.clear(),
    };
    const path = "/administration/access/participants?memberRef=usr_123456";
    expect(safeLoginReturnPath(path + "&reason=private")).toBe(path);
    for (const identity of [
      { ...actor, organizationRef: "other" },
      { ...actor, currentUser: { ...actor.currentUser, ref: "other" } },
    ]) {
      rememberSupportTarget(storage, actor, "target");
      expect(takeSupportTarget(storage, identity, "target")).toBe(false);
      expect(takeSupportTarget(storage, actor, "target")).toBe(false);
    }
    rememberSupportTarget(storage, actor, "target");
    expect(takeSupportTarget(storage, actor, "another")).toBe(false);
    expect(takeSupportTarget(storage, actor, "target")).toBe(true);
    expect(takeSupportTarget(storage, actor, "target")).toBe(false);
    vi.useFakeTimers();
    rememberSupportTarget(storage, actor, "target");
    vi.advanceTimersByTime(300001);
    expect(takeSupportTarget(storage, actor, "target")).toBe(false);
  });
  it("не расширяет область старых ссылок и не отправляет метку на чужой сервер", () => {
    const origin = "https://control.test";
    vi.stubGlobal("window", { location: { origin } });
    const file = "/api/v1/files/test?version=1";
    expect(supportViewURL(file)).toEqual(file);
    setSupportContext("view_123");
    for (const url of [
      "https://other.test/api/v1/f",
      "//other.test/api/v1/f",
      "blob:opaque",
      "#x",
      "/projects/a",
    ])
      expect(supportViewURL(url)).toBe(url);
    const marked = supportViewURL(file);
    expect(marked).toBe(file + "&supportViewRef=view_123");
    setSupportContext("view_234");
    expect(supportViewURL(marked)).toBe(marked);
    const request = new Request(origin + file);
    expect(scopeSupportRequest(request)).toBe(true);
    expect(request.headers.get("X-Kodex-Support-View")).toBe("view_234");
    expect(
      scopeSupportRequest(new Request(origin + file, { method: "DELETE" })),
    ).toBe(false);
    const stop = new Request(origin + "/api/v1/support/views/view_234/stop", {
      method: "POST",
    });
    expect(scopeSupportRequest(stop)).toBe(true);
    expect(stop.headers.has("X-Kodex-Support-View")).toBe(false);
  });
});
