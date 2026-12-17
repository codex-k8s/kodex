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
