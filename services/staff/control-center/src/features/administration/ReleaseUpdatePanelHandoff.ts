import {
  matchingSchemas,
  releaseLockLimit,
  sha256,
  verifyReleaseBundle,
  type BundleCheck,
} from "./release-bundle";
import { isSHA256, type ReleaseImage } from "./release-bundle-policy";
import type {
  InstallationCheck,
  VerifiedBundle,
} from "./ReleaseUpdatePanelComparison";

export type InspectedSnapshot = Extract<InstallationCheck, { ok: true }>;
type Previous = {
  files: readonly File[];
  sourceSHA: string;
  lockSHA256: string;
  snapshot: InspectedSnapshot["snapshot"];
  candidate: VerifiedBundle;
};
export type PreviousCheck =
  | BundleCheck
  | { ok: false; reason: "previousPin" | "previousSnapshot" | "sameTag" };

// Снимок не содержит коммит и SHA-256 lock. Их подтверждает оператор отдельно
// по сохранённой декларации установки. Подпись и состав сверяем как у кандидата.
export async function verifyPreviousRelease({
  files,
  sourceSHA,
  lockSHA256,
  snapshot,
  candidate,
}: Previous): Promise<PreviousCheck> {
  if (!snapshot.tag) return { ok: false, reason: "previousSnapshot" };
  if (!isSHA256(lockSHA256)) return { ok: false, reason: "previousPin" };
  const previous = await verifyReleaseBundle(files, snapshot.tag, sourceSHA);
  if (!previous.ok) return previous;
  const { manifest } = previous;
  if (manifest.releaseLockSHA256 !== lockSHA256)
    return { ok: false, reason: "previousPin" };
  if (
    manifest.profile !== snapshot.profile ||
    !matchingSchemas(manifest.schemaHeads, snapshot.schemaHeads)
  )
    return { ok: false, reason: "previousSnapshot" };
  if (
    manifest.tag === candidate.manifest.tag &&
    manifest.releaseLockSHA256 !== candidate.manifest.releaseLockSHA256
  )
    return { ok: false, reason: "sameTag" };
  return previous;
}

// verify-stage выбирает имя выходного файла на узле оператора. В браузере проверяем
// только совпадение байтов с подписанным lock. Происхождение файла и режим доступа
// файловый API браузера не подтверждает.
export async function verifyOutputLock(
  file: File | undefined,
  expectedSHA256: string,
) {
  if (!file || file.size < 1 || file.size > releaseLockLimit)
    return "outputSize";
  try {
    const bytes = await file.arrayBuffer();
    if (bytes.byteLength !== file.size) return "read";
    return (await sha256(bytes)) === expectedSHA256
      ? "matched"
      : "outputMismatch";
  } catch {
    return "read";
  }
}

// Фиксированный состав и порядок проверены на обоих входах по images.json.
// Смена пути при одном и том же дайджесте важна для доступности на узлах.
export function compareImages(
  candidate: readonly ReleaseImage[],
  previous?: readonly ReleaseImage[],
) {
  return candidate.map((release, index) => {
    const prior = previous?.[index];
    return { release, prior, change: imageChange(prior, release) };
  });
}

function imageChange(
  previous: ReleaseImage | undefined,
  release: ReleaseImage,
) {
  if (!previous) return "listed";
  if (previous.digest !== release.digest) return "digestChanged";
  if (previous.pullRef !== release.pullRef) return "refChanged";
  if (
    previous.payloadSHA256 !== release.payloadSHA256 ||
    previous.sourceSHA256 !== release.sourceSHA256
  )
    return "inputsChanged";
  return "unchanged";
}
