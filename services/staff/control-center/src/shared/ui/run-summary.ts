import type { Run } from "@/shared/api/generated/openapi/types.gen";
import { serverMessageKey } from "@/shared/ui/server-message";
import { serverTokenTranslations } from "@/shared/ui/server-message-catalog";

export function runListSummary(run: Run): string | undefined {
  if (run.state !== "FAILED") return run.currentActivity ?? run.resultSummary;

  // HTTP уже может вернуть перевод закрытого сообщения о подготовке.
  const startupTimeout = "i18n:RUNTIME_STARTUP_TIMEOUT";
  if (
    run.safeErrorCode === "RUNTIME_UNAVAILABLE" &&
    (run.resultSummary === startupTimeout ||
      serverTokenTranslations.RUNTIME_STARTUP_TIMEOUT.some(
        (translation) => run.resultSummary === translation,
      ))
  ) {
    return startupTimeout;
  }
  if (run.safeErrorCode) {
    const localizedCode = `i18n:${run.safeErrorCode}`;
    if (serverMessageKey(localizedCode)) return localizedCode;
  }
  const message = run.safeErrorMessage ?? run.resultSummary;
  return message && !/^[A-Z][A-Z0-9_]*$/.test(message) ? message : undefined;
}
