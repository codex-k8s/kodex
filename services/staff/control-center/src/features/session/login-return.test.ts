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
  it.each([
    "/chats/kodex?chatRoom=room_a-b_1",
    "/chats/kodex?sharedChat=ses_thread",
    "/?chatRoom=room_a-b_1",
    "/projects/prj_fixture?chatRoom=list",
    "/projects/prj_fixture/runs/run_fixture?chatRoom=room_example&chat=1",
    "/chats/kodex?sharedChat=list",
    "/chats/kodex?chatRoom=new",
  ])("возвращает в выбранную беседу после входа (%s)", (path) => {
    expect(safeLoginReturnPath(path + "&state=ignored&code=ignored")).toBe(
      path,
    );
  });

  it.each([
    "chatRoom=room_a&chatRoom=room_b",
    "sharedChat=ses_one&chatRoom=room_a",
    "sharedChat=ses_one&sharedChat=ses_one",
    "chatRoom=ses_one",
    "sharedChat=room_a",
    "sharedChat=new",
    "chatRoom=room_a%2Fb",
    "chatRoom=room_" + "a".repeat(124),
    "sharedChat=https://outside.invalid",
  ])("отбрасывает неоднозначную или неверную ссылку (%s)", (query) => {
    expect(safeLoginReturnPath("/chats/kodex?" + query)).toBe("/chats/kodex");
  });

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
    const path =
      "/projects/prj_fixture/runs/run_fixture?chat=1&sessionRef=ses_fixture";
    const storage = storageFixture();
    recordLoginReturnPath(storage, { state: "fresh", path });
    expect(takeLoginReturnPath(storage, "fresh")).toBe(path);
    expect(safeLoginReturnPath(path + "&sessionRef=ses_other")).toBe(
      "/projects/prj_fixture/runs/run_fixture?chat=1",
    );
  });

  it.each([
    ["/projects/prj_fixture/runs/run_fixture?chat=1", "sessionRef=agt_fixture"],
    ["/runs/run_fixture?chat=1", "nodeRef=ses_fixture"],
    [
      "/projects/prj_fixture/runs/new?chat=1",
      "sessionRef=ses_fixture&nodeRef=nod_fixture",
    ],
    ["/chats/kodex", "sessionRef=ses_fixture&nodeRef=nod_fixture"],
    ["/projects", "sessionRef=ses_fixture&nodeRef=nod_fixture"],
    ["/runs/new", "targetType=AGENT&targetRef=agt_fixture"],
  ])("не восстанавливает параметры вне маршрута %s (%s)", (path, extra) => {
    expect(
      safeLoginReturnPath(path + (path.includes("?") ? "&" : "?") + extra),
    ).toBe(path);
  });

  it("две вкладки после входа возвращаются независимо к сессии и шагу графа", () => {
    const first = storageFixture();
    const second = storageFixture();
    const session = "/runs/run_fixture?chat=1&sessionRef=ses_fixture";
    const node =
      "/projects/prj_fixture/runs/run_fixture?chat=1&nodeRef=nod_fixture";
    recordLoginReturnPath(first, { state: "first", path: session });
    recordLoginReturnPath(second, { state: "second", path: node });
    expect(takeLoginReturnPath(second, "second")).toBe(node);
    expect(takeLoginReturnPath(first, "first")).toBe(session);
  });

  it("восстанавливает точный диалог помощника после свежего входа", () => {
    const storage = storageFixture();
    for (const path of [
      "/chats/kodex",
      "/projects/prj_fixture/chats/assistant",
    ]) {
      const selected = path + "?conversationRef=cnv_fixture";
      recordLoginReturnPath(storage, { state: "fresh", path: selected });
      expect(takeLoginReturnPath(storage, "fresh")).toBe(selected);
      expect(safeLoginReturnPath(selected + "&conversationRef=cnv_other")).toBe(
        path,
      );
      expect(safeLoginReturnPath(path + "?conversationRef=%2Fother")).toBe(
        path,
      );
    }
    expect(safeLoginReturnPath("/projects?conversationRef=cnv_fixture")).toBe(
      "/projects",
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

describe("Цель запуска после входа", () => {
  const path = "/projects/prj_fixture/runs/new?chat=1";
  it.each(["AGENT&targetRef=agt_a", "WORKFLOW&targetRef=wfl_z"])(
    "сохраняет согласованную пару %s",
    (tail) => {
      const route = path + "&targetType=" + tail;
      expect(safeLoginReturnPath(route + "&code=private")).toBe(route);
    },
  );
  it.each([
    "AGENT&targetRef=wfl_a",
    "AGENT&targetRef=agt_a&targetRef=agt_b",
    "AGENT&targetType=AGENT&targetRef=agt_a",
    "AGENT&targetRef=agt_%2Fa",
    "AGENT",
    "UNKNOWN&targetRef=agt_a",
  ])("отбрасывает неподходящую пару %s", (tail) => {
    expect(safeLoginReturnPath(path + "&targetType=" + tail)).toBe(path);
  });
});
