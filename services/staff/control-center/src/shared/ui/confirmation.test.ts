import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { effectScope, ref } from "vue";

import {
  confirmationState,
  requestConfirmation,
  resolveConfirmation,
  useConfirmationScope,
} from "./confirmation";

describe("единый диалог подтверждения", () => {
  it("возвращает подтверждённое решение и закрывает состояние", async () => {
    const result = requestConfirmation({
      message: "Удалить объект?",
      confirmLabel: "Удалить",
      tone: "danger",
    });

    expect(confirmationState.open).toBe(true);
    expect(confirmationState.message).toBe("Удалить объект?");
    expect(confirmationState.tone).toBe("danger");

    resolveConfirmation(true);

    await expect(result).resolves.toBe(true);
    expect(confirmationState.open).toBe(false);
  });

  it("отменяет предыдущее ожидание при новом запросе", async () => {
    const previous = requestConfirmation("Первый запрос");
    const current = requestConfirmation("Второй запрос");

    await expect(previous).resolves.toBe(false);
    expect(confirmationState.message).toBe("Второй запрос");

    resolveConfirmation(false);
    await expect(current).resolves.toBe(false);
  });

  it("отзыв закрывает только своё окно и очищает сведения", async () => {
    const prior = new AbortController();
    const first = requestConfirmation("Первое", prior.signal);
    const current = new AbortController();
    const second = requestConfirmation("Второе", current.signal);
    prior.abort();
    await expect(first).resolves.toBe(false);
    await expect(requestConfirmation("Старое", prior.signal)).resolves.toBe(
      false,
    );
    expect(confirmationState.message).toBe("Второе");
    current.abort();
    await expect(second).resolves.toBe(false);
    expect(confirmationState.open).toBe(false);
    expect(confirmationState.message).toBe("");
  });

  it("закрывает запрос при смене пользователя и выходе из оболочки", async () => {
    const owner = ref("первая сессия");
    const shell = effectScope();
    shell.run(() => useConfirmationScope(() => owner.value));
    const first = requestConfirmation({ message: "Первый файл", title: "Имя" });
    owner.value = "вторая сессия";
    expect(confirmationState.message).toBe("");
    expect(confirmationState.title).toBeUndefined();
    await expect(first).resolves.toBe(false);

    const second = requestConfirmation("Второй файл");
    shell.stop();
    expect(confirmationState.open).toBe(false);
    expect(confirmationState.message).toBe("");
    resolveConfirmation(true);
    await expect(second).resolves.toBe(false);

    const next = requestConfirmation("Новая сессия");
    owner.value = "";
    resolveConfirmation(true);
    await expect(next).resolves.toBe(true);
  });

  it("использует ModalDialog с закрытием по клику вне окна", () => {
    const host = readFileSync(
      new URL("./ConfirmDialogHost.vue", import.meta.url),
      "utf8",
    );
    const modal = readFileSync(
      new URL("./ModalDialog.vue", import.meta.url),
      "utf8",
    );

    expect(host).toContain('@close="resolveConfirmation(false)"');
    expect(modal).toContain("@mousedown.self=\"!busy && emit('close')\"");
  });
});
