import { expect, it } from "vitest";
import { runtimeTimeoutFields } from "./environment-form";
import { policySectionFor } from "./environment-sections";

it.each([
  ["policy.resources.workspaceCommands", "workspace"],
  ["policy.resources.workspacePermissions", "files"],
  ["policy.resources.workspaceLimits", "results"],
  ["policy.resources.workspacePackages", "packages"],
  ["policy.resources.cpuLimitMilli", "resources"],
  ["policy.webAccess.rules.0.domainPattern", "network"],
  ["policy.webAccess.excludedDomains", "network"],
  ["policy.volumes.1.name", "volumes"],
])("открывает для ошибки %s раздел %s", (field, group) => {
  expect(policySectionFor(field)).toBe(group);
});

it.each(runtimeTimeoutFields)("относит %s к срокам", (field) => {
  expect(policySectionFor("policy.resources." + field)).toBe("timeouts");
});
