import { catalogPath, validCatalogEntries } from "./integration-catalog";
import type {
  ManagedConfiguration,
  ManagedConfigurationGitSource,
  ManagedConfigurationRevision,
  ManagedConfigurationSummary,
} from "@/shared/api/generated/openapi/types.gen";

// Разные файлы одного коммита могут объявлять один адаптер одной версии.
// Для сверки достаточно координат и контрольных сумм без байтов пакета.
export type GitPackagePin = Pick<
  ManagedConfigurationGitSource,
  | "ref"
  | "generation"
  | "connectionRef"
  | "providerKey"
  | "repositoryRef"
  | "path"
  | "refName"
> & {
  rawContentSha256: string;
  canonicalContentSha256: string;
};

function validDigest(value: unknown): value is string {
  return typeof value === "string" && /^[a-f0-9]{64}$/.test(value);
}
export function validGitRef(value: unknown): value is string {
  return typeof value === "string" && /^[A-Za-z0-9_-]{1,128}$/.test(value);
}
export function validGitText(value: unknown, length: number): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    !/[\r\n\\]/.test(value) &&
    !value.includes("\0") &&
    new TextEncoder().encode(value).length <= length
  );
}

export function validGitPackagePin(
  pin: GitPackagePin | undefined,
): pin is GitPackagePin {
  return (
    !!pin &&
    Object.keys(pin).sort().join(",") ===
      "canonicalContentSha256,connectionRef,generation,path,providerKey,rawContentSha256,ref,refName,repositoryRef" &&
    Number.isSafeInteger(pin.generation) &&
    pin.generation > 0 &&
    ["github", "gitlab"].includes(pin.providerKey) &&
    validGitRef(pin.ref) &&
    validGitRef(pin.connectionRef) &&
    validGitText(pin.repositoryRef, 256) &&
    validGitText(pin.path, 512) &&
    pin.path
      .split("/")
      .every((part) => part !== "" && part !== "." && part !== "..") &&
    validGitText(pin.refName, 256) &&
    validDigest(pin.rawContentSha256) &&
    validDigest(pin.canonicalContentSha256)
  );
}

function packagePin(
  source: ManagedConfigurationGitSource,
  rawContentSha256: string,
  canonicalContentSha256: string,
): GitPackagePin {
  const {
    ref,
    generation,
    connectionRef,
    providerKey,
    repositoryRef,
    path,
    refName,
  } = source;
  return {
    ref,
    generation,
    connectionRef,
    providerKey,
    repositoryRef,
    path,
    refName,
    rawContentSha256,
    canonicalContentSha256,
  };
}

export function previewPackagePin(
  configuration: ManagedConfiguration,
): GitPackagePin | undefined {
  const source = configuration.gitSource;
  const preview = source?.preview;
  if (
    !preview ||
    configuration.kind !== "INTEGRATION_DEFINITION" ||
    configuration.managedBy !== "UI" ||
    configuration.archived ||
    source.state !== "PREVIEW_READY" ||
    source.previewConfigurationVersion !== configuration.version ||
    source.refName !== preview.commitSha ||
    !/^[a-f0-9]{40}$/.test(preview.commitSha) ||
    !/^mcswork_[A-Za-z0-9_-]+$/.test(preview.ref)
  )
    return;
  if (source.path === catalogPath) return;
  if (
    source.catalog &&
    (!validCatalogEntries(source.catalog.entries) ||
      source.catalog.commitSha !== source.refName ||
      !source.catalog.entries.some(
        (entry) =>
          entry.path === source.path &&
          entry.key === preview.packageKey &&
          entry.version === preview.packageVersion &&
          entry.sha256 === preview.rawContentSha256,
      ))
  )
    return;
  const pin = packagePin(
    source,
    preview.rawContentSha256,
    preview.canonicalContentSha256,
  );
  if (validGitPackagePin(pin)) return pin;
}

export function matchesPublishedPackage(
  configuration: ManagedConfigurationSummary,
  pin: GitPackagePin,
  commit: string,
): boolean {
  const source = configuration.gitSource;
  const revision = configuration.currentRevision;
  return (
    configuration.kind === "INTEGRATION_DEFINITION" &&
    !configuration.archived &&
    configuration.managedBy === "GIT" &&
    source?.state === "READY" &&
    configuration.source === source.ref &&
    configuration.sourceRevision === commit &&
    source.acceptedCommitSha === commit &&
    !!source.acceptedRevisionRef &&
    revision?.ref === source.acceptedRevisionRef &&
    revision.state === "PUBLISHED" &&
    source.ref === pin.ref &&
    source.generation === pin.generation &&
    source.connectionRef === pin.connectionRef &&
    source.providerKey === pin.providerKey &&
    source.repositoryRef === pin.repositoryRef &&
    source.path === pin.path &&
    source.refName === pin.refName &&
    source.acceptedContentSha256 === pin.rawContentSha256 &&
    revision.digest === pin.canonicalContentSha256
  );
}

// Отдельная команда привязки потребителя не меняет ни исходник, ни владельца Git.
export function sameBindingSource(
  selected: ManagedConfiguration,
  fresh: ManagedConfiguration,
  revision: ManagedConfigurationRevision,
): boolean {
  if (selected.managedBy === "UI") return fresh.managedBy === "UI";
  const source = selected.gitSource;
  if (
    !source?.acceptedContentSha256 ||
    !source.acceptedCommitSha ||
    !/^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(source.acceptedCommitSha) ||
    source.acceptedRevisionRef !== revision.ref
  )
    return false;
  const pin = packagePin(source, source.acceptedContentSha256, revision.digest);
  return (
    validGitPackagePin(pin) &&
    matchesPublishedPackage(selected, pin, source.acceptedCommitSha) &&
    matchesPublishedPackage(fresh, pin, source.acceptedCommitSha)
  );
}
