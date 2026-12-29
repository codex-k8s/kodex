import { downloadArtifactRevision } from "./generated/openapi/sdk.gen";
import type { Artifact } from "./generated/openapi/types.gen";
import { requestSignal } from "./client";
import { unwrap } from "./problem";
import { readWithRetry } from "./read-retry";

export async function readArtifactPreview(
  artifact: Pick<Artifact, "ref" | "currentRevisionRef">,
  signal: AbortSignal,
): Promise<Blob> {
  const { data } = await readWithRetry(
    () =>
      unwrap(
        downloadArtifactRevision({
          cache: "no-store",
          path: {
            artifactRef: artifact.ref,
            revisionRef: artifact.currentRevisionRef,
          },
          query: { purpose: "PREVIEW" },
          parseAs: "blob",
          signal: requestSignal(signal),
        }),
      ),
    undefined,
    signal,
  );
  signal.throwIfAborted();
  if (!(data instanceof Blob)) throw new Error("Missing artifact preview");
  return data;
}
