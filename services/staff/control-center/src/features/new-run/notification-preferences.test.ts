import { afterEach, describe, expect, it, vi } from "vitest";
import {
  notificationPreferenceKey,
  notificationSelectionAtSend,
  readNotificationPreference,
  saveNotificationPreference,
} from "./notification-preferences";

afterEach(() => vi.unstubAllGlobals());

describe("предпочтения каналов уведомлений", () => {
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
