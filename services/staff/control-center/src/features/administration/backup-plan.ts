import type { Composer } from "vue-i18n";
import type {
  InstallationBackupStatus,
  MaintenanceState,
  RequestInstallationBackupRequest,
} from "@/shared/api/generated/openapi/types.gen";

// На обоих экранах подтверждаем одну и ту же версию предложения и тот же архив.
export function backupPlan(
  previous: InstallationBackupStatus,
  action: RequestInstallationBackupRequest["action"],
  t: Composer["t"],
) {
  const { version, targetSha256, archiveSha256, archiveBytes } = previous;
  const trial = action === "TEST_LATEST";
  const prefix = "administration.maintenance.backup.";
  function matches(value?: MaintenanceState) {
    const offer = value?.backup;
    return (
      !!offer &&
      offer.version === version &&
      offer.targetSha256 === targetSha256 &&
      (!trial ||
        ((offer.step === "SUCCEEDED" ||
          (offer.step === "FAILED" && offer.action === "TEST_LATEST")) &&
          Date.parse(offer.rehearsalUntil ?? "") > Date.now() &&
          /^[a-f0-9]{64}$/.test(archiveSha256 ?? "") &&
          offer.archiveSha256 === archiveSha256 &&
          Number.isSafeInteger(archiveBytes) &&
          (archiveBytes ?? 0) > 5 &&
          offer.archiveBytes === archiveBytes)) &&
      Number.isSafeInteger(version) &&
      version > 0 &&
      /^[a-f0-9]{64}$/.test(targetSha256) &&
      ["READY", "SUCCEEDED", "FAILED"].includes(offer.step) &&
      Date.parse(offer.offeredUntil) > Date.now()
    );
  }
  const confirmation = {
    title: t(prefix + action),
    confirmLabel: t(prefix + action),
    message:
      (previous.step === "FAILED" && previous.problem === "RECEIPT_REQUIRED"
        ? t(
            prefix +
              (previous.action === "TEST_LATEST"
                ? "expiredTrial"
                : "expiredCheck"),
          ) + " "
        : "") +
      (trial
        ? t(prefix + "confirmTrial", {
            digest: archiveSha256,
            bytes: archiveBytes,
          })
        : t(prefix + "confirm", { target: targetSha256 })) +
      " " +
      t(prefix + (action !== "CREATE" ? "testImpact" : "skipImpact")),
  };
  return { matches, confirmation, version, targetSha256 };
}
