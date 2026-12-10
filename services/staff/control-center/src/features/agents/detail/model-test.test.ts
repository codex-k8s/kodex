import { describe, expect, it, vi } from "vitest";
import type {
  AgentRuntimeConfiguration,
  ModelInputSnapshot,
  Run,
  RunEvent,
  RuntimeRevisionDiff,
} from "@/shared/api/generated/openapi/types.gen";
import {
  fixedModelAccount,
  inspectModelTest,
  matchesModelRequest,
  modelTestInput,
} from "./model-test";

const sdk = vi.hoisted(() => ({
  getRun: vi.fn(),
  getRuntimeRevisionDiff: vi.fn(),
  listRunEvents: vi.fn(),
  getRunModelInputs: vi.fn(),
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => sdk);
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));

const candidate = {
  accountRef: "pacc_synthetic",
  providerDefinitionKey: "opencode-example",
} as AgentRuntimeConfiguration["providerPolicy"]["accountCandidates"][number];
const configuration = {
  ref: "rconf_synthetic",
  version: 3,
  digest: "a".repeat(64),
  agentRef: "agent_synthetic",
  provider: "opencode-example",
  model: "example/model",
  runtimeProfileRef: "runtime_synthetic",
  providerPolicy: {
    ref: "ppol_synthetic",
    version: 3,
    digest: "b".repeat(64),
    mode: "FIXED",
    accountCandidates: [candidate],
  },
} as AgentRuntimeConfiguration;
const run = {
  ref: "run_synthetic",
  projectRef: "prj_synthetic",
  sessionRef: "ses_synthetic",
  attempt: 1,
  state: "SUCCEEDED",
  target: { type: "AGENT", ref: "agent_synthetic" },
} as Run;
const revision = {
  current: {
    ref: "rrev_synthetic",
    version: 1,
    revisionDigest: "c".repeat(64),
    createdAt: "2026-12-09T12:00:00Z",
    runRef: run.ref,
    sessionRef: run.sessionRef,
    attempt: 1,
    turnRef: "trn_synthetic",
  },
  changes: [
    { component: "PROVIDER", current: { ref: "opencode" } },
    { component: "MODEL", current: { ref: configuration.model } },
    {
      component: "RUNTIME_PROFILE",
      current: { ref: configuration.runtimeProfileRef },
    },
    {
      component: "RUNTIME_CONFIGURATION",
      current: {
        ref: configuration.ref,
        version: configuration.version,
        digest: configuration.digest,
      },
    },
    {
      component: "PROVIDER_POLICY",
      current: {
        ref: configuration.providerPolicy.ref,
        version: configuration.providerPolicy.version,
        digest: configuration.providerPolicy.digest,
      },
    },
  ],
} as RuntimeRevisionDiff;
const requestRef = `request_${"a".repeat(48)}`;
const event = {
  runRef: run.ref,
  execution: {
    runRef: run.ref,
    sessionRef: run.sessionRef,
    attempt: 1,
    turnRef: "trn_synthetic",
  },
  modelMeasurement: {
    ref: requestRef,
    source: "HTTP_REQUEST",
    phase: "NORMAL",
    outcome: "COMPLETED",
  },
} as RunEvent;
const snapshot: ModelInputSnapshot = {
  requestRef,
  status: "CAPTURED",
  phase: "NORMAL",
  kind: "primary",
  runtimeRevisionRef: revision.current.ref,
  sessionRef: run.sessionRef,
  turnRef: "trn_synthetic",
  provider: "example",
  model: configuration.model,
  occurredAt: "2026-12-09T12:00:05Z",
};

function verifies(
  actual: Run,
  expected: AgentRuntimeConfiguration,
  diff: RuntimeRevisionDiff,
  events: RunEvent[],
  manifests: ModelInputSnapshot[] = [snapshot],
): boolean {
  return matchesModelRequest(actual, expected, diff, events, manifests);
}

describe("probe through the normal agent launch", () => {
  it("submits only the exact existing agent and an expectation of its immutable configuration", () => {
    expect(fixedModelAccount(configuration)).toBe("pacc_synthetic");
    expect(modelTestInput("prj_synthetic", configuration, "Test")).toEqual({
      projectRef: "prj_synthetic",
      targetType: "AGENT",
      targetRef: "agent_synthetic",
      expectedAgentRuntimeConfigurationRef: "rconf_synthetic",
      title: "Test",
      task: "Model connection check: reply with OK. Do not use any tools, files or external actions.",
    });
  });

  it("requires a single fixed account and the exact completed normal HTTP request", () => {
    expect(verifies(run, configuration, revision, [event])).toBe(true);
    expect(verifies(run, configuration, revision, [])).toBe(false);
    for (const measurement of [
      { source: "NATIVE_STEP" },
      { phase: "AUXILIARY" },
      { outcome: "FAILED" },
    ]) {
      const observed = {
        ...event,
        modelMeasurement: { ...event.modelMeasurement, ...measurement },
      } as RunEvent;
      expect(verifies(run, configuration, revision, [observed])).toBe(false);
    }
    const anotherTurn = {
      ...event,
      execution: { ...event.execution, turnRef: "trn_other" },
    } as RunEvent;
    expect(verifies(run, configuration, revision, [anotherTurn])).toBe(false);
    expect(
      verifies({ ...run, state: "FAILED" }, configuration, revision, [event]),
    ).toBe(false);
    expect(
      verifies(run, { ...configuration, version: 4 }, revision, [event]),
    ).toBe(false);
    expect(
      verifies(run, { ...configuration, model: "other/model" }, revision, [
        event,
      ]),
    ).toBe(false);
    expect(
      verifies(
        run,
        configuration,
        { ...revision, previous: revision.current },
        [event],
      ),
    ).toBe(false);
    const ambiguous = {
      ...configuration,
      providerPolicy: {
        ...configuration.providerPolicy,
        accountCandidates: [
          ...configuration.providerPolicy.accountCandidates,
          {
            ...candidate,
            accountRef: "pacc_alternate",
          },
        ],
      },
    };
    expect(fixedModelAccount(ambiguous)).toBeUndefined();
    expect(verifies(run, ambiguous, revision, [event])).toBe(false);
  });

  it("rejects a matching turn and attempt when the snapshot belongs to another execution revision", () => {
    expect(verifies(run, configuration, revision, [event], [])).toBe(false);
    for (const mismatch of [
      { runtimeRevisionRef: "rrev_stale_lease" },
      { requestRef: `request_${"b".repeat(48)}` },
      { turnRef: "trn_previous" },
      { model: "other/model" },
      { provider: "" },
    ]) {
      expect(
        verifies(
          run,
          configuration,
          revision,
          [event],
          [{ ...snapshot, ...mismatch }],
        ),
      ).toBe(false);
    }
  });

  it("retains the actual terminal run when fresh authentication is required for diagnostic metadata", async () => {
    const active = new AbortController().signal;
    const response = new Response(null, { status: 200 });
    sdk.getRun.mockResolvedValue({ data: run, response });
    sdk.getRuntimeRevisionDiff.mockResolvedValue({ data: revision, response });
    sdk.listRunEvents.mockResolvedValue({ data: { items: [event] }, response });
    sdk.getRunModelInputs.mockResolvedValue({
      error: { status: 403, code: "FRESH_AUTHENTICATION_REQUIRED" },
      response: new Response(null, { status: 403 }),
    });
    const inspected = await inspectModelTest(run, configuration, active);
    expect(inspected.run).toBe(run);
    expect(inspected.verified).toBe(false);
    expect(inspected.diagnosticProblem?.code).toBe(
      "FRESH_AUTHENTICATION_REQUIRED",
    );
    expect(sdk.getRunModelInputs).toHaveBeenCalledWith({
      path: { runRef: run.ref },
      signal: active,
      cache: "no-store",
    });
    sdk.getRunModelInputs.mockResolvedValue({
      data: { items: [snapshot] },
      response,
    });
    expect(await inspectModelTest(run, configuration, active)).toEqual({
      run,
      verified: true,
    });
  });
});
