import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import { hasExactKeys, isRecord } from "@/shared/lib/exact-object";
import {
  isStableUpdateTag,
  isUpdateTag,
} from "@/shared/lib/release-update-tag";
import {
  decodeReleaseJSON,
  reportCandidate,
  schemaNames,
  sha256,
  validHeads,
  type BundleCheck,
} from "./release-bundle";
import { isSHA256, publisher } from "./release-bundle-policy";

export type VerifiedBundle = Extract<BundleCheck, { ok: true }>;
type Snapshot = Pick<VerifiedBundle["manifest"], "profile" | "schemaHeads"> & {
  tag: string | null;
};
export type Channel = "stable" | "rc";
type Selection = { channel: Channel; exact: boolean };
type Stage = { file?: File; receiptSHA256: string; lockSHA256: string };
type Comparison = Selection & {
  file?: File;
  expectedSHA256?: string;
  bundle?: VerifiedBundle;
  report?: ReleaseUpdateStatus;
  stage?: Stage;
};
type Outcome =
  | "SAME_SCHEMA_CANDIDATE"
  | "PROFILE_MISMATCH"
  | "INSTALLED_VERSION_UNKNOWN"
  | "SCHEMA_CHANGE_REQUIRES_PLAN"
  | "NO_NEWER_RELEASE";
export type InstallationCheck =
  | {
      ok: false;
      reason:
        | "snapshot"
        | "digest"
        | "read"
        | "channel"
        | "receipt"
        | "lock"
        | "selection"
        | "report"
        | "changed";
    }
  | {
      ok: true;
      snapshot: Snapshot;
      snapshotSHA256: string;
      matched: boolean;
      outcome?: Outcome;
      stagedAt?: string;
    };

function readSnapshot(bytes: ArrayBuffer): Snapshot | undefined {
  const value = decodeReleaseJSON(bytes, "snapshot");
  if (
    !isRecord(value) ||
    !hasExactKeys(value, [
      "profile",
      "schemaHeads",
      ...("tag" in value ? ["tag"] : []),
    ]) ||
    (value.tag != null && !isUpdateTag(value.tag)) ||
    (value.profile !== "web-only" && value.profile !== "web-with-mattermost") ||
    !validHeads(value.schemaHeads)
  )
    return;
  return {
    profile: value.profile,
    schemaHeads: value.schemaHeads,
    tag: value.tag ?? null,
  };
}

// Как в update-manifest.mjs, компоненты номера не ограничены точностью Number.
// Финальная версия старше любого RC того же номера.
function version(tag: string | null) {
  if (!tag) return;
  const match =
    /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-rc\.([1-9][0-9]*))?$/u.exec(
      tag,
    );
  if (!match) return;
  return [
    ...match.slice(1, 4).map(BigInt),
    match[4] ? 0n : 1n,
    BigInt(match[4] ?? "0"),
  ];
}

function assess(
  snapshot: Snapshot,
  candidate: VerifiedBundle["manifest"],
  exact: boolean,
): Outcome {
  if (exact) {
    if (snapshot.tag === candidate.tag) return "NO_NEWER_RELEASE";
  } else {
    const current = version(snapshot.tag),
      next = version(candidate.tag);
    if (!current || !next) return "INSTALLED_VERSION_UNKNOWN";
    const index = next.findIndex((value, i) => value !== current[i]);
    if (index < 0 || (next[index] ?? 0n) < (current[index] ?? 0n))
      return "NO_NEWER_RELEASE";
  }
  if (snapshot.profile !== candidate.profile) return "PROFILE_MISMATCH";
  if (
    schemaNames.some(
      (name) => snapshot.schemaHeads[name] !== candidate.schemaHeads[name],
    )
  )
    return "SCHEMA_CHANGE_REQUIRES_PLAN";
  return "SAME_SCHEMA_CANDIDATE";
}

function validFile(file: File | undefined, name: string): file is File {
  return Boolean(
    file && file.name === name && file.size > 0 && file.size <= 8192,
  );
}

function receiptTime(
  bytes: ArrayBuffer,
  snapshot: Snapshot,
  digest: string,
  bundle: VerifiedBundle,
  selection: Selection,
) {
  const receipt = decodeReleaseJSON(bytes, "receipt");
  if (!isRecord(receipt)) return;
  const { tag, sourceSHA, releaseLockSHA256 } = bundle.manifest;
  const expected: Record<string, string | null> = {
    schema: "kodex.update-stage/v1",
    channel: selection.channel,
    signerSHA256: publisher.sha256,
    installationSHA256: digest,
    currentTag: snapshot.tag,
    ...(selection.exact ? { selectedTag: tag } : {}),
    manifestSHA256: bundle.manifestSHA256,
    signatureSHA256: bundle.signatureSHA256,
  };
  if (
    !hasExactKeys(receipt, [
      ...Object.keys(expected),
      "candidate",
      "checkedAt",
    ]) ||
    Object.entries(expected).some(([key, value]) => receipt[key] !== value)
  )
    return;
  const { candidate, checkedAt } = receipt;
  if (
    !isRecord(candidate) ||
    !hasExactKeys(candidate, ["tag", "sourceSHA", "releaseLockSHA256"]) ||
    candidate.tag !== tag ||
    candidate.sourceSHA !== sourceSHA ||
    candidate.releaseLockSHA256 !== releaseLockSHA256 ||
    typeof checkedAt !== "string"
  )
    return;
  const stamp = Date.parse(checkedAt);
  if (
    Number.isFinite(stamp) &&
    stamp <= Date.now() &&
    new Date(stamp).toISOString() === checkedAt
  )
    return checkedAt;
}

// Локальная сверка не выпускает квитанцию и не передаёт lock рендереру.
// Имена и хеши от оператора проверяются независимо от содержимого квитанции.
export async function checkInstallation(
  input: Comparison,
): Promise<InstallationCheck> {
  const { file, bundle, stage, report, channel, exact } = input;
  if (!validFile(file, "installation-release.json"))
    return { ok: false, reason: "snapshot" };
  try {
    const bytes = await file.arrayBuffer();
    if (bytes.byteLength !== file.size) return { ok: false, reason: "read" };
    const snapshotSHA256 = await sha256(bytes);
    const matched = Boolean(input.expectedSHA256);
    if (matched && input.expectedSHA256 !== snapshotSHA256)
      return { ok: false, reason: "digest" };
    const snapshot = readSnapshot(bytes);
    if (!snapshot) return { ok: false, reason: "snapshot" };
    const inspected = { ok: true, snapshot, snapshotSHA256, matched } as const;
    if (
      report &&
      (!reportCandidate(report) ||
        (report.currentTag ?? null) !== snapshot.tag ||
        report.channel !== channel)
    )
      return { ok: false, reason: "report" };
    if (!bundle) return stage ? { ok: false, reason: "selection" } : inspected;
    const { manifest } = bundle;
    if (
      !["stable", "rc"].includes(channel) ||
      (channel === "stable"
        ? !isStableUpdateTag(manifest.tag)
        : !exact && !version(manifest.tag))
    )
      return { ok: false, reason: "channel" };
    const outcome = assess(snapshot, manifest, exact);
    if (
      report &&
      (report.candidateTag !== manifest.tag || report.status !== outcome)
    )
      return { ok: false, reason: "report" };
    if (!stage) return { ...inspected, outcome };
    if (outcome !== "SAME_SCHEMA_CANDIDATE")
      return { ok: false, reason: "selection" };
    if (
      !isSHA256(stage.lockSHA256) ||
      stage.lockSHA256 !== manifest.releaseLockSHA256
    )
      return { ok: false, reason: "lock" };
    if (
      !validFile(stage.file, "stage-receipt.json") ||
      !isSHA256(stage.receiptSHA256)
    )
      return { ok: false, reason: "receipt" };
    const receiptBytes = await stage.file.arrayBuffer();
    if (
      receiptBytes.byteLength !== stage.file.size ||
      (await sha256(receiptBytes)) !== stage.receiptSHA256
    )
      return { ok: false, reason: "receipt" };
    const stagedAt = receiptTime(
      receiptBytes,
      snapshot,
      snapshotSHA256,
      bundle,
      input,
    );
    if (!stagedAt) return { ok: false, reason: "receipt" };
    if ((await sha256(await file.arrayBuffer())) !== snapshotSHA256)
      return { ok: false, reason: "changed" };
    if (
      report &&
      (!reportCandidate(report) ||
        Date.parse(report.checkedAt ?? "") !== Date.parse(stagedAt))
    )
      return { ok: false, reason: "report" };
    return { ...inspected, outcome, stagedAt };
  } catch {
    return { ok: false, reason: "read" };
  }
}
