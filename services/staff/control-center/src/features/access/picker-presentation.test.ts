import { createI18n } from "vue-i18n";
import { describe, expect, it } from "vitest";

import type {
  AccessRoleVersion,
  AccessSubject,
} from "@/shared/api/generated/openapi/types.gen";
import {
  accessRoleOption,
  accessSubjectOption,
  createPickerLabels,
  selection,
} from "./picker-presentation";

describe("подписи и выбор в элементах доступа", () => {
  it("учитывает смену локали после создания функции подписей", () => {
    const i18n = createI18n({
      legacy: false,
      locale: "ru",
      messages: {
        ru: {
          common: { loading: "Загрузка", empty: "Пусто", retry: "Повтор" },
          errors: { default: "Ошибка" },
        },
        en: {
          common: { loading: "Loading", empty: "Empty", retry: "Retry" },
          errors: { default: "Error" },
        },
      },
    });
    const labels = createPickerLabels((key) => i18n.global.t(key));
    expect(labels("Проект", "Поиск")).toEqual({
      label: "Проект",
      searchPlaceholder: "Поиск",
      loading: "Загрузка",
      loadingMore: "Загрузка",
      empty: "Пусто",
      error: "Ошибка",
      retry: "Повтор",
    });
    i18n.global.locale.value = "en";
    expect(labels("Project", "Search")).toEqual({
      label: "Project",
      searchPlaceholder: "Search",
      loading: "Loading",
      loadingMore: "Loading",
      empty: "Empty",
      error: "Error",
      retry: "Retry",
    });
  });

  it("принимает только одиночное значение выбора", () => {
    expect(selection("ref")).toBe("ref");
    expect(selection("")).toBe("");
    expect(selection(null)).toBe("");
    expect(selection(["ref"])).toBe("");
  });

  it("сохраняет различие ссылки роли и ссылки версии", () => {
    const subject = {
      ref: "subject",
      displayName: "Участник",
    } as AccessSubject;
    const version = {
      ref: "version",
      roleRef: "role",
      name: "Редактор",
      description: "Описание",
      revision: 3,
      allowedScopes: ["PROJECT"],
      createdAt: "2026-09-03T08:13:18Z",
    } as AccessRoleVersion;
    expect(accessSubjectOption(subject)).toEqual({
      ref: "subject",
      title: "Участник",
      meta: "subject",
      tooltip: "subject",
    });
    const translate = (key: string) =>
      ({
        "access.roleKind.CUSTOM": "Пользовательская",
        "access.scope.values.PROJECT": "Проект",
      })[key] ?? key;
    const roleOption = accessRoleOption(
      version,
      version.roleRef,
      "CUSTOM",
      translate,
      "ru",
    );
    const versionOption = accessRoleOption(
      version,
      version.ref,
      "CUSTOM",
      translate,
      "ru",
    );
    expect(roleOption).toMatchObject({ ref: "role", title: "Редактор" });
    expect(versionOption).toEqual({ ...roleOption, ref: "version" });
    expect(versionOption.description).toMatch(
      /^v3 · Пользовательская · Проект · /,
    );
    expect(versionOption.tooltip).toContain("\nОписание");
    const other = {
      ...version,
      ref: "other",
      createdAt: "2026-09-03T08:13:19Z",
    };
    expect(
      accessRoleOption(other, other.ref, "CUSTOM", translate, "ru").description,
    ).not.toBe(versionOption.description);
  });
});
