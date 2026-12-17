import { afterEach, describe, expect, it, vi } from "vitest";
import {
  notificationPreferenceKey,
  notificationSelectionAtSend,
  readNotificationPreference,
  saveNotificationPreference,
} from "./notification-preferences";

afterEach(() => vi.unstubAllGlobals());

function storage() {
  const values = new Map<string, string>();
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => values.set(key, value),
  };
}
describe("предпочтения каналов уведомлений", () => {
  it.each([true, false])(
    "не переносит выбор из другой вкладки после возврата в проект (личный канал %s)",
    (explicit) => {
      const localStorage = storage();
      const first = { sessionStorage: storage(), localStorage };
      const second = { sessionStorage: storage(), localStorage };
      const key = notificationPreferenceKey(
        "org_fixture",
        "usr_one",
        "prj_one",
        explicit,
      );
      vi.stubGlobal("window", first);
      expect(readNotificationPreference(key)).toBeUndefined();
      vi.stubGlobal("window", second);
      saveNotificationPreference(key, ["tgs_second"]);
      vi.stubGlobal("window", first);
      expect(readNotificationPreference(key)).toBeUndefined();
      saveNotificationPreference(key, []);
      vi.stubGlobal("window", second);
      expect(readNotificationPreference(key)).toEqual(["tgs_second"]);
      saveNotificationPreference(key, ["tgs_changed"]);
      vi.stubGlobal("window", first);
      expect(
        readNotificationPreference(
          notificationPreferenceKey(
            "org_fixture",
            "usr_one",
            "prj_two",
            explicit,
          ),
        ),
      ).toBeUndefined();
      expect(
        readNotificationPreference(
          notificationPreferenceKey(
            "org_fixture",
            "usr_two",
            "prj_one",
            explicit,
          ),
        ),
      ).toBeUndefined();
      expect(readNotificationPreference(key)).toEqual([]);
    },
  );
  it("при повреждении выбора вкладки не возвращает каналы из общего хранилища и не включает личную доставку", () => {
    const localStorage = storage();
    const sessionStorage = storage();
    const key = notificationPreferenceKey(
      "org_fixture",
      "usr_one",
      "prj_one",
      true,
    );
    localStorage.setItem(key, JSON.stringify(["tgs_personal"]));
    vi.stubGlobal("window", { sessionStorage, localStorage });
    expect(readNotificationPreference(key)).toEqual(["tgs_personal"]);
    for (const broken of ["{", "null", "{}", '["bad"]']) {
      sessionStorage.setItem(key, broken);
      expect(readNotificationPreference(key)).toEqual([]);
    }
  });
  it("сохраняет выбор во вкладке даже без доступа к общим настройкам", () => {
    const key = notificationPreferenceKey(
      "org_fixture",
      "usr_one",
      "prj_one",
      true,
    );
    vi.stubGlobal("window", {
      sessionStorage: storage(),
      get localStorage() {
        throw new Error("Storage unavailable");
      },
    });
    saveNotificationPreference(key, []);
    expect(readNotificationPreference(key)).toEqual([]);
  });
  it("восстанавливает выбор только для того же пользователя, проекта и организации", () => {
    const values = new Map<string, string>();
    vi.stubGlobal("window", {
      localStorage: {
        getItem: (key: string) => values.get(key) ?? null,
        setItem: (key: string, value: string) => values.set(key, value),
      },
    });
    const key = notificationPreferenceKey("org_fixture", "usr_one", "prj_one");
    saveNotificationPreference(key, ["tgs_fixture"]);
    expect(readNotificationPreference(key)).toEqual(["tgs_fixture"]);
    expect(
      readNotificationPreference(
        notificationPreferenceKey("org_fixture", "usr_two", "prj_one"),
      ),
    ).toBeUndefined();
    expect(
      readNotificationPreference(
        notificationPreferenceKey("org_fixture", "usr_one", "prj_two"),
      ),
    ).toBeUndefined();
    expect(
      readNotificationPreference(
        notificationPreferenceKey("org_other", "usr_one", "prj_one"),
      ),
    ).toBeUndefined();
    saveNotificationPreference(key, []);
    expect(readNotificationPreference(key)).toEqual([]);
    const explicit = notificationPreferenceKey(
      "org_fixture",
      "usr_one",
      "prj_one",
      true,
    );
    expect(readNotificationPreference(explicit)).toBeUndefined();
    saveNotificationPreference(explicit, ["tgs_personal"]);
    expect(readNotificationPreference(explicit)).toEqual(["tgs_personal"]);
    expect(readNotificationPreference(key)).toEqual([]);
  });
});

it("после подготовки вложений сохраняет только выбранные и всё ещё разрешённые каналы", () => {
  const requested = {
    channelRefs: ["first", "second"],
    explicitPersonal: true,
  };
  expect(notificationSelectionAtSend(requested, ["second", "new"])).toEqual({
    channelRefs: ["second"],
    explicitPersonal: true,
  });
  expect(notificationSelectionAtSend(requested, [])).toEqual({
    channelRefs: [],
    explicitPersonal: true,
  });
  expect(notificationSelectionAtSend(undefined, ["new"])).toBeUndefined();
  expect(requested.channelRefs).toEqual(["first", "second"]);
});
