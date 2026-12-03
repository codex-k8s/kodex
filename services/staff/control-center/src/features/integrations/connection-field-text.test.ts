import { describe, expect, it } from "vitest";
import type { IntegrationConfigurationField } from "@/shared/api/generated/openapi/types.gen";
import {
  connectionApprovalText,
  connectionCredentialText,
  connectionFieldText,
  connectionOptionText,
  connectionSelectPlaceholder,
} from "./connection-field-text";

const scope: IntegrationConfigurationField = {
  key: "scope_kind",
  label: "scope_kind",
  help: "",
  required: true,
  valueType: "TEXT",
  allowedValues: ["PROJECT", "GROUP", "INSTANCE"],
};

describe("локализованное оформление подключения", () => {
  it("подписывает поле и варианты независимо от канонических значений", () => {
    const ru = connectionFieldText(scope, "ru-RU", "GitLab");
    const en = connectionFieldText(scope, "en", "GitLab");
    expect(ru.label).toBe("Область доступа");
    expect(en.label).toBe("Access scope");
    expect(connectionSelectPlaceholder(scope.key, "ru")).toBe(
      "Выберите область доступа",
    );
    expect(
      scope.allowedValues?.map((value) =>
        connectionOptionText(value, "ru", "GitLab", ru.optionLabels),
      ),
    ).toEqual(["Проект", "Группа", "Вся инсталляция GitLab"]);
    expect(connectionOptionText("false", "en", "GitLab", undefined)).toBe("No");
    expect(scope.allowedValues).toEqual(["PROJECT", "GROUP", "INSTANCE"]);
  });

  it("сверяет язык, его базовый тег и английский для частичного перевода", () => {
    const translated: IntegrationConfigurationField = {
      ...scope,
      localized: {
        en: {
          label: "Package access level",
          help: "Choose an approved scope.",
          optionLabels: { PROJECT: "Selected project" },
        },
        ru: {
          label: "Доступ по пакету",
          optionLabels: { GROUP: "Вся группа" },
        },
        "ru-ru": { placeholder: "Выбрать область" },
      },
    };
    const ru = connectionFieldText(translated, "ru-RU", "GitLab");
    expect(ru).toMatchObject({
      label: "Доступ по пакету",
      help: "Choose an approved scope.",
      placeholder: "Выбрать область",
      optionLabels: { PROJECT: "Selected project", GROUP: "Вся группа" },
    });
    expect(connectionFieldText(translated, "fr", "GitLab").label).toBe(
      "Package access level",
    );
  });

  it("подписывает токен или пароль по выбранному формату и точному коду", () => {
    expect(
      connectionCredentialText("token", "ru", "GitLab", undefined).label,
    ).toBe("Токен доступа GitLab");
    expect(
      connectionCredentialText("token", "en", "Jira", undefined, "BASIC").label,
    ).toBe("Password or API token");
    expect(
      connectionCredentialText("api_token", "ru", "Grafana", {
        en: { label: "Team API credential" },
      }).label,
    ).toBe("Team API credential");
  });

  it("различает режим подтверждения и ресурс операции", () => {
    expect(connectionApprovalText("HUMAN_EACH_EFFECT", "ru")).toBe(
      "Подтверждать каждое действие",
    );
    expect(connectionApprovalText("HUMAN_SCOPED", "en")).toBe(
      "Approve within the selected scope",
    );
    expect(connectionApprovalText("NONE", "ru")).toBe("Без подтверждения");
  });
});
