import { useI18n } from "vue-i18n";

// Для отказов переводим только известный код. Заголовок, подробности и
// текст диагностики могут содержать внутренние данные или быть на другом языке.
export function useProblemMessage() {
  const i18n = useI18n();
  return (
    value: string,
    fallback = "errors.default",
    scope?: string,
  ): string => {
    if (typeof value !== "string") return i18n.t(fallback);
    const code = value.startsWith("i18n:") ? value.slice(5) : value;
    if (/^[A-Z][A-Z0-9_]{0,95}$/.test(code)) {
      if (scope && i18n.te(`${scope}.${code}`))
        return i18n.t(`${scope}.${code}`);
      if (i18n.te(`errors.${code}`)) return i18n.t(`errors.${code}`);
      if (i18n.te(`serverMessages.${code}`))
        return i18n.t(`serverMessages.${code}`);
    }
    return i18n.t(fallback);
  };
}
