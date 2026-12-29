import * as sdk from "@/shared/api/generated/openapi/sdk.gen";
import type {
  ManagedConfiguration,
  IntegrationDefinitionGitSourceInput,
} from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { etag, idempotencyKey, mutateWithRetry } from "@/shared/api/mutation";
import { unwrap } from "@/shared/api/problem";
import {
  previewPackagePin,
  validGitPackagePin,
  validGitText,
  validGitRef,
  matchesPublishedPackage,
  type GitPackagePin,
} from "./git-package";

export const gitSourceRecoveryKey = "kodex.configuration.git-source-attempts";
export interface GitSourceAttempt {
  configurationRef: string;
  version: number;
  kind: "ROLE_IMAGE" | "INTEGRATION_DEFINITION";
  action: "CONFIGURE" | "REFRESH" | "APPLY";
  key: string;
  input?: IntegrationDefinitionGitSourceInput;
  previewRef?: string;
  previewCommit?: string;
  packagePin?: GitPackagePin;
}
type RecoveryStorage = Pick<Storage, "getItem" | "setItem" | "removeItem">;
function validInput(
  value: unknown,
): value is IntegrationDefinitionGitSourceInput {
  if (!value || typeof value !== "object") return false;
  const input = value as Partial<IntegrationDefinitionGitSourceInput>;
  const extra = input.previewOnly === true ? ",previewOnly" : "";
  const catalog = input.catalogRef === undefined ? "" : "catalogRef,";
  if (
    catalog &&
    (!input.previewOnly ||
      input.contentFormat !== "JSON" ||
      !validGitRef(input.catalogRef) ||
      !input.catalogRef.startsWith("mcswork_"))
  )
    return false;
  return (
    Object.keys(input).sort().join(",") ===
      `${catalog}connectionRef,contentFormat,expectedConnectionVersion,path${extra},refName,repositoryRef` &&
    (!input.previewOnly || /^[a-f0-9]{40}$/.test(input.refName ?? "")) &&
    validGitRef(input.connectionRef) &&
    Number.isSafeInteger(input.expectedConnectionVersion) &&
    (input.expectedConnectionVersion ?? 0) > 0 &&
    validGitText(input.repositoryRef, 256) &&
    validGitText(input.refName, 256) &&
    validGitText(input.path, 512) &&
    ["JSON", "YAML"].includes(input.contentFormat ?? "")
  );
}
function validAttempt(value: unknown): value is GitSourceAttempt {
  if (!value || typeof value !== "object") return false;
  const attempt = value as Partial<GitSourceAttempt>;
  const keys =
    attempt.action === "CONFIGURE"
      ? "action,configurationRef,input,key,kind,version"
      : attempt.action === "APPLY"
        ? attempt.packagePin === undefined
          ? "action,configurationRef,key,kind,previewCommit,previewRef,version"
          : "action,configurationRef,key,kind,packagePin,previewCommit,previewRef,version"
        : "action,configurationRef,key,kind,version";
  return (
    Object.keys(attempt).sort().join(",") === keys &&
    validGitRef(attempt.configurationRef) &&
    Number.isSafeInteger(attempt.version) &&
    (attempt.version ?? 0) > 0 &&
    ["ROLE_IMAGE", "INTEGRATION_DEFINITION"].includes(attempt.kind ?? "") &&
    typeof attempt.key === "string" &&
    /^[0-9a-f-]{36}$/.test(attempt.key) &&
    (attempt.action === "CONFIGURE"
      ? validInput(attempt.input) &&
        (!attempt.input.previewOnly ||
          attempt.kind === "INTEGRATION_DEFINITION")
      : attempt.action === "REFRESH" ||
        (attempt.action === "APPLY" &&
          attempt.kind === "INTEGRATION_DEFINITION" &&
          validGitRef(attempt.previewRef) &&
          attempt.previewRef.startsWith("mcswork_") &&
          (attempt.packagePin === undefined ||
            (validGitPackagePin(attempt.packagePin) &&
              attempt.packagePin.refName === attempt.previewCommit)) &&
          /^[a-f0-9]{40}$/.test(attempt.previewCommit ?? "")))
  );
}
function attempts(storage: RecoveryStorage): GitSourceAttempt[] {
  const raw = storage.getItem(gitSourceRecoveryKey);
  const result: unknown = raw ? JSON.parse(raw) : [];
  if (
    !Array.isArray(result) ||
    result.length > 20 ||
    !result.every(validAttempt) ||
    new Set(result.map((item) => item.configurationRef)).size !== result.length
  )
    throw new Error("Invalid Git source recovery metadata");
  return result;
}
export function pendingGitSource(
  ref: string,
  storage: RecoveryStorage,
): GitSourceAttempt | undefined {
  return attempts(storage).find((item) => item.configurationRef === ref);
}
export function rememberGitSource(
  attempt: GitSourceAttempt,
  storage: RecoveryStorage,
): void {
  if (!validAttempt(attempt))
    throw new Error("Invalid Git source mutation intent");
  const current = attempts(storage);
  const previous = current.find(
    (item) => item.configurationRef === attempt.configurationRef,
  );
  if (previous && JSON.stringify(previous) !== JSON.stringify(attempt))
    throw new Error("Git source mutation intent changed");
  if (!previous) {
    if (current.length >= 20)
      throw new Error("Git source recovery limit reached");
    current.push(attempt);
    storage.setItem(gitSourceRecoveryKey, JSON.stringify(current));
  }
}
export function forgetGitSource(
  attempt: GitSourceAttempt,
  storage: RecoveryStorage,
): void {
  const current = attempts(storage).filter(
    (item) =>
      item.configurationRef !== attempt.configurationRef ||
      item.key !== attempt.key,
  );
  if (current.length)
    storage.setItem(gitSourceRecoveryKey, JSON.stringify(current));
  else storage.removeItem(gitSourceRecoveryKey);
}
export function prepareGitSource(
  configuration: ManagedConfiguration,
  input?: IntegrationDefinitionGitSourceInput,
): GitSourceAttempt {
  if (
    configuration.kind !== "ROLE_IMAGE" &&
    configuration.kind !== "INTEGRATION_DEFINITION"
  )
    throw new Error("Unsupported Git source configuration kind");
  const attempt: GitSourceAttempt = {
    configurationRef: configuration.ref,
    version: configuration.version,
    kind: configuration.kind,
    action: input ? "CONFIGURE" : "REFRESH",
    key: idempotencyKey(),
    ...(input ? { input: structuredClone(input) } : {}),
  };
  if (!validAttempt(attempt))
    throw new Error("Invalid Git source mutation intent");
  return attempt;
}
export function prepareGitSourceApply(
  configuration: ManagedConfiguration,
): GitSourceAttempt {
  const preview = configuration.gitSource?.preview;
  const packagePin = previewPackagePin(configuration);
  if (!preview || !packagePin)
    throw new Error("Git source preview is no longer current");
  const attempt: GitSourceAttempt = {
    configurationRef: configuration.ref,
    version: configuration.version,
    kind: "INTEGRATION_DEFINITION",
    action: "APPLY",
    key: idempotencyKey(),
    previewRef: preview.ref,
    previewCommit: preview.commitSha,
    packagePin,
  };
  if (configuration.kind !== attempt.kind || !validAttempt(attempt))
    throw new Error("Invalid Git source preview intent");
  return attempt;
}

export async function executeGitSource(
  attempt: GitSourceAttempt,
  signal: AbortSignal,
  current?: ManagedConfiguration,
) {
  signal.throwIfAborted();
  if (!validAttempt(attempt))
    throw new Error("Invalid Git source mutation intent");
  // Для сохранённого до обновления запроса старый ключ можно использовать
  // только при наличии того же проверенного предпросмотра в текущей истории.
  let pin = attempt.packagePin;
  if (
    attempt.action === "APPLY" &&
    (!pin || current?.version === attempt.version)
  ) {
    if (
      !current ||
      current.ref !== attempt.configurationRef ||
      current.version !== attempt.version ||
      current.gitSource?.preview?.ref !== attempt.previewRef ||
      current.gitSource?.preview?.commitSha !== attempt.previewCommit
    )
      throw new Error("Git source preview is no longer current");
    const reviewed = previewPackagePin(current);
    if (!reviewed || (pin && JSON.stringify(reviewed) !== JSON.stringify(pin)))
      throw new Error("Git source preview is no longer current");
    pin = reviewed;
  }
  const data = (
    await mutateWithRetry(
      (headers) => {
        const options = {
          path: { configurationRef: attempt.configurationRef },
          headers: { ...headers, "If-Match": etag(attempt.version) },
          signal: requestSignal(signal),
        };
        if (attempt.action === "APPLY" && attempt.previewRef)
          return sdk.applyIntegrationDefinitionGitSourcePreview({
            ...options,
            path: { ...options.path, previewRef: attempt.previewRef },
          });
        if (attempt.action === "REFRESH")
          return attempt.kind === "ROLE_IMAGE"
            ? sdk.refreshRoleImageGitSource(options)
            : sdk.refreshIntegrationDefinitionGitSource(options);
        if (!attempt.input) throw new Error("Git source input is missing");
        return attempt.kind === "ROLE_IMAGE"
          ? sdk.configureRoleImageGitSource({ ...options, body: attempt.input })
          : sdk.configureIntegrationDefinitionGitSource({
              ...options,
              body: attempt.input,
            });
      },
      attempt.version,
      attempt.key,
    )
  ).data;
  signal.throwIfAborted();
  const source = data.gitSource;
  const validTransition =
    attempt.action === "APPLY"
      ? !!pin &&
        !!attempt.previewCommit &&
        matchesPublishedPackage(data, pin, attempt.previewCommit)
      : attempt.input?.previewOnly
        ? data.managedBy === "UI" &&
          source?.state === "QUEUED" &&
          source.previewConfigurationVersion === data.version &&
          source.refName === attempt.input.refName &&
          source.connectionRef === attempt.input.connectionRef &&
          source.repositoryRef === attempt.input.repositoryRef &&
          source.path === attempt.input.path
        : data.managedBy === "GIT" && source?.state === "QUEUED";
  if (
    data.ref !== attempt.configurationRef ||
    data.kind !== attempt.kind ||
    data.version <= attempt.version ||
    !validTransition
  )
    throw new Error("Git source receipt mismatch");
  return data;
}
export async function gitSourceConnections(
  query: string,
  pageToken: string | undefined,
  signal: AbortSignal,
  pageSize = 30,
) {
  return (
    await unwrap(
      sdk.listIntegrationConnections({
        query: { query, pageToken, pageSize },
        signal: requestSignal(signal),
        cache: "no-store",
      }),
    )
  ).data;
}
export async function gitSourceConnection(
  connectionRef: string,
  signal: AbortSignal,
) {
  const result = (
    await unwrap(
      sdk.getIntegrationConnection({
        path: { connectionRef },
        signal: requestSignal(signal),
        cache: "no-store",
      }),
    )
  ).data;
  if (
    result.ref !== connectionRef ||
    !Number.isSafeInteger(result.version) ||
    result.version < 1
  )
    throw new Error("Git source connection readback mismatch");
  return result;
}
