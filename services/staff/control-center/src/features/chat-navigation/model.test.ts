import { describe, expect, it } from "vitest";
import { sessionNumber } from "@/shared/lib/chat-session-label";
import { chatNodeKey, groupTargetWorks } from "./model";
import { sameChat } from "./selection";

const one = { agentRef: "a", sessionRef: "s1", title: "Участник" };
const two = { ...one, sessionRef: "s2" };
const another = { agentRef: "b", sessionRef: "s3", title: "Автор" };
const process = {
  target: { type: "WORKFLOW", ref: "p" },
  children: [two, another, one],
};

describe("Группировка чатов", () => {
  it("оставляет одну работу у каждой цели и не примешивает чужие сессии", () => {
    const byTarget = groupTargetWorks([process]);
    expect(byTarget.get(chatNodeKey("WORKFLOW", "p"))).toMatchObject([
      { children: [two, another, one] },
    ]);
    expect(byTarget.get(chatNodeKey("AGENT", "a"))).toMatchObject([
      { children: [two, one] },
    ]);
    expect(byTarget.get(chatNodeKey("AGENT", "b"))).toMatchObject([
      { children: [another] },
    ]);
  });
  it("отличает разные работы при одинаковой цели и показывает её до старта исполнителя", () => {
    const empty = { target: { type: "AGENT", ref: "a" }, children: [] };
    const byTarget = groupTargetWorks([process, empty]);
    expect(
      byTarget.get(chatNodeKey("AGENT", "a"))?.map((row) => row.work),
    ).toEqual([process, empty]);
  });
  it("номер сессии не меняется при перестановке по недавнему использованию", () => {
    expect(sessionNumber(one, process.children)).toBe(1);
    expect(sessionNumber(two, [one, two])).toBe(2);
    expect(sessionNumber(another, process.children)).toBeUndefined();
  });
  it("сверяет контекст ссылки независимо от порядка ключей и параметров отображения", () => {
    const path = "/runs/a?chat=1&sessionRef=s2";
    expect(
      sameChat(path, "/runs/a", {
        sessionRef: "s2",
        chat: "1",
        view: "activity",
      }),
    ).toBe(true);
    expect(sameChat(path, "/runs/a", { sessionRef: "s1", chat: "1" })).toBe(
      false,
    );
    expect(sameChat(path, "/runs/a", { chat: "1" })).toBe(false);
    expect(
      sameChat("/chats/kodex", "/chats/kodex", { conversationRef: "c1" }),
    ).toBe(false);
  });
});
