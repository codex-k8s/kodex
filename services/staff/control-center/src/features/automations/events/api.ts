import { requestSignal } from "@/shared/api/client";
import * as api from "@/shared/api/generated/openapi/sdk.gen";
import type {
  AutomationAction,
  AutomationDefinition,
  AutomationEvent,
  AutomationReceiver,
  AutomationRule,
  TestAutomationReceiverInput,
} from "@/shared/api/generated/openapi/types.gen";
import { mutate, csrfToken } from "@/shared/api/mutation";
import { AppProblem, unwrap } from "@/shared/api/problem";
import { mutationHeaders, versionedHeaders } from "../api";
import { canonicalJson } from "../model";
import { definition, editRule } from "./definition";
import { previewReasons, type RuleForm, type RuleDecision } from "./form";
import { type Registration, type SigningMaterial } from "./signing";

const pageSize = 30;
function mismatch(): never {
  throw new AppProblem({
    status: 502,
    code: "AUTOMATION_READBACK_MISMATCH",
    retryable: false,
    kind: "unavailable",
  });
}
function scoped<T extends AutomationRule | AutomationReceiver>(
  item: T,
  projectRef: string,
) {
  if (
    !projectRef ||
    item.projectRef !== projectRef ||
    !item.ref ||
    !Number.isSafeInteger(item.version) ||
    item.version < 1 ||
    !Array.isArray(item.nextActions) ||
    "signingKey" in item ||
    "bearerToken" in item
  )
    mismatch();
  return item;
}

export async function listRules(
  projectRef: string,
  pageToken: string,
  signal: AbortSignal,
) {
  const page = (
    await unwrap(
      api.listAutomationRules({
        path: { projectRef },
        query: { pageSize, ...(pageToken ? { pageToken } : {}) },
        signal: requestSignal(signal),
      }),
    )
  ).data;
  for (const item of page.items) scoped(item, projectRef);
  return page;
}
export async function readRule(
  projectRef: string,
  ruleRef: string,
  signal?: AbortSignal,
) {
  const rule = scoped(
    (
      await unwrap(
        api.getAutomationRule({
          path: { projectRef, ruleRef },
          signal: requestSignal(signal),
        }),
      )
    ).data,
    projectRef,
  );
  if (rule.ref !== ruleRef) mismatch();
  return rule;
}
export async function revisions(
  projectRef: string,
  ruleRef: string,
  pageToken: string,
  signal: AbortSignal,
) {
  return (
    await unwrap(
      api.listAutomationRevisions({
        path: { projectRef, ruleRef },
        query: { pageSize, ...(pageToken ? { pageToken } : {}) },
        signal: requestSignal(signal),
      }),
    )
  ).data;
}
export async function events(
  projectRef: string,
  ruleRef: string,
  runRef: string,
  pageToken: string,
  signal: AbortSignal,
) {
  const page = (
    await unwrap(
      api.listAutomationEvents({
        path: { projectRef },
        query: {
          pageSize,
          ...(pageToken ? { pageToken } : {}),
          ...(ruleRef ? { ruleRef } : {}),
          ...(runRef ? { runRef } : {}),
        },
        signal: requestSignal(signal),
      }),
    )
  ).data;
  if (ruleRef && page.items.some((item) => item.ruleRef !== ruleRef))
    mismatch();
  return page;
}
export async function listReceivers(
  projectRef: string,
  pageToken: string,
  signal?: AbortSignal,
) {
  const page = (
    await unwrap(
      api.listAutomationReceivers({
        path: { projectRef },
        query: { pageSize, ...(pageToken ? { pageToken } : {}) },
        signal: requestSignal(signal),
      }),
    )
  ).data;
  for (const item of page.items) scoped(item, projectRef);
  return page;
}

export async function previewRule(
  projectRef: string,
  form: RuleForm,
  sampleJson: string,
  signal: AbortSignal,
): Promise<RuleDecision[]> {
  const rule = definition(form);
  const { decisions } = (
    await unwrap(
      api.previewAutomationRule({
        path: { projectRef },
        body: { rule, sampleJson },
        headers: { "X-CSRF-Token": csrfToken() },
        signal: requestSignal(signal),
      }),
    )
  ).data;
  if (decisions.length !== rule.routing.branches.length) mismatch();
  return decisions.map((item, index) => {
    const reason = previewReasons.find((code) => code === item.reason);
    if (
      !reason ||
      item.key !== rule.routing.branches[index]?.key ||
      (reason !== "SELECTED" && item.inputJson)
    )
      mismatch();
    return {
      key: item.key,
      reason,
      field: item.field,
      inputJson: item.inputJson,
    };
  });
}
function sameDefinition(
  left: AutomationDefinition,
  right: AutomationDefinition,
) {
  return (
    canonicalJson(definition(editRule(left))) ===
    canonicalJson(definition(editRule(right)))
  );
}
function pathFor(rule: AutomationRule) {
  return { projectRef: rule.projectRef, ruleRef: rule.ref };
}
async function verifyRule(
  projectRef: string,
  mutated: AutomationRule,
  previous?: AutomationRule,
) {
  scoped(mutated, projectRef);
  if (
    previous &&
    (previous.ref !== mutated.ref || previous.version >= mutated.version)
  )
    mismatch();
  const current = await readRule(projectRef, mutated.ref);
  if (
    current.state !== mutated.state ||
    current.version !== mutated.version ||
    current.currentRevision?.digest !== mutated.currentRevision?.digest
  )
    mismatch();
  return current;
}
export async function saveRule(
  projectRef: string,
  form: RuleForm,
  current?: AutomationRule,
) {
  const body = definition(form);
  if (current) scoped(current, projectRef);
  const mutation = current
    ? await mutate(
        (headers) =>
          api.saveAutomationDraft({
            path: pathFor(current),
            body,
            headers: versionedHeaders(headers),
            signal: requestSignal(),
          }),
        current.version,
      )
    : await mutate((headers) =>
        api.createAutomationRule({
          path: { projectRef },
          body,
          headers: mutationHeaders(headers),
          signal: requestSignal(),
        }),
      );
  const result = await verifyRule(projectRef, mutation.data, current);
  if (
    !result.draft ||
    result.state !== (current?.state ?? "DRAFT") ||
    !sameDefinition(result.draft, body) ||
    result.currentRevision?.digest !== current?.currentRevision?.digest
  )
    mismatch();
  return result;
}

const commands = {
  PUBLISH: api.publishAutomationRule,
  PAUSE: api.pauseAutomationRule,
  RESUME: api.resumeAutomationRule,
  ARCHIVE: api.archiveAutomationRule,
};
export type RuleCommand = keyof typeof commands;
export async function commandRule(rule: AutomationRule, command: RuleCommand) {
  const mutation = await mutate(
    (headers) =>
      commands[command]({
        path: pathFor(rule),
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    rule.version,
  );
  const result = await verifyRule(rule.projectRef, mutation.data, rule);
  if (
    result.state !==
    {
      PUBLISH: rule.state === "PAUSED" ? "PAUSED" : "ACTIVE",
      PAUSE: "PAUSED",
      RESUME: "ACTIVE",
      ARCHIVE: "ARCHIVED",
    }[command]
  )
    mismatch();
  if (
    command === "PUBLISH" &&
    (!result.currentRevision ||
      !rule.draft ||
      !sameDefinition(result.currentRevision.rule, rule.draft))
  )
    mismatch();
  return result;
}
export async function restoreRule(rule: AutomationRule, name: string) {
  const mutation = await mutate(
    (headers) =>
      api.restoreAutomationRule({
        path: pathFor(rule),
        body: { name },
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    rule.version,
  );
  const copy = await verifyRule(rule.projectRef, mutation.data);
  if (copy.ref === rule.ref || copy.name !== name) mismatch();
  return copy;
}
export async function rotateKey(rule: AutomationRule, keys: SigningMaterial) {
  const mutation = await mutate(
    (headers) =>
      api.rotateAutomationKey({
        path: pathFor(rule),
        body: { signingKey: keys.signingKey },
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    rule.version,
  );
  return verifyRule(rule.projectRef, mutation.data, rule);
}

function receiverPath(item: AutomationReceiver) {
  return { projectRef: item.projectRef, receiverRef: item.ref };
}
export async function saveReceiver(
  projectRef: string,
  registration: Registration,
  keys: SigningMaterial,
  item?: AutomationReceiver,
) {
  if (item) scoped(item, projectRef);
  const body = { ...registration, ...keys };
  const mutation = item
    ? await mutate(
        (headers) =>
          api.updateAutomationReceiver({
            path: receiverPath(item),
            body,
            headers: versionedHeaders(headers),
            signal: requestSignal(),
          }),
        item.version,
      )
    : await mutate((headers) =>
        api.createAutomationReceiver({
          path: { projectRef },
          body,
          headers: mutationHeaders(headers),
          signal: requestSignal(),
        }),
      );
  const result = scoped(mutation.data, projectRef);
  if (
    (item && (item.ref !== result.ref || item.version >= result.version)) ||
    result.authScheme !== registration.authScheme ||
    result.path !== registration.path ||
    result.origin !== registration.origin ||
    result.idempotent !== registration.idempotent ||
    result.name !== registration.name
  )
    mismatch();
  return result;
}
export async function enableReceiver(item: AutomationReceiver) {
  const mutation = await mutate(
    (headers) =>
      api.setAutomationReceiverEnabled({
        path: receiverPath(item),
        body: { enabled: !item.enabled },
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    item.version,
  );
  const result = scoped(mutation.data, item.projectRef);
  if (
    result.ref !== item.ref ||
    item.version >= result.version ||
    result.enabled === item.enabled
  )
    mismatch();
  return result;
}
export async function sendTest(
  item: AutomationReceiver,
  body: TestAutomationReceiverInput,
) {
  const result = await mutate(
    (headers) =>
      api.testAutomationReceiver({
        path: receiverPath(item),
        body,
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    item.version,
  );
  if (result.data.ruleRef !== body.ruleRef) mismatch();
  return result.data;
}
export async function retryBranch(
  projectRef: string,
  action: AutomationAction,
) {
  const result = await mutate(
    (headers) =>
      api.retryAutomationAction({
        path: { projectRef, actionRef: action.ref },
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    action.version,
  );
  if (!result.data.actions.some((item) => item.ref === action.ref)) mismatch();
  return result.data;
}
export async function changeEvent(
  projectRef: string,
  item: AutomationEvent,
  action: "CANCEL" | "REPROCESS",
) {
  const command =
    action === "CANCEL"
      ? api.cancelAutomationEvent
      : api.reprocessAutomationEvent;
  const result = await mutate(
    (headers) =>
      command({
        path: { projectRef, eventRef: item.ref },
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    item.version,
  );
  if (
    result.data.ruleRef !== item.ruleRef ||
    (action === "CANCEL") !== (result.data.ref === item.ref)
  )
    mismatch();
  return result.data;
}
