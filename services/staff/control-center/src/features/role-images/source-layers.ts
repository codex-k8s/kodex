import type {
  RoleEnvironment,
  RoleImageBuild,
  RoleImageRecipeRevision,
} from "@/shared/api/generated/openapi/types.gen";

// Сопоставляем только прямой FROM из исходника. Допустимость всех инструкций
// и стадий проверяет сервер при сохранении и непосредственно перед сборкой.
export function sourceEnvironment(
  source: string,
  environments: readonly RoleEnvironment[],
  systemBase = false,
): RoleEnvironment | undefined {
  const first = source.split("\n").find((line) => !/^\s*(#|$)/.test(line));
  const image = first?.match(
    /^\s*FROM[ \t]+([^\s]+@sha256:[a-f0-9]{64})(?:[ \t]+AS[ \t]+[a-z][a-z0-9_.-]*)?\s*$/i,
  )?.[1];
  if (!image) return;
  const matches = environments.filter(
    (item) =>
      (item.dockerfileTemplate.trim() === "FROM " + image ||
        // В штатном рецепте адрес реестра загрузки отличается от адреса
        // сборщика. Разрешение только на чтение и только по точному digest.
        (systemBase &&
          item.key === "standard" &&
          item.baseDockerfile &&
          /^[a-z0-9.:-]+\/kodex\/agent-runner@sha256:[a-f0-9]{64}$/.test(
            image,
          ) &&
          item.dockerfileTemplate
            .trim()
            .endsWith(
              "/kodex/agent-runner@" + item.baseDockerfile.imageDigest,
            ))) &&
      (!item.baseDockerfile ||
        image.endsWith("@" + item.baseDockerfile.imageDigest)),
  );
  return matches.length === 1 ? matches[0] : undefined;
}

// Одно поколение может иметь несколько попыток. Для опубликованной версии
// сопоставляем обе контрольные суммы в заключительном вызове инвентаризации.
// Похожие строки в пользовательских стадиях и номер поколения недостаточны.
export function revisionSource(
  revision: RoleImageRecipeRevision,
  builds: readonly RoleImageBuild[],
): RoleImageBuild | undefined {
  if (
    ![revision.specSha256, revision.immutableBuildSha256].every((digest) =>
      /^[a-f0-9]{64}$/.test(digest),
    )
  )
    return;
  const matches = builds.filter((build) => {
    if (
      build.stage !== "COMPLETED" ||
      !build.sourceAvailable ||
      !build.dockerfile ||
      build.recipeRef !== revision.recipeRef ||
      build.recipeGeneration !== revision.recipeGeneration ||
      !build.generatedDockerfile
    )
      return false;
    const final = build.generatedDockerfile.trimEnd().split("\n").slice(-3);
    const prefix =
      'RUN --network=none --mount=type=bind,from=kodex-final-rootfs,source=/,target=/image,readonly ["/usr/local/bin/kodex-agent-runner","image-tool-inventory","' +
      revision.specSha256 +
      '","' +
      revision.immutableBuildSha256 +
      '","';
    return (
      final[1] === "FROM kodex-final-rootfs" &&
      final[2] ===
        "COPY --from=kodex-tool-probe /tmp/kodex-tool-inventory.json /usr/share/kodex/tool-inventory.json" &&
      final[0]?.startsWith(prefix) &&
      /^[a-f0-9]{64}"\]$/.test(final[0].slice(prefix.length))
    );
  });
  return matches.length === 1 ? matches[0] : undefined;
}
