import { webcrypto } from "node:crypto";
import { afterEach, expect, it, vi } from "vitest";

const sdk = vi.hoisted(() => ({ getRunModelInputs: vi.fn() }));
const api = vi.hoisted(() => ({
  requestSignal: vi.fn((signal: AbortSignal) => signal),
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => sdk);
vi.mock("@/shared/api/client", () => api);

import { readModelInput, type ModelInputRequest } from "./model-input";

const runRef = "run_diagnostic";
const requestRef = "request_" + "a".repeat(48);
const request: ModelInputRequest = {
  runRef,
  requestRef,
  sessionRef: "ses_diagnostic",
  turnRef: "trn_diagnostic",
  phase: "NORMAL",
};
const chunkSize = 32 * 1024;
const text = JSON.stringify({
  messages: [{ role: "user", content: "я".repeat(chunkSize) }],
});
const bytes = Buffer.from(text);
const metadata = {
  status: "CAPTURED",
  requestRef,
  sessionRef: request.sessionRef,
  turnRef: request.turnRef,
  phase: request.phase,
  kind: "primary",
  occurredAt: "2026-12-09T12:00:00Z",
  provider: "synthetic",
  model: "fixture",
  runtimeRevisionRef: "rrev_diagnostic",
  partCount: Math.ceil(bytes.length / chunkSize),
  totalBytes: bytes.length,
};

async function mockParts(
  change: (partIndex: number) => Partial<typeof metadata> = () => ({}),
) {
  const sha256 = Buffer.from(
    await webcrypto.subtle.digest("SHA-256", bytes),
  ).toString("hex");
  sdk.getRunModelInputs.mockImplementation(
    ({ query }: { query: { partIndex: number } }) => {
      const { partIndex } = query;
      const part = bytes
        .subarray(partIndex * chunkSize, (partIndex + 1) * chunkSize)
        .toString("base64");
      return Promise.resolve({
        data: {
          selected: {
            ...metadata,
            sha256,
            ...change(partIndex),
          },
          part,
          partIndex,
        },
        response: new Response(null),
      });
    },
  );
  vi.stubGlobal("crypto", webcrypto);
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetAllMocks();
});

it("собирает большие снимки по частям и проверяет их дайджест", async () => {
  await mockParts();
  const signal = new AbortController().signal;
  const result = await readModelInput(request, false, signal);
  expect(result.text).toBe(text);
  expect(result.sections).toEqual(JSON.parse(text));
  const firstRequestContext = api.requestSignal.mock.calls[0]?.[0];
  expect(firstRequestContext).toBeInstanceOf(AbortSignal);
  expect(sdk.getRunModelInputs).toHaveBeenNthCalledWith(1, {
    path: { runRef },
    query: { requestRef, partIndex: 0, formed: false },
    cache: "no-store",
    signal: firstRequestContext,
  });
  expect(sdk.getRunModelInputs).toHaveBeenCalledTimes(metadata.partCount);
});

it("даёт каждой части отдельный таймаут, сохраняя общий контекст загрузки", async () => {
  const deadlines: AbortController[] = [];
  api.requestSignal.mockImplementation((parent) => {
    const deadline = new AbortController();
    deadlines.push(deadline);
    return AbortSignal.any([parent, deadline.signal]);
  });
  await mockParts((index) => {
    if (index === 1) deadlines[0]?.abort(new Error("First request timeout"));
    return {};
  });
  const result = await readModelInput(
    request,
    false,
    new AbortController().signal,
  );
  expect(result.text).toBe(text);
  expect(deadlines).toHaveLength(metadata.partCount);
  expect(
    new Set(api.requestSignal.mock.calls.map(([parent]) => parent)).size,
  ).toBe(1);
});

it("отмена общего запроса прерывает загрузку последующих частей", async () => {
  const controller = new AbortController();
  await mockParts((index) => {
    if (index === 1) controller.abort(new Error("Run route changed"));
    return {};
  });
  await expect(
    readModelInput(request, false, controller.signal),
  ).rejects.toThrow("Run route changed");
});

it("отклоняет части другой редакции", async () => {
  await mockParts((index) =>
    index === 1 ? { runtimeRevisionRef: "rrev_foreign" } : {},
  );
  await expect(
    readModelInput(request, true, new AbortController().signal),
  ).rejects.toThrow("Model input snapshot manifest changed");
});

it.each([
  { sessionRef: "ses_foreign" },
  { turnRef: "trn_foreign" },
  { phase: "COMPACTION" as const },
])(
  "не связывает обращение с чужой сессией, ходом или фазой: %j",
  async (patch) => {
    await mockParts(() => patch);
    await expect(
      readModelInput(request, true, new AbortController().signal),
    ).rejects.toThrow("Model input snapshot identity changed");
    expect(sdk.getRunModelInputs).toHaveBeenCalledTimes(1);
  },
);

it("отклоняет чужую привязку поздней части отправленного запроса", async () => {
  await mockParts((index) => (index === 1 ? { turnRef: "trn_foreign" } : {}));
  await expect(
    readModelInput(request, false, new AbortController().signal),
  ).rejects.toThrow("Model input snapshot identity changed");
});

it("показывает предел объёма сформированного снимка без чтения тела", async () => {
  await mockParts(() => ({
    status: "SIZE_LIMIT",
    partCount: 0,
    totalBytes: 65 * chunkSize,
  }));
  const result = await readModelInput(
    request,
    true,
    new AbortController().signal,
  );
  expect(result).toMatchObject({
    metadata: { status: "SIZE_LIMIT", totalBytes: 65 * chunkSize },
  });
  expect(result.text).toBeUndefined();
  expect(sdk.getRunModelInputs).toHaveBeenCalledTimes(1);
});
