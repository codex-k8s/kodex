import { beforeEach, describe, expect, it, vi } from "vitest";

import type { Artifact } from "@/shared/api/generated/openapi/types.gen";

const listArtifactsMock = vi.hoisted(() => vi.fn());
const listOrganizationArtifactsMock = vi.hoisted(() => vi.fn());
const getArtifactMock = vi.hoisted(() => vi.fn());
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => ({
  getArtifact: getArtifactMock,
  listArtifacts: listArtifactsMock,
  listOrganizationArtifacts: listOrganizationArtifactsMock,
}));
vi.mock("@/shared/api/client", () => ({
  requestSignal: () => new AbortController().signal,
}));

import {
  createAttachmentArtifactLoader,
  restoreAttachmentArtifact,
} from "@/shared/api/attachment-artifacts";

function response(items: Artifact[], nextPageToken?: string) {
  return Promise.resolve({
    data: { items, nextPageToken },
    response: new Response(null, { status: 200 }),
  });
}

function artifact(overrides: Partial<Artifact> = {}): Artifact {
  return {
    ref: "artifact_1",
    currentRevisionRef: "arv_fixture_one",
    version: 1,
    projectRef: "project_1",
    fileName: "brief.pdf",
    mediaType: "application/pdf",
    sizeBytes: 1024,
    digest: "sha256:test",
    scanState: "CLEAN",
    lifecycleState: "ACTIVE",
    source: "CONTROL_CENTER",
    revision: 2,
    agentBindings: [],
    previewAvailable: true,
    createdAt: "2026-08-29T10:00:00Z",
    nextActions: ["DOWNLOAD"],
    ...overrides,
  };
}

describe("Восстановление вложения из черновика", () => {
  it("перечитывает конкретный доступный файл и его текущую версию", async () => {
    const data = artifact();
    getArtifactMock.mockResolvedValueOnce({
      data,
      response: new Response(null, { status: 200 }),
    });
    const restored = await restoreAttachmentArtifact(
      data.ref,
      data.projectRef,
      new AbortController().signal,
    );
    expect(restored.artifact.currentRevisionRef).toBe(data.currentRevisionRef);
    expect(getArtifactMock).toHaveBeenLastCalledWith(
      expect.objectContaining({ path: { artifactRef: data.ref } }),
    );
  });

  it.each([
    { projectRef: "project_foreign" },
    { lifecycleState: "DELETED" },
    { scanState: "QUARANTINED" },
  ] as const)("отклоняет недоступное вложение %j", async (changes) => {
    getArtifactMock.mockResolvedValueOnce({
      data: artifact(changes),
      response: new Response(null, { status: 200 }),
    });
    await expect(
      restoreAttachmentArtifact(
        "artifact_1",
        "project_1",
        new AbortController().signal,
      ),
    ).rejects.toThrow("Attachment is outside the current draft scope");
  });
});

describe("createAttachmentArtifactLoader", () => {
  beforeEach(() => {
    listArtifactsMock.mockReset();
    listOrganizationArtifactsMock.mockReset();
  });

  it("пропускает служебную страницу и сохраняет одноимённые документы", async () => {
    const receipt = artifact({
      fileName: "result.md",
      mediaType: "text/markdown",
      source: "AGENT_RESULT",
      runRef: "run_1",
      sessionRef: "session_1",
    });
    listArtifactsMock
      .mockReturnValueOnce(
        response(
          [
            receipt,
            {
              ...receipt,
              ref: "meta",
              fileName: "workspace-write-result.json",
              mediaType: "application/json",
            },
          ],
          "next",
        ),
      )
      .mockReturnValueOnce(
        response([
          { ...receipt, ref: "user", source: "CONTROL_CENTER" },
          { ...receipt, ref: "nested", folderPath: "reports" },
          { ...receipt, ref: "input", sessionRef: undefined },
        ]),
      );
    const page = await createAttachmentArtifactLoader("project_1")({
      signal: new AbortController().signal,
      query: "",
      pageSize: 6,
    });
    expect(page.items.map(({ id }) => id)).toEqual(["user", "nested", "input"]);
    expect(listArtifactsMock).toHaveBeenCalledTimes(2);
    for (const [request] of listArtifactsMock.mock.calls)
      expect(request).toMatchObject({ query: { pageSize: 40 } });
  });

  it("передаёт Project, серверный поиск и cursor без storage credentials", async () => {
    listArtifactsMock.mockReturnValueOnce(
      response([artifact()], "artifact-page-3"),
    );
    const loader = createAttachmentArtifactLoader("project_1");
    const signal = new AbortController().signal;

    const page = await loader({
      cursor: "artifact-page-2",
      query: "  договор  ",
      signal,
    });

    expect(listArtifactsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { projectRef: "project_1" },
        query: {
          lifecycleState: "ACTIVE",
          pageSize: 40,
          pageToken: "artifact-page-2",
          query: "договор",
        },
      }),
    );
    expect(page).toMatchObject({
      items: [
        {
          id: "artifact_1",
          label: "brief.pdf",
          artifact: { ref: "artifact_1", scanState: "CLEAN" },
        },
      ],
      nextCursor: "artifact-page-3",
    });
    expect(JSON.stringify(page)).not.toContain("credential");
  });

  it("использует organization-scoped список для глобального assistant", async () => {
    const organizationArtifact = artifact({ ref: "artifact_organization" });
    delete organizationArtifact.projectRef;
    listOrganizationArtifactsMock.mockReturnValueOnce(
      response([organizationArtifact]),
    );
    const loader = createAttachmentArtifactLoader();

    const page = await loader({
      query: "  context  ",
      signal: new AbortController().signal,
    });

    expect(listOrganizationArtifactsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        query: {
          lifecycleState: "ACTIVE",
          pageSize: 40,
          query: "context",
        },
      }),
    );
    expect(listArtifactsMock).not.toHaveBeenCalled();
    expect(page.items.map((item) => item.id)).toEqual([
      "artifact_organization",
    ]);
  });

  it("пропускает страницу без CLEAN файлов и продолжает cursor-pagination", async () => {
    listArtifactsMock
      .mockReturnValueOnce(
        response(
          [artifact({ ref: "pending", scanState: "SCANNING" })],
          "artifact-page-2",
        ),
      )
      .mockReturnValueOnce(
        response([artifact({ ref: "clean", fileName: "clean.txt" })]),
      );
    const loader = createAttachmentArtifactLoader("project_1");

    const page = await loader({
      query: "",
      signal: new AbortController().signal,
    });

    expect(listArtifactsMock).toHaveBeenCalledTimes(2);
    const lastCall = listArtifactsMock.mock.lastCall?.[0] as
      | { query?: { pageToken?: string } }
      | undefined;
    expect(lastCall?.query?.pageToken).toBe("artifact-page-2");
    expect(page.items.map((item) => item.id)).toEqual(["clean"]);
    expect(page.nextCursor).toBeNull();
  });
});
