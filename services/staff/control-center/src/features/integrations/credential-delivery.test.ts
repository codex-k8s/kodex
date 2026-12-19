import { describe, expect, it } from "vitest";
import {
  connectionIdentityHint,
  readCredentialDelivery,
} from "./credential-delivery";

describe("подсказка при настройке подключения", () => {
  const kube = { kind: "BROKER_IDENTITY", brokerPurpose: "KUBERNETES_TARGET" };
  const ssh = { kind: "BROKER_IDENTITY", brokerPurpose: "SSH_TARGET" };
  it.each([
    [kube, "CREATE", "kubernetesIdentitySetup.sharedHint"],
    [kube, "PROJECT_SHARED", "kubernetesIdentitySetup.sharedHint"],
    [kube, "INITIATOR_REQUIRED", "kubernetesIdentitySetup.personalHint"],
    [ssh, "CREATE", "integrations.personalSSHIdentityHint"],
    [ssh, "PROJECT_SHARED", "integrations.sharedSSHIdentityHint"],
    [ssh, "INITIATOR_REQUIRED", "integrations.personalSSHIdentityHint"],
    [undefined, "CREATE", "integrations.credentialMetadataUnavailable"],
    [kube, undefined, "integrations.credentialMetadataUnavailable"],
    [{ kind: "NONE" }, "CREATE", "integrations.credentialsNotRequired"],
    [{ kind: "TOKEN" }, "PROJECT_SHARED", "integrations.editCredentialHelp"],
  ] as const)("учитывает способ и режим %j %s", (delivery, policy, key) => {
    expect(connectionIdentityHint(delivery, policy)).toBe(key);
  });
});

describe("credential delivery: закрытые metadata", () => {
  it("не превращает missing/unknown/mixed variant в TOKEN или NONE", () => {
    for (const value of [
      undefined,
      null,
      {},
      { kind: "UNKNOWN" },
      { kind: "token" },
      { kind: "TOKEN", brokerPurpose: "" },
      { kind: "BROKER_IDENTITY" },
      { kind: "BROKER_IDENTITY", brokerPurpose: "GENERIC_SECRET" },
      {
        kind: "BROKER_IDENTITY",
        brokerPurpose: "SSH_TARGET",
        secretKey: "token",
      },
    ])
      expect(readCredentialDelivery(value)).toBeUndefined();
    for (const value of [
      { kind: "NONE" },
      { kind: "TOKEN" },
      { kind: "BROKER_IDENTITY", brokerPurpose: "KUBERNETES_TARGET" },
      { kind: "BROKER_IDENTITY", brokerPurpose: "SSH_TARGET" },
    ])
      expect(readCredentialDelivery(value)).toEqual(value);
  });
});
