import { AppProblem, asProblem } from "./problem";

// Шлюз даёт пять минут на поток оригинала. Оставляем запас на доставку ответа.
export const artifactUploadTimeoutMs = 310_000;
export const maximumUploadBytes = 512 << 20;

export function fileSizeLimitProblem(correlationId?: string): AppProblem {
  return new AppProblem({
    status: 413,
    code: "FILE_SIZE_LIMIT_EXCEEDED",
    correlationId,
    retryable: false,
    kind: "unknown",
  });
}

export function artifactUploadProblem(
  error: unknown,
  signal?: AbortSignal,
): Error {
  const problem = asProblem(error);
  if (problem.code === "OWNER_CONTEXT_CHANGED") return problem;
  if (problem.status === 413)
    return fileSizeLimitProblem(problem.correlationId);
  if (
    problem.status === 408 ||
    problem.status === 504 ||
    (error instanceof DOMException && error.name === "TimeoutError") ||
    (problem.status === 0 &&
      signal?.aborted &&
      signal.reason instanceof DOMException &&
      signal.reason.name === "TimeoutError")
  )
    return new AppProblem({
      status: problem.status,
      code: "ARTIFACT_UPLOAD_TIMEOUT",
      correlationId: problem.correlationId,
      retryable: true,
      kind: "unavailable",
    });
  return error instanceof Error ? error : problem;
}

export function artifactProblemKey(problem: AppProblem): string | undefined {
  if (problem.code === "ARTIFACT_SCANNER_UNAVAILABLE")
    return "serverMessages.ARTIFACT_SCANNER_UNAVAILABLE";
  if (problem.code === "FILE_SIZE_LIMIT_EXCEEDED")
    return "serverMessages.FILE_SIZE_LIMIT_EXCEEDED";
  if (problem.code === "ARTIFACT_UPLOAD_TIMEOUT")
    return "attachments.uploadTimeout";
}
