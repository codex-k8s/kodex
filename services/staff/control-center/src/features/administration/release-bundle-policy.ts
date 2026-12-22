import { isRecord } from "@/shared/lib/exact-object";

// Доверенные данные поставки. Тест сверяет их с publisher-key.pem,
// check-update.mjs и images.json. В образе PWA каталога tools/release нет.
export const publisher = Object.freeze({
  spki: "MCowBQYDK2VwAyEAUpTeqiw2Q2Q8EZ+at1SUV+vPdILH4qE9lruw2Hs5uqo=",
  sha256: "9a48c2edb57997016357e1416fe3368d03ee0221e089a0b5f538ed01fb5b9177",
});
export const components = [
  "dockerfile",
  "control-plane",
  "secret-broker",
  "stt-tts-service",
  "email-bridge",
  "email-bridge-migration",
  "internal-rpc-authority",
  "runtime-controller",
  "integration-gateway",
  "integration-synthetic",
  "interaction-gateway",
  "control-api-gateway",
  "staff-control-center",
  "egress-gateway",
  "automation-scheduler",
  "artifact-retention",
  "session-archive",
  "backup-controller",
  "role-image-builder",
  "image-admission",
  "image-admission-controller",
  "registry-pull-authorizer",
  "agent-runner",
  "role-base-documents",
] as const;

export function isSourceSHA(value: unknown): value is string {
  return typeof value === "string" && /^(?!0{40}$)[a-f0-9]{40}$/u.test(value);
}
export function isSHA256(value: unknown): value is string {
  return typeof value === "string" && /^(?!0{64}$)[a-f0-9]{64}$/u.test(value);
}
function digest(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.startsWith("sha256:") &&
    isSHA256(value.slice(7))
  );
}
function registryPath(value: unknown): value is string {
  return (
    typeof value === "string" &&
    /^[a-z0-9][a-z0-9.:-]*(?:\/[a-z0-9][a-z0-9._/-]*)?$/u.test(value) &&
    !value.endsWith("/") &&
    !value.includes("//")
  );
}
function validBuildRecipe(recipe: unknown, source: string): boolean {
  if (
    !isRecord(recipe) ||
    recipe.schema !== "kodex.build-recipe/v1" ||
    recipe.application_source_sha !== source ||
    typeof recipe.source_sha !== "string" ||
    !/^[a-f0-9]{40}$/u.test(recipe.source_sha) ||
    !Array.isArray(recipe.files) ||
    recipe.files.length !== 1
  )
    return false;
  const file: unknown = recipe.files[0];
  return (
    isRecord(file) &&
    file.path === "services/jobs/agent-runner/Dockerfile" &&
    isSHA256(file.sha256)
  );
}

// Передаём в карточку только поля, которые прошли проверку ниже.
// Дополнительные поля из файла и служебные сведения сборки остаются за её пределами.
export type ReleaseImage = {
  component:
    | (typeof components)[number]
    | "admission-tools"
    | "role-image-inputs";
  digest: string;
  pullRef: string;
  payloadSHA256?: string;
  sourceSHA256?: string;
};

// Локальная сверка по validate-release-lock.sh для состава этой поставки.
// Самостоятельный допуск образов и политики узлов остаётся у оператора.
export function verifiedImages(
  lock: Record<string, unknown>,
  source: string,
): ReleaseImage[] | undefined {
  if (
    lock.schema_version !== 2 ||
    ("build_recipe" in lock && !validBuildRecipe(lock.build_recipe, source)) ||
    ("role_base_runtime_engine" in lock &&
      lock.role_base_runtime_engine !== "opencode") ||
    typeof lock.build_run_id !== "string" ||
    !/^(?:local|[0-9]+)$/u.test(lock.build_run_id) ||
    !isRecord(lock.registry)
  )
    return;
  const { push, node_pull: pull, repository_prefix: prefix } = lock.registry;
  if (
    !registryPath(push) ||
    !registryPath(pull) ||
    typeof prefix !== "string" ||
    !/^[a-z0-9][a-z0-9._/-]*$/u.test(prefix) ||
    prefix.endsWith("/")
  )
    return;
  const host = push.split("/")[0] ?? "";
  if (
    !host.includes(".") ||
    !/^[a-z0-9][a-z0-9.-]*[a-z0-9](?::443)?$/u.test(host)
  )
    return;
  const { images, external_images: external, role_image_input: role } = lock;
  if (
    !Array.isArray(images) ||
    images.length !== components.length ||
    !Array.isArray(external) ||
    external.length !== 1
  )
    return;
  const result: ReleaseImage[] = [];
  for (const [index, component] of components.entries()) {
    const image: unknown = images[index];
    const repository = prefix + "/" + component;
    if (
      !isRecord(image) ||
      image.component !== component ||
      image.repository !== repository ||
      !digest(image.digest) ||
      image.pull_ref !== pull + "/" + repository + "@" + image.digest ||
      image.pull_ref.includes(":latest") ||
      image.pull_ref.includes("placeholder")
    )
      return;
    result.push({ component, digest: image.digest, pullRef: image.pull_ref });
  }
  const tools: unknown = external[0];
  if (
    !(
      isRecord(tools) &&
      tools.component === "admission-tools" &&
      digest(tools.digest) &&
      typeof tools.pull_ref === "string" &&
      /^[a-z0-9][a-z0-9._:/-]*@sha256:[a-f0-9]{64}$/u.test(tools.pull_ref) &&
      tools.pull_ref.endsWith("@" + tools.digest) &&
      isRecord(role) &&
      role.repository === prefix + "/role-image-inputs" &&
      digest(role.manifest_digest) &&
      isSHA256(role.payload_sha256) &&
      isSHA256(role.source_sha256) &&
      role.pull_ref ===
        pull + "/" + role.repository + "@" + role.manifest_digest
    )
  )
    return;
  result.push(
    {
      component: tools.component,
      digest: tools.digest,
      pullRef: tools.pull_ref,
    },
    {
      component: "role-image-inputs",
      digest: role.manifest_digest,
      pullRef: role.pull_ref,
      payloadSHA256: role.payload_sha256,
      sourceSHA256: role.source_sha256,
    },
  );
  return result;
}
