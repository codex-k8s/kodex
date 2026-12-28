import { expect, it } from "vitest";
import { mattermostPosts } from "./fixtures/mattermost-posts";
const title = "Итог 347";
const message = "Kodex: «Итог 347»\nСостояние: завершено";
const result = "Kodex: результат «Итог 347»\nРасчёт готов\nФайлов: 1";
const notification = { id: "one", channel_id: "test", message };
const mirror = { ...notification, id: "two", message: result };
it("отличает результат от повторного уведомления и цитат", () => {
  const posts = {
    one: notification,
    two: mirror,
    three: { message: "Цитата\n" + message },
  };
  expect(mattermostPosts(posts, "test", title, "Расчёт готов")).toEqual({
    notifications: 1,
    results: 1,
  });
  expect(
    mattermostPosts(
      { ...posts, four: { ...notification, id: "four" } },
      "test",
      title,
      "Расчёт готов",
    ),
  ).toEqual({ notifications: 2, results: 1 });
  expect(mattermostPosts(posts, "test", "Итог 34", "Другой заказ")).toEqual({
    notifications: 0,
    results: 0,
  });
});
it.each([
  { channel_id: "other" },
  { delete_at: 10 },
  { id: "two" },
  { message: message.replace("завершено", "ошибка") },
  { message: result.replace("1", "0") },
  { message: result.replace("Расчёт готов", "") },
])("отвергает подмену или неполный результат %j", (changes) => {
  expect(() =>
    mattermostPosts(
      { one: { ...notification, ...changes } },
      "test",
      title,
      "Расчёт готов",
    ),
  ).toThrow();
});

it("замечает преждевременную выдачу результата в другом сообщении", () => {
  const approval = {
    one: { ...notification, message: "Подтверждение доставки\nРасчёт готов" },
  };
  expect(() =>
    mattermostPosts(approval, "test", title, "Расчёт готов"),
  ).toThrow("outside approved mirror");
});
