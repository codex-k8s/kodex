import type { RuntimeWorkspacePackages } from "@/shared/api/generated/openapi/types.gen";
import { isRecord } from "@/shared/lib/exact-object";

function isDomain(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.length <= 253 &&
    /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$/.test(
      value,
    ) &&
    !/(?:\.(?:local|localhost|internal|invalid|test|example|onion|lan|home|home\.arpa)|-)$/.test(
      value,
    )
  );
}
function indexUrl(raw: unknown) {
  if (
    typeof raw !== "string" ||
    raw.length > 512 ||
    !/^https:\/\/[a-z0-9.-]+(?:\/[a-zA-Z0-9._~+@/-]*)?$/.test(raw)
  )
    return false;
  try {
    const url = new URL(raw);
    return (
      isDomain(url.hostname) &&
      !url.pathname.includes("//") &&
      (url.href === raw || url.href === raw + "/")
    );
  } catch {
    return false;
  }
}
export function validWorkspacePackages(
  value: unknown,
): value is RuntimeWorkspacePackages {
  if (
    !isRecord(value) ||
    Object.keys(value).some(
      (key) =>
        ![
          "mode",
          "pythonIndexUrl",
          "nodeRegistryUrl",
          "artifactDomains",
        ].includes(key),
    )
  )
    return false;
  if (value.mode === "NONE")
    return (
      !("pythonIndexUrl" in value) &&
      !("nodeRegistryUrl" in value) &&
      (!("artifactDomains" in value) ||
        (Array.isArray(value.artifactDomains) &&
          value.artifactDomains.length === 0))
    );
  if (value.mode !== "PUBLIC" && value.mode !== "MIRRORS") return false;
  if (
    value.mode === "MIRRORS" &&
    !value.pythonIndexUrl &&
    !value.nodeRegistryUrl
  )
    return false;
  if (
    ("pythonIndexUrl" in value && !indexUrl(value.pythonIndexUrl)) ||
    ("nodeRegistryUrl" in value && !indexUrl(value.nodeRegistryUrl))
  )
    return false;
  const hosts = value.artifactDomains;
  return (
    !("artifactDomains" in value) ||
    (Array.isArray(hosts) &&
      hosts.length <= 32 &&
      new Set(hosts).size === hosts.length &&
      hosts.every(isDomain))
  );
}
