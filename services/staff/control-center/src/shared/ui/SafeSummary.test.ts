import { describe, expect, it } from "vitest";

import { safeSummary } from "@/shared/ui/safe-summary";

describe("safeSummary", () => {
  it("не выводит сырой JSON в списке", () => {
    expect(safeSummary('{"status":"blocked","score":null}')).toEqual({
      text: "",
      structured: true,
      truncated: false,
    });
  });

  it("удаляет markdown-разметку и opaque refs", () => {
    const result = safeSummary(
      "**Готово:** см. [`результат`](https://example.test) `run_secret123456-`.",
    );

    expect(result.text).toBe("Готово: см. результат.");
    expect(result.text).not.toContain("run_secret123456-");
    expect(result.text).not.toContain("https://");
  });

  it("убирает подпись и пустые скобки вместе с внутренней ссылкой", () => {
    const result = safeSummary(
      "Процесс: «Проверка», ref `wfl_9Dw3bS7-1Mc-mUvrYPiVjOP7`. Источник (`run_secret123456-`).",
    );

    expect(result.text).toBe("Процесс: «Проверка». Источник.");
  });

  it("скрывает отклонённый адрес до маскирования ссылок в сводке", () => {
    const url = "/runs/run_source123?token=PRIVATE_VALUE";
    const text = safeSummary(
      "См. [" + url + "](" + url + "), затем `" + url + "`.",
    ).text;
    expect(text).toBe("См. —, затем —.");
  });

  it("скрывает параметры после присваивания и в адресе без схемы", () => {
    const url = "//example.invalid/runs/run_source123?token=PRIVATE";
    expect(
      safeSummary("См. url=https:" + url + ", затем " + url + ".").text,
    ).toBe("См. url=—, затем —.");
  });

  it("не обрывает скрытие адреса на скобках параметров", () => {
    const url = "/runs/run_source123?token[]=(part)PRIVATE_VALUE";
    expect(safeSummary("[Отчёт](" + url + ")").text).toBe("Отчёт");
    expect(safeSummary("См. " + url + ", затем url=" + url + ".").text).toBe(
      "См. —, затем url=—.",
    );
  });

  it("удаляет ссылки процесса до сокращения, оставляя артикул", () => {
    const result = safeSummary(
      "Итог, ref `wlaunch_Py2bQF9gZTdAQ0TUKP3Bb8N_` (wfv_9Dw3bS7-1Mc_mUvrYPiVjOP-). wfv_00123456",
      20,
    );
    expect(result.text).toBe("Итог. wfv_00123456");
    expect(result.truncated).toBe(false);
  });

  it("ограничивает длинное описание целым словом", () => {
    const result = safeSummary("один два три четыре", 14);

    expect(result).toEqual({
      text: "один два три…",
      structured: false,
      truncated: true,
    });
  });
});
