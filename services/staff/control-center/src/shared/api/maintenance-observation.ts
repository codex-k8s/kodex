import { acceptMaintenanceVersions } from "./maintenance-link";
import type {
  AvailabilityChange,
  MaintenanceState,
  MaintenanceServiceObservation,
} from "./generated/openapi/types.gen";

export const maintenanceServiceNames = [
  "control-api-gateway",
  "control-plane",
  "secret-broker",
  "egress-gateway",
  "staff-control-center",
] as const;

// Один и тот же перечень определяет строки экрана, предложение и подтверждение.
export function validAvailabilityChanges(
  changes: AvailabilityChange[],
): boolean {
  return (
    Array.isArray(changes) &&
    changes.length <= maintenanceServiceNames.length &&
    changes.every(
      (item: AvailabilityChange | null) =>
        item !== null &&
        maintenanceServiceNames.includes(item.service) &&
        Number.isInteger(item.beforeSeconds) &&
        item.beforeSeconds >= 0 &&
        item.beforeSeconds < 10 &&
        Object.is(item.afterSeconds, 10) &&
        ["PENDING", "CHECKING", "VERIFIED"].includes(item.status),
    ) &&
    new Set(changes.map((item) => item.service)).size === changes.length
  );
}

// Режим, копия и подготовка служб меняются независимо. Продление предложения
// не меняет версию операции. Отзыв прав убирает недоступные секции целиком.
function currentMaintenanceRead(
  before: MaintenanceState | undefined,
  next: MaintenanceState | undefined,
): boolean {
  if (!next) return true;
  if (!Number.isSafeInteger(next.version) || next.version < 1) return false;
  if (
    [next.backup, next.availability].some(
      (entry) =>
        entry && (!Number.isSafeInteger(entry.version) || entry.version < 1),
    )
  )
    return false;
  if (next.availability && !validAvailabilityChanges(next.availability.changes))
    return false;
  if (
    next.services !== undefined &&
    (!Array.isArray(next.services) ||
      !next.services.every(
        (row: MaintenanceServiceObservation | null) =>
          row !== null && maintenanceServiceNames.includes(row.service),
      ))
  )
    return false;
  if (!before) return true;
  if (next.version < before.version) return false;
  if (
    next.version === before.version &&
    (before.enabled !== next.enabled ||
      (before.channelFingerprint &&
        next.channelFingerprint &&
        before.channelFingerprint !== next.channelFingerprint))
  )
    return false;

  const backup = next.backup;
  const previous = before.backup;
  if (
    backup &&
    previous &&
    (!Number.isSafeInteger(backup.version) ||
      backup.version < previous.version ||
      (backup.version === previous.version &&
        (backup.targetSha256 !== previous.targetSha256 ||
          backup.action !== previous.action ||
          backup.step !== previous.step ||
          backup.archiveSha256 !== previous.archiveSha256 ||
          backup.archiveBytes !== previous.archiveBytes ||
          backup.problem !== previous.problem)))
  )
    return false;
  const plan = next.availability;
  const prior = before.availability;
  if (
    plan &&
    prior &&
    (!Number.isSafeInteger(plan.version) ||
      plan.version < prior.version ||
      (plan.version === prior.version &&
        (plan.planSha256 !== prior.planSha256 ||
          plan.step !== prior.step ||
          plan.problem !== prior.problem ||
          plan.changes.length !== prior.changes.length ||
          !plan.changes.every((change) =>
            prior.changes.some(
              (item) =>
                change.service === item.service &&
                change.beforeSeconds === item.beforeSeconds &&
                Object.is(change.afterSeconds, item.afterSeconds) &&
                change.status === item.status,
            ),
          ))))
  )
    return false;
  return true;
}

// Сначала проверяем согласованность полей, затем обновляем отметку вкладки.
// Скрытая сервером секция не сохраняет доступ к предыдущему ответу.
export function acceptMaintenanceRead(
  before: MaintenanceState | undefined,
  next: MaintenanceState | undefined,
): boolean {
  if (!currentMaintenanceRead(before, next)) return false;
  return !next || acceptMaintenanceVersions(next);
}
