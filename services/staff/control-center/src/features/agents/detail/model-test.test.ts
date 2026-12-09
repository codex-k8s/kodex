import { describe, expect, it } from "vitest";
import type {
  AgentRuntimeConfiguration,
  Run,
  RunEvent,
  RuntimeRevisionDiff,
} from "@/shared/api/generated/openapi/types.gen";
import {
  fixedModelAccount,
  matchesModelRequest,
  modelTestInput,
} from "./model-test";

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
  sessionRef: "ses_synthetic",
  attempt: 1,
  state: "SUCCEEDED",
  target: { type: "AGENT", ref: "agent_synthetic" },
} as Run;
const revision = {
  current: {
    runRef: run.ref,
    sessionRef: run.sessionRef,
    attempt: 1,
    turnRef: "trn_synthetic",
  },
  changes: [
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
const event = {
  runRef: run.ref,
  execution: {
    runRef: run.ref,
    sessionRef: run.sessionRef,
    attempt: 1,
    turnRef: "trn_synthetic",
  },
  modelMeasurement: {
    source: "HTTP_REQUEST",
    phase: "NORMAL",
    outcome: "COMPLETED",
  },
} as RunEvent;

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
    expect(matchesModelRequest(run, configuration, revision, [event])).toBe(
      true,
    );
    expect(matchesModelRequest(run, configuration, revision, [])).toBe(false);
    for (const measurement of [
      { source: "NATIVE_STEP" },
      { phase: "AUXILIARY" },
      { outcome: "FAILED" },
    ]) {
      const observed = {
        ...event,
        modelMeasurement: { ...event.modelMeasurement, ...measurement },
      } as RunEvent;
      expect(
        matchesModelRequest(run, configuration, revision, [observed]),
      ).toBe(false);
    }
    const anotherTurn = {
      ...event,
      execution: { ...event.execution, turnRef: "trn_other" },
    } as RunEvent;
    expect(
      matchesModelRequest(run, configuration, revision, [anotherTurn]),
    ).toBe(false);
    expect(
      matchesModelRequest(
        { ...run, state: "FAILED" },
        configuration,
        revision,
        [event],
      ),
    ).toBe(false);
    expect(
      matchesModelRequest(run, { ...configuration, version: 4 }, revision, [
        event,
      ]),
    ).toBe(false);
    expect(
      matchesModelRequest(
        run,
        { ...configuration, model: "other/model" },
        revision,
        [event],
      ),
    ).toBe(false);
    expect(
      matchesModelRequest(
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
    expect(matchesModelRequest(run, ambiguous, revision, [event])).toBe(false);
  });
});
