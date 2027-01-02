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
  it("оставляет координатора и исполнителей только внутри их процесса", () => {
    const byTarget = groupTargetWorks([process]);
    expect([...byTarget.keys()]).toEqual([chatNodeKey("WORKFLOW", "p")]);
    expect(byTarget.get(chatNodeKey("WORKFLOW", "p"))).toEqual([process]);
  });
  it("отделяет прямые работы, в том числе пустые, от участия в процессе и делегирования", () => {
    const target = { type: "AGENT", ref: "a" };
    const empty = { target, children: [] };
    const direct = { target, children: [one, another] };
    const byTarget = groupTargetWorks([process, direct, empty]);
    expect(byTarget.get(chatNodeKey("AGENT", "a"))).toEqual([direct, empty]);
    expect(byTarget.has(chatNodeKey("AGENT", "b"))).toBe(false);
  });
  it("не дублирует диалог помощника в личных чатах участника", () => {
    expect(
      groupTargetWorks([
        { target: { type: "SYSTEM_ASSISTANT", ref: "a" }, children: [one] },
      ]).size,
    ).toBe(0);
  });
  it("номер сессии не меняется при перестановке по недавнему использованию", () => {
    expect(sessionNumber(one, process.children)).toBe(1);
    expect(sessionNumber(two, [one, two])).toBe(2);
    expect(sessionNumber(another, process.children)).toBeUndefined();
  });
  it("нумерует одноимённые сессии по работе, включая получателя из истории", () => {
    const first = { ...two, titleOrdinal: 1 };
    const repeated = { ...one, titleOrdinal: 2 };
    const third = { ...another, title: first.title, titleOrdinal: 3 };
    const sessions = [third, repeated, first];
    expect(sessionNumber(two, sessions)).toBe(1);
    expect(sessionNumber(one, sessions)).toBe(2);
    expect(sessionNumber(third, [first, third, repeated])).toBe(3);
    expect(sessionNumber(first, [first, repeated])).toBe(1);
    expect(sessionNumber(first, [first])).toBeUndefined();
    expect(sessionNumber(first, [repeated, third])).toBeUndefined();
    expect(sessionNumber(one, [first, one])).toBeUndefined();
    expect(sessions).toEqual([third, repeated, first]);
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
