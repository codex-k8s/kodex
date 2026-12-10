import { requestSignal } from "@/shared/api/client";
import { getRunModelInputs } from "@/shared/api/generated/openapi/sdk.gen";
import type { ModelInputSnapshot } from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { unwrap } from "@/shared/api/problem";
import type { RunActivityItem } from "./run-activity";

const chunkBytes = 32 * 1024;

export type ModelInputDocument = {
  metadata: ModelInputSnapshot;
  text?: string;
  sections?: Record<string, unknown>;
};

export type ModelInputRequest = Pick<
  ModelInputSnapshot,
  "requestRef" | "phase" | "sessionRef"
> & { runRef: string; turnRef: string };

export function modelInputRequestForItem(
  item: RunActivityItem,
): ModelInputRequest | undefined {
  const { execution, modelMeasurement } = item;
  if (
    !execution ||
    modelMeasurement?.source !== "HTTP_REQUEST" ||
    !/^request_[a-f0-9]{48}$/.test(modelMeasurement.ref)
  )
    return undefined;
  return {
    runRef: execution.runRef,
    sessionRef: execution.sessionRef,
    turnRef: execution.turnRef,
    requestRef: modelMeasurement.ref,
    phase: modelMeasurement.phase,
  };
}

export async function readModelInput(
  request: ModelInputRequest,
  formed: boolean,
  signal: AbortSignal,
): Promise<ModelInputDocument> {
  const { runRef, requestRef, sessionRef, turnRef, phase } = request;
  const active = AbortSignal.any([signal, ownerRequestSignal()]);
  const readPart = async (partIndex: number) => {
    const partSignal = requestSignal(active);
    const response = (
      await unwrap(
        getRunModelInputs({
          path: { runRef },
          query: { requestRef, formed, partIndex },
          cache: "no-store",
          signal: partSignal,
        }),
      )
    ).data;
    partSignal.throwIfAborted();
    if (
      response.selected?.requestRef !== requestRef ||
      response.selected.sessionRef !== sessionRef ||
      response.selected.turnRef !== turnRef ||
      response.selected.phase !== phase ||
      response.partIndex !== partIndex
    )
      throw new Error("Model input snapshot identity changed");
    return { metadata: response.selected, part: response.part };
  };

  const first = await readPart(0);
  const metadata = first.metadata;
  if (metadata.status !== "CAPTURED") return { metadata };
  const { partCount = 0, sha256 = "", totalBytes = 0 } = metadata;
  if (
    !Number.isSafeInteger(totalBytes) ||
    totalBytes < 1 ||
    totalBytes > 64 * chunkBytes ||
    partCount !== Math.ceil(totalBytes / chunkBytes) ||
    !/^[a-f0-9]{64}$/.test(sha256)
  )
    throw new Error("Model input snapshot manifest is invalid");
  const bytes = new Uint8Array(totalBytes);
  const acceptPart = (
    index: number,
    entry: Awaited<ReturnType<typeof readPart>>,
  ) => {
    if (
      entry.metadata.status !== "CAPTURED" ||
      entry.metadata.runtimeRevisionRef !== metadata.runtimeRevisionRef ||
      entry.metadata.kind !== metadata.kind ||
      entry.metadata.occurredAt !== metadata.occurredAt ||
      entry.metadata.provider !== metadata.provider ||
      entry.metadata.model !== metadata.model ||
      entry.metadata.sha256 !== sha256 ||
      entry.metadata.totalBytes !== totalBytes ||
      entry.metadata.partCount !== partCount ||
      typeof entry.part !== "string"
    )
      throw new Error("Model input snapshot manifest changed");
    const decoded = atob(entry.part);
    const offset = index * chunkBytes;
    if (decoded.length !== Math.min(chunkBytes, totalBytes - offset))
      throw new Error("Model input snapshot part has invalid size");
    for (let position = 0; position < decoded.length; position++)
      bytes[offset + position] = decoded.charCodeAt(position);
  };
  acceptPart(0, first);
  for (let index = 1; index < partCount; index += 3) {
    await Promise.all(
      Array.from(
        { length: Math.min(3, partCount - index) },
        async (_, offset) => {
          const part = index + offset;
          acceptPart(part, await readPart(part));
        },
      ),
    );
  }
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  const actual = Array.from(digest, (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");
  active.throwIfAborted();
  if (actual !== sha256)
    throw new Error("Model input snapshot digest mismatch");
  const text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  const sections: unknown = JSON.parse(text);
  if (!sections || typeof sections !== "object" || Array.isArray(sections))
    throw new Error("Model input snapshot is not a request object");
  return { metadata, text, sections: sections as Record<string, unknown> };
}
