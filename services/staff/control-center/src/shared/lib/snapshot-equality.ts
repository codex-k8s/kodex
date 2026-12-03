import { isRecord } from "./exact-object";

// Снимки API состоят из JSON-значений. Порядок полей объекта не меняет снимок, порядок элементов списка меняет.
export function sameSnapshotValue(
  current: unknown,
  incoming: unknown,
): boolean {
  if (Object.is(current, incoming)) return true;
  if (Array.isArray(current) && Array.isArray(incoming)) {
    return (
      current.length === incoming.length &&
      current.every((item, index) => sameSnapshotValue(item, incoming[index]))
    );
  }
  if (!isRecord(current) || !isRecord(incoming)) return false;
  const keys = Object.keys(current);
  return (
    keys.length === Object.keys(incoming).length &&
    keys.every(
      (key) =>
        Object.hasOwn(incoming, key) &&
        sameSnapshotValue(current[key], incoming[key]),
    )
  );
}

export function setSnapshotValue<T>(
  target: { value: T },
  incoming: T,
): boolean {
  if (sameSnapshotValue(target.value, incoming)) return false;
  target.value = incoming;
  return true;
}
