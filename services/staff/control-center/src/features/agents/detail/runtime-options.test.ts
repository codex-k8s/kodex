import { describe, expect, it } from "vitest";
import {
  localOptionPage,
  runtimeProfileOptions,
  selectedOrUnavailable,
} from "./runtime-options";

describe("Выбор профиля дополнительной модели", () => {
  it("различает одноимённые профили по модели и ревизии без подстановки первого совпадения", () => {
    const base = {
      name: "OpenCode",
      provider: "vendor",
      model: "base",
      ready: true,
      revision: "rev1",
      ref: "alpha",
    };
    const options = runtimeProfileOptions([
      base,
      { ...base, model: "fast", ref: "beta" },
      { ...base, model: "fast", revision: "rev2", ref: "gamma" },
    ]);
    const page = localOptionPage(options, "FAST", undefined, 1);
    expect(page.items[0]?.ref).toBe("beta");
    expect(
      localOptionPage(options, "fast", page.nextPageToken, 1).items[0]?.ref,
    ).toBe("gamma");
    expect(localOptionPage(options, "rev2").items).toEqual([
      selectedOrUnavailable("gamma", options, "—"),
    ]);
    expect(selectedOrUnavailable("removed", options, "—")?.disabled).toBe(true);
  });
});
