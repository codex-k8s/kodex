import {
  getRun,
  getRunModelInputs,
  listRunEvents,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  AgentRuntimeConfiguration,
  ModelInputSnapshot,
  Run,
  RunEvent,
  RunInput,
  RuntimeRevisionDiff,
} from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { asProblem, type AppProblem, unwrap } from "@/shared/api/problem";
import { loadRuntimeRevisionDiff } from "@/features/runs/runtime-revision-diff";

export function fixedModelAccount(configuration: AgentRuntimeConfiguration) {
  const { mode, accountCandidates } = configuration.providerPolicy;
  const account = accountCandidates[0];
  return mode === "FIXED" &&
    accountCandidates.length === 1 &&
    account &&
    !account.runtimeProfileRef &&
    account.providerDefinitionKey === configuration.provider
    ? account.accountRef
    : undefined;
}

export function modelTestInput(
  projectRef: string,
  configuration: AgentRuntimeConfiguration,
  title: string,
): RunInput {
  return {
    projectRef,
    targetRef: configuration.agentRef,
    targetType: "AGENT",
    expectedAgentRuntimeConfigurationRef: configuration.ref,
    title,
    task: "Model connection check: reply with OK. Do not use any tools, files or external actions.",
  };
}

export function matchesModelRequest(
  run: Run,
  configuration: AgentRuntimeConfiguration,
  revision: RuntimeRevisionDiff,
  events: RunEvent[],
  snapshots: ModelInputSnapshot[],
): boolean {
  const { current, previous, changes } = revision;
  if (
    run.state !== "SUCCEEDED" ||
    !fixedModelAccount(configuration) ||
    previous ||
    current.attempt !== run.attempt ||
    current.runRef !== run.ref ||
    current.sessionRef !== run.sessionRef ||
    !current.turnRef ||
    run.target.type !== "AGENT" ||
    run.target.ref !== configuration.agentRef
  )
    return false;
  const component = (
    key: RuntimeRevisionDiff["changes"][number]["component"],
  ) => changes.find((change) => change.component === key)?.current;
  const config = component("RUNTIME_CONFIGURATION");
  const policy = component("PROVIDER_POLICY");
  if (component("PROVIDER")?.ref !== "opencode") return false;
  // Снимок хранит native ID провайдера, профиль хранит ключ подключения.
  // Их связывает редакция исполнения с закреплённой политикой аккаунта.
  const requestRefs = new Set(
    snapshots
      .filter(
        (snapshot) =>
          snapshot.status === "CAPTURED" &&
          snapshot.phase === "NORMAL" &&
          snapshot.kind === "primary" &&
          snapshot.runtimeRevisionRef === current.ref &&
          snapshot.sessionRef === current.sessionRef &&
          snapshot.turnRef === current.turnRef &&
          snapshot.model === configuration.model &&
          snapshot.provider.trim().length > 0 &&
          /^request_[a-f0-9]{48}$/.test(snapshot.requestRef),
      )
      .map((snapshot) => snapshot.requestRef),
  );
  return (
    config?.ref === configuration.ref &&
    config.version === configuration.version &&
    config.digest === configuration.digest &&
    policy?.ref === configuration.providerPolicy.ref &&
    policy.version === configuration.providerPolicy.version &&
    policy.digest === configuration.providerPolicy.digest &&
    component("RUNTIME_PROFILE")?.ref === configuration.runtimeProfileRef &&
    component("MODEL")?.ref === configuration.model &&
    events.some(
      ({ runRef, modelMeasurement, execution }) =>
        runRef === run.ref &&
        execution?.runRef === run.ref &&
        execution.sessionRef === current.sessionRef &&
        execution.turnRef === current.turnRef &&
        execution.attempt === current.attempt &&
        modelMeasurement?.source === "HTTP_REQUEST" &&
        modelMeasurement.phase === "NORMAL" &&
        modelMeasurement.outcome === "COMPLETED" &&
        requestRefs.has(modelMeasurement.ref),
    )
  );
}

export async function inspectModelTest(
  created: Run,
  configuration: AgentRuntimeConfiguration,
  signal: AbortSignal,
): Promise<{ run: Run; verified: boolean; diagnosticProblem?: AppProblem }> {
  const run = (
    await unwrap(
      getRun({
        path: { runRef: created.ref },
        signal: requestSignal(signal),
        cache: "no-store",
      }),
    )
  ).data;
  if (
    run.ref !== created.ref ||
    run.projectRef !== created.projectRef ||
    run.sessionRef !== created.sessionRef
  )
    throw new Error("Model test run identity mismatch");
  if (run.state !== "SUCCEEDED") return { run, verified: false };
  const active = requestSignal(signal);
  try {
    const [revision, history, snapshots] = await Promise.all([
      loadRuntimeRevisionDiff(run.ref, run.sessionRef, active),
      unwrap(
        listRunEvents({
          path: { runRef: run.ref },
          query: { debug: true, limit: 500 },
          signal: active,
          cache: "no-store",
        }),
      ),
      // Список содержит метаданные. Параметр requestRef запросил бы содержимое.
      unwrap(
        getRunModelInputs({
          path: { runRef: run.ref },
          signal: active,
          cache: "no-store",
        }),
      ),
    ]);
    return {
      run,
      verified: matchesModelRequest(
        run,
        configuration,
        revision,
        history.data.items,
        snapshots.data.items,
      ),
    };
  } catch (error) {
    active.throwIfAborted();
    return { run, verified: false, diagnosticProblem: asProblem(error) };
  }
}
