import { webcrypto } from "node:crypto";
import { afterEach, expect, it, vi } from "vitest";

const sdk = vi.hoisted(() => ({ getRunModelInputs: vi.fn() }));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => sdk);
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));

import { readModelInput } from "./model-input";

const runRef = "run_diagnostic";
const requestRef = "request_" + "a".repeat(48);
const chunkSize = 32 * 1024;
const text = JSON.stringify({
  messages: [{ role: "user", content: "я".repeat(chunkSize) }],
});
const bytes = Buffer.from(text);
const metadata = {
  status: "CAPTURED",
  requestRef,
  runtimeRevisionRef: "rrev_diagnostic",
  partCount: Math.ceil(bytes.length / chunkSize),
  totalBytes: bytes.length,
};

async function mockParts(changed: boolean) {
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
            runtimeRevisionRef:
              changed && partIndex === 1
                ? "rrev_foreign"
                : metadata.runtimeRevisionRef,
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
  await mockParts(false);
  const signal = new AbortController().signal;
  const result = await readModelInput(runRef, requestRef, false, signal);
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
  await mockParts(true);
  await expect(
    readModelInput(runRef, requestRef, true, new AbortController().signal),
  ).rejects.toThrow("Model input snapshot manifest changed");
});
