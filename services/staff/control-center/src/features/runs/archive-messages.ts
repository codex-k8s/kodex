import type {
  RunSessionArchiveTask,
  RunSessionReadiness,
} from "@/shared/api/generated/openapi/types.gen";

// Коды не выводятся вместо описаний. Расширение контракта требует обеих локализаций.
interface Labels {
  title: string;
  unavailable: string;
  empty: string;
  attempt: string;
  task: string;
  checked: string;
  storage: Record<RunSessionReadiness["storageState"], string>;
  kind: Record<RunSessionArchiveTask["kind"], string>;
  step: Record<RunSessionArchiveTask["state"], string>;
  reason: Record<
    Exclude<RunSessionArchiveTask["safeErrorCode"], "NONE">,
    string
  >;
}
export const archiveMessages = {
  ru: {
    title: "Хранение сессии",
    unavailable:
      "Состояние сессии не подтверждено. Проверьте доступ и обновите данные.",
    empty: "Для этой сессии пока нет операций с архивом.",
    attempt: "Попыток использовано {current} из {total}",
    task: "Задача",
    checked: "Проверено в {time}",
    storage: {
      INITIALIZING: "Подготавливаем хранилище",
      UNTRACKED: "Состояние не отслеживается",
      LIVE: "Хранилище подключено",
      SNAPSHOT_READY: "Ожидает архивации",
      SNAPSHOTTING: "Создаётся архив",
      DELETE_PVC_READY: "Ожидает освобождения тома",
      ARCHIVED: "Сессия в архиве",
      RESTORE_READY: "Ожидает восстановления",
      RESTORING: "Идёт восстановление",
      ERROR: "Ошибка хранения",
      PURGED: "Хранилище удалено",
    },
    kind: {
      SNAPSHOT: "Создание архива",
      RESTORE: "Восстановление",
      DELETE_PVC: "Освобождение тома",
    },
    step: {
      READY: "В очереди",
      CLAIMED: "В работе",
      SUCCEEDED: "Завершено",
      DEAD_LETTER: "Требуется проверка оператора",
      CANCELLED: "Отменено",
    },
    reason: {
      UNKNOWN: "Причина не определена. Передайте номер задачи оператору.",
      SESSION_ARCHIVE_SOURCE_INVALID: "Не удалось проверить исходные файлы.",
      SESSION_ARCHIVE_OBJECT_WRITE_FAILED:
        "Не удалось записать архив в хранилище.",
      SESSION_ARCHIVE_OBJECT_READBACK_FAILED:
        "Не удалось подтвердить содержимое записанного архива.",
      SESSION_ARCHIVE_OBJECT_DELETE_FAILED: "Не удалось удалить объект архива.",
      SESSION_ARCHIVE_RESTORE_INVALID:
        "Результат восстановления не прошёл проверку.",
      SESSION_ARCHIVE_PVC_BUSY: "Том занят. Дождитесь окончания работы с ним.",
      SESSION_ARCHIVE_PVC_MISSING: "Том сессии не найден.",
      SESSION_ARCHIVE_PVC_REPLACED:
        "Том сессии заменён. Проверьте привязку перед восстановлением.",
      SESSION_ARCHIVE_KUBERNETES_UNAVAILABLE:
        "Нет связи с кластером. Проверьте его доступность.",
      SESSION_ARCHIVE_WORKER_FAILED:
        "Сбой исполнителя архивации. Передайте номер задачи оператору.",
      SESSION_ARCHIVE_TIMEOUT: "Операция не завершилась в срок.",
      SESSION_ARCHIVE_LEASE_EXPIRED:
        "Истёк срок выполнения попытки. Сверьте результат.",
      SESSION_BECAME_ACTIVE: "Работа в сессии возобновилась.",
    },
  },
  en: {
    title: "Session storage",
    unavailable:
      "Session status could not be verified. Check access and refresh.",
    empty: "No archive operations for this session yet.",
    attempt: "Attempts used {current} of {total}",
    task: "Task",
    checked: "Checked at {time}",
    storage: {
      INITIALIZING: "Preparing storage",
      UNTRACKED: "Storage is not tracked",
      LIVE: "Storage attached",
      SNAPSHOT_READY: "Awaiting archive",
      SNAPSHOTTING: "Archiving",
      DELETE_PVC_READY: "Awaiting volume release",
      ARCHIVED: "Session archived",
      RESTORE_READY: "Awaiting restore",
      RESTORING: "Restoring",
      ERROR: "Storage error",
      PURGED: "Storage removed",
    },
    kind: {
      SNAPSHOT: "Archive",
      RESTORE: "Restore",
      DELETE_PVC: "Release volume",
    },
    step: {
      READY: "Queued",
      CLAIMED: "In progress",
      SUCCEEDED: "Completed",
      DEAD_LETTER: "Operator review required",
      CANCELLED: "Cancelled",
    },
    reason: {
      UNKNOWN: "Cause unknown. Send the task ID to the operator.",
      SESSION_ARCHIVE_SOURCE_INVALID: "Source files failed validation.",
      SESSION_ARCHIVE_OBJECT_WRITE_FAILED:
        "Could not write the archive to storage.",
      SESSION_ARCHIVE_OBJECT_READBACK_FAILED:
        "Could not verify the stored archive.",
      SESSION_ARCHIVE_OBJECT_DELETE_FAILED:
        "Could not delete the archive object.",
      SESSION_ARCHIVE_RESTORE_INVALID: "Restore validation failed.",
      SESSION_ARCHIVE_PVC_BUSY:
        "The volume is busy. Wait until it is released.",
      SESSION_ARCHIVE_PVC_MISSING: "The session volume was not found.",
      SESSION_ARCHIVE_PVC_REPLACED:
        "The volume was replaced. Verify its binding before restoring.",
      SESSION_ARCHIVE_KUBERNETES_UNAVAILABLE: "Check cluster connectivity.",
      SESSION_ARCHIVE_WORKER_FAILED:
        "Archive worker failed. Send the task ID to the operator.",
      SESSION_ARCHIVE_TIMEOUT: "The operation timed out.",
      SESSION_ARCHIVE_LEASE_EXPIRED:
        "The attempt lease expired. Verify the result.",
      SESSION_BECAME_ACTIVE: "Work in this session resumed.",
    },
  },
} satisfies Record<"ru" | "en", Labels>;
