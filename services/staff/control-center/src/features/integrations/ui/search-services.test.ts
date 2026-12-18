import { searchProfile } from "./search-profile";
import { describe, expect, it } from "vitest";
import { searchServiceAction, searchServicesMessages } from "./search-services";
import type { SearchServiceStatus } from "@/shared/api/generated/openapi/types.gen";

describe("Управление службами поиска", () => {
  const stopped: SearchServiceStatus = {
    service: "searxng",
    version: 2,
    revision: "a".repeat(64),
    state: "STOPPED",
  };
  it("показывает запуск только после наблюдаемой остановки", () => {
    expect(searchServiceAction(stopped)).toBe("start");
    expect(searchServiceAction({ ...stopped, version: 0 })).toBeUndefined();
    expect(searchServiceAction({ ...stopped, revision: "" })).toBeUndefined();
    for (const state of ["STOPPING", "UNAVAILABLE", "UNMANAGED"] as const)
      expect(searchServiceAction({ ...stopped, state })).toBeUndefined();
  });
  it("допускает остановку во время запуска и при ошибке", () => {
    for (const state of ["STARTING", "READY", "FAILED"] as const)
      expect(searchServiceAction({ ...stopped, state })).toBe("stop");
    expect(Object.keys(searchServicesMessages.ru.state)).toEqual(
      Object.keys(searchServicesMessages.en.state),
    );
  });
});

describe("Профиль поиска для оператора", () => {
  it("сохраняет только разрешённые параметры и исключает отключённые источники", () => {
    expect(
      searchProfile(["bing", "bing", "duckduckgo"], "ru-RU", "en-GB", "1"),
    ).toEqual({
      searxng: {
        engines: ["bing", "duckduckgo"],
        defaultLanguage: "ru-RU",
        bingMarket: "en-GB",
        contactURL: "",
        braveSecret: "",
      },
    });
    const images = ["bing images", "yandex images", "yandex"] as const;
    expect(searchProfile(images, "ru-RU", "", "")?.searxng.engines).toEqual(
      images,
    );
    expect(searchProfile(["braveapi"], "all", "ru-RU", "12")).toEqual({
      searxng: {
        engines: ["braveapi"],
        defaultLanguage: "all",
        bingMarket: "",
        contactURL: "",
        braveSecret: "kodex-brave-v12",
      },
    });
  });
  it("при выборе одного Bing сбрасывает прежние настройки Wikipedia и Brave в файле для Helm", () => {
    const previous = {
      engines: ["braveapi"],
      contactURL: "https://operator.test/contact",
      braveSecret: "kodex-brave-v1",
    };
    const profile = searchProfile(["bing"], "ru-RU", "", "");
    const merged = { ...previous, ...profile?.searxng };
    expect(merged.engines).toEqual(["bing"]);
    expect(merged.contactURL).toBe("");
    expect(merged.braveSecret).toBe("");
  });
  it("не принимает произвольные реквизиты и неизвестные варианты", () => {
    for (const bad of ["", "0", "01", "1000000", "/dev/null", "abc", "12\n"]) {
      expect(searchProfile(["braveapi"], "auto", "", bad)).toBeUndefined();
    }
    expect(searchProfile([], "en", "", "")).toBeUndefined();
    expect(searchProfile(["bing"], "unknown", "", "")).toBeUndefined();
    expect(searchProfile(["bing"], "ru", "bad", "")).toBeUndefined();
  });
});
