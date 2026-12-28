import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
  IntegrationConnection,
  InteractionIdentity,
} from "@/shared/api/generated/openapi/types.gen";
const client = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  delete: vi.fn(),
}));
vi.mock("@/shared/api/generated/openapi/client.gen", () => ({ client }));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal?: AbortSignal) =>
    signal ?? new AbortController().signal,
}));
vi.mock("@/shared/api/mutation", async () => ({
  mutate: (await import("@/test-utils/synthetic-mutation"))
    .fixedSyntheticMutation,
}));
import {
  createInteractionIdentity,
  mattermostUserDigest,
  readInteractionIdentities,
  removeInteractionIdentity,
  validIdentityInput,
} from "./interaction-identities";
const connection: IntegrationConnection = {
  ref: "connection_mattermost",
  version: 17,
  definitionKey: "mattermost",
  name: "Mattermost",
  state: "CONNECTED",
  credentialPolicy: "PROJECT_SHARED",
  credentialsConfigured: true,
  credentialsHint: "",
  capabilities: [],
  grants: [],
  nextActions: [],
  definitionVersion: "1",
  definitionDigest: "a".repeat(64),
  publicConfiguration: {},
};
const binding: InteractionIdentity = {
  ref: "identity_synthetic",
  version: 1,
  connectionRef: connection.ref,
  connectionVersion: connection.version,
  externalTeamRef: "team_synthetic",
  externalChannelRef: "channel_synthetic",
  externalUserDigest: "b".repeat(64),
  subjectRef: "user_synthetic",
  state: "ACTIVE",
};
function response(data: unknown) {
  return { data, response: new Response(null, { status: 200 }) };
}
describe("interaction identity HTTP adapter", () => {
  beforeEach(() => vi.resetAllMocks());
  it("рассчитывает хеш как шлюз и отправляет только разрешённые поля", async () => {
    const rawID = "yyi3qwjwr3g8teesika5ost7ea";
    const externalUserDigest = await mattermostUserDigest(rawID);
    expect(externalUserDigest).toBe(
      "dc7399c40366bdd252e9999e91270b2fda0339a5035c37fa016f679c9eb8a4ae",
    );
    await expect(mattermostUserDigest(rawID.toUpperCase())).resolves.not.toBe(
      externalUserDigest,
    );
    await expect(mattermostUserDigest("user@example.test")).rejects.toThrow(
      "Invalid Mattermost user ID",
    );
    await expect(mattermostUserDigest(externalUserDigest)).rejects.toThrow(
      "Invalid Mattermost user ID",
    );
    expect(client.post).not.toHaveBeenCalled();
    const input = { ...binding, externalUserDigest, rawID };
    client.post.mockResolvedValue(response(input));
    await createInteractionIdentity(connection, input);
    expect(client.post).toHaveBeenCalledOnce();
    expect(JSON.stringify(client.post.mock.calls)).not.toContain(rawID);
    expect(client.post).toHaveBeenCalledWith(
      expect.objectContaining({
        body: {
          externalTeamRef: binding.externalTeamRef,
          externalChannelRef: binding.externalChannelRef,
          externalUserDigest,
          subjectRef: binding.subjectRef,
        },
      }),
    );
  });
  it("использует connection version для bind и закрытый body без actor", async () => {
    client.post.mockResolvedValue(response(binding));
    await expect(
      createInteractionIdentity(connection, binding),
    ).resolves.toEqual(binding);
    expect(client.post).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { connectionRef: connection.ref },
        headers: expect.objectContaining({ "If-Match": '"17"' }) as unknown,
        body: {
          externalTeamRef: binding.externalTeamRef,
          externalChannelRef: binding.externalChannelRef,
          externalUserDigest: binding.externalUserDigest,
          subjectRef: binding.subjectRef,
        },
      }),
    );
  });
  it("использует identity version для revoke и проверяет terminal receipt", async () => {
    client.delete.mockResolvedValue(
      response({ ...binding, state: "REVOKED", version: 2 }),
    );
    await expect(removeInteractionIdentity(binding)).resolves.toMatchObject({
      state: "REVOKED",
      version: 2,
    });
    expect(client.delete).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { identityRef: binding.ref },
        headers: expect.objectContaining({ "If-Match": '"1"' }) as unknown,
      }),
    );
  });
  it("отклоняет другую connection и повтор курсора", async () => {
    client.get
      .mockResolvedValueOnce(
        response({
          items: [{ ...binding, connectionRef: "other" }],
          nextPageToken: "",
        }),
      )
      .mockResolvedValueOnce(response({ items: [], nextPageToken: "same" }));
    await expect(
      readInteractionIdentities(
        connection.ref,
        undefined,
        new AbortController().signal,
      ),
    ).rejects.toThrow();
    await expect(
      readInteractionIdentities(
        connection.ref,
        "same",
        new AbortController().signal,
      ),
    ).rejects.toThrow();
  });
  it("не принимает bind другой версии либо user и не отправляет неканонический digest", async () => {
    client.post.mockResolvedValue(
      response({ ...binding, connectionVersion: 18 }),
    );
    await expect(
      createInteractionIdentity(connection, binding),
    ).rejects.toThrow("mismatch");
    expect(
      validIdentityInput({ ...binding, externalUserDigest: "B".repeat(64) }),
    ).toBe(false);
    expect(
      validIdentityInput({ ...binding, externalTeamRef: "a".repeat(129) }),
    ).toBe(false);
  });
});
