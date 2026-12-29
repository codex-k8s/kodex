import { expect, it } from "vitest";
import {
  mattermostMirrorResult,
  mattermostPosts,
} from "./fixtures/mattermost-posts";

const title = "Итог 347";
const marker = "Расчёт готов";
const approved = marker + "\n\nТаблица обновлена";
const message = "Kodex: «Итог 347»\nСостояние: завершено";
const result = "Kodex: результат «Итог 347»\n" + approved;
const notification = { id: "one", channel_id: "test", message };
const mirror = { ...notification, id: "two", message: result };

it("отличает результат от повторного уведомления и цитат", () => {
  const posts = {
    one: notification,
    two: mirror,
    three: { message: "Цитата\n" + message },
  };
  expect(mattermostPosts(posts, "test", title, marker, approved)).toEqual({
    notifications: 1,
    results: 1,
  });
  expect(
    mattermostPosts(
      { ...posts, four: { ...notification, id: "four" } },
      "test",
      title,
      marker,
      approved,
    ),
  ).toEqual({ notifications: 2, results: 1 });
  expect(
    mattermostPosts(posts, "test", "Итог 34", "Другой заказ", null),
  ).toEqual({
    notifications: 0,
    results: 0,
  });
});

it("проверяет английские заголовки и состояние, сохраняя текст результата", () => {
  const posts = {
    one: { ...notification, message: "Kodex: “Итог 347”\r\nState: succeeded" },
    two: { ...mirror, message: "Kodex: result for “Итог 347”\n" + approved },
  };
  expect(mattermostPosts(posts, "test", title, marker, approved)).toEqual({
    notifications: 1,
    results: 1,
  });
});

it.each([
  { channel_id: "other" },
  { delete_at: 10 },
  { id: "two" },
  { message: message.replace("завершено", "ошибка") },
  { message: "Kodex: “Итог 347”\nСостояние: завершено" },
  { message: result + "\nФайлов: 1" },
  { message: result + "\nФайлов: 0" },
  { message: result + "\nФайлов: <no value>" },
  { message: "Kodex: result for “Итог 347”\n" + approved + "\nFiles: 17" },
  {
    message:
      "Kodex: result for “Итог 347”\n" + approved + "\nFiles: <no value>",
  },
  { message: result.replace(marker, "") },
  { message: result.replace("обновлена", "удалена") },
])("отвергает подмену или неполный результат %j", (changes) => {
  expect(() =>
    mattermostPosts(
      { one: { ...notification, ...changes } },
      "test",
      title,
      marker,
      approved,
    ),
  ).toThrow();
});

it("замечает преждевременную выдачу результата в другом сообщении", () => {
  const approval = {
    one: { ...notification, message: "Подтверждение доставки\nРасчёт готов" },
  };
  expect(() => mattermostPosts(approval, "test", title, marker, null)).toThrow(
    "outside approved mirror",
  );
});

it("не принимает зеркало до согласования", () => {
  expect(() =>
    mattermostPosts({ two: mirror }, "test", title, marker, null),
  ).toThrow();
});

it("отделяет служебный контекст, сохраняя все 4000 символов согласованного результата", () => {
  const prefix = ["Подключение", "Канал", "Действие", title, ""].join("\n");
  const text = approved + "📄".repeat(4000 - Array.from(approved).length);
  expect(mattermostMirrorResult(prefix + text, marker)).toBe(text);
  expect(() => mattermostMirrorResult(prefix + text + "!", marker)).toThrow();
  expect(() => mattermostMirrorResult(prefix, marker)).toThrow();
  expect(() => mattermostMirrorResult(prefix + approved, title)).toThrow();
});
