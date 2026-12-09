import { webcrypto } from "node:crypto";
import { afterEach, expect, it, vi } from "vitest";

const sdk = vi.hoisted(() => ({ getRunModelInputs: vi.fn() }));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => sdk);
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));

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
  expect(sdk.getRunModelInputs).toHaveBeenNthCalledWith(1, {
    path: { runRef },
    query: { requestRef, partIndex: 0, formed: false },
    cache: "no-store",
    signal,
  });
  expect(sdk.getRunModelInputs).toHaveBeenCalledTimes(metadata.partCount);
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
