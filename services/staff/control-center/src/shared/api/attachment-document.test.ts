import { describe, expect, it, vi } from "vitest";
import { assertDocumentUploadAccess } from "./attachment-document";

const sdk = vi.hoisted(() => ({ queryEffectiveAccess: vi.fn() }));
vi.mock("./generated/openapi/sdk.gen", () => sdk);
vi.mock("./mutation", () => ({ csrfToken: () => "fixture" }));
vi.mock("./client", () => ({ requestSignal: (signal: AbortSignal) => signal }));

function response(data: unknown) {
  return { data, response: new Response() };
}

describe("Подтверждение права загрузки документа", () => {
  const permissionKey = "artifact.upload";
  const target = { kind: "PROJECT", projectRef: "project_fixture" };
  it.each(
    [
      [],
      [{ permissionKey, target, decision: "DENIED" }],
      [{ permissionKey: "artifact.read", target, decision: "ALLOWED" }],
      [
        {
          permissionKey,
          target: { kind: "ORGANIZATION" },
          decision: "ALLOWED",
        },
      ],
      [
        {
          permissionKey,
          target: { ...target, projectRef: "foreign" },
          decision: "ALLOWED",
        },
      ],
      [
        {
          permissionKey,
          target: { ...target, resourceRef: "other" },
          decision: "ALLOWED",
        },
      ],
      Array(2).fill({
        permissionKey,
        target,
        decision: "ALLOWED",
      }) as unknown[],
    ].map((items) => ({ items })),
  )(
    "отклоняет чужое, неоднозначное или отрицательное решение %j",
    async (page) => {
      sdk.queryEffectiveAccess.mockResolvedValue(response(page));
      await expect(
        assertDocumentUploadAccess(
          "project_fixture",
          new AbortController().signal,
        ),
      ).rejects.toThrow();
    },
  );
});
