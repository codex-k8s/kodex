import type {
  AccessRoleKind,
  AccessRoleVersion,
  AccessSubject,
} from "@/shared/api/generated/openapi/types.gen";
import type { AsyncEntityOption } from "@/shared/ui/async-entity-picker";

// selection сохраняет одиночное строковое значение и сбрасывает остальные варианты picker.
export function selection(value: string | null | readonly string[]): string {
  return typeof value === "string" ? value : "";
}

// createPickerLabels переводит подписи при каждом вызове, учитывая текущую локаль.
export function createPickerLabels(translate: (key: string) => string) {
  return (label: string, searchPlaceholder: string) => ({
    label,
    searchPlaceholder,
    loading: translate("common.loading"),
    loadingMore: translate("common.loading"),
    empty: translate("common.empty"),
    error: translate("errors.default"),
    retry: translate("common.retry"),
  });
}

// accessSubjectOption показывает имя и идентификатор, по которому различаются одноимённые участники.
export function accessSubjectOption(subject: AccessSubject): AsyncEntityOption {
  return {
    ref: subject.ref,
    title: subject.displayName,
    meta: subject.ref,
    tooltip: subject.ref,
  };
}

// accessRoleOption показывает версию и область роли, сохраняя точную ссылку выбора.
export function accessRoleOption(
  version: AccessRoleVersion,
  ref: string,
  kind: AccessRoleKind | undefined,
  translate: (key: string) => string,
  locale: string,
): AsyncEntityOption {
  const created = new Date(version.createdAt);
  const published = Number.isFinite(created.getTime())
    ? new Intl.DateTimeFormat(locale, {
        dateStyle: "short",
        timeStyle: "medium",
      }).format(created)
    : "";
  const scopes = version.allowedScopes
    .map((scope) => translate(`access.scope.values.${scope}`))
    .join(", ");
  const description = [
    `v${String(version.revision)}`,
    kind && translate(`access.roleKind.${kind}`),
    scopes,
    published,
  ]
    .filter(Boolean)
    .join(" · ");
  return {
    ref,
    title: version.name,
    description,
    tooltip: [description, version.description].filter(Boolean).join("\n"),
  };
}
