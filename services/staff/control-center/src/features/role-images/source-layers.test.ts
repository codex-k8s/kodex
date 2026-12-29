import { describe, expect, it, vi } from "vitest";
import { createSSRApp } from "vue";
import { renderToString } from "@vue/server-renderer";
import { i18n } from "@/app/i18n";
import type {
  RoleEnvironment,
  RoleImageBuild,
  RoleImageRecipeRevision,
} from "@/shared/api/generated/openapi/types.gen";
import {
  revisionSource,
  sourceEnvironment,
  reviewDockerfileBase,
} from "./source-layers";
import RoleImageSourceLayers from "./RoleImageSourceLayers.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

const digest = "sha256:" + "a".repeat(64);
const source = "FROM registry.invalid/agent-runner@" + digest + "\n";
const entry = {
  key: "standard",
  available: true,
  recommended: true,
  nameMessageKey: "synthetic.name",
  descriptionMessageKey: "synthetic.description",
  softwareMessageKeys: [],
  platforms: [{ os: "linux", architecture: "amd64" }],
  customInstallationAllowed: false,
  dockerfileTemplate: source,
  baseDockerfile: {
    imageDigest: digest,
    target: "local-runtime",
    sourceRevision: "b".repeat(40),
    dockerfileSha256: "c".repeat(64),
    dockerfile: "FROM scratch AS local-runtime\n",
  },
  platformDockerfileTemplate: "FROM <FINAL_USER_STAGE> AS kodex-final-rootfs",
} satisfies RoleEnvironment;

describe("Исходники образа", () => {
  it("сверяет закреплённый FROM, включая адрес реестра и манифест", () => {
    expect(
      sourceEnvironment("# comment\n" + source.trim() + " AS build\n", [entry]),
    ).toBe(entry);
    for (const text of [
      source.replace(digest, "sha256:" + "d".repeat(64)),
      source.replace("registry.invalid", "other.invalid"),
      "RUN echo ignored\n" + source,
      "# " + source,
      "FROM scratch\n" + source,
    ]) {
      expect(sourceEnvironment(text, [entry])).toBeUndefined();
    }
    expect(sourceEnvironment(source, [entry, entry])).toBeUndefined();
    expect(
      sourceEnvironment(source, [
        {
          ...entry,
          baseDockerfile: {
            ...entry.baseDockerfile,
            imageDigest: "sha256:" + "d".repeat(64),
          },
        },
      ]),
    ).toBeUndefined();
  });

  it("сопоставляет адрес чтения штатной базы только с её точным манифестом", () => {
    const standard = {
      ...entry,
      dockerfileTemplate: source.replace(
        "invalid/agent-runner",
        "invalid/kodex/agent-runner",
      ),
    };
    const pull = standard.dockerfileTemplate.replace(
      "registry.invalid",
      "pull.invalid",
    );
    expect(sourceEnvironment(pull, [standard])).toBeUndefined();
    expect(sourceEnvironment(pull, [standard], true)).toBe(standard);
    expect(
      sourceEnvironment(
        pull.replace(digest, "sha256:" + "d".repeat(64)),
        [standard],
        true,
      ),
    ).toBeUndefined();
    expect(
      sourceEnvironment(
        pull.replace("agent-runner", "other"),
        [standard],
        true,
      ),
    ).toBeUndefined();
  });

  it("показывает снимок и шаблон только для соответствующей базы, отличает результат сборки", async () => {
    async function render(text: string, generated?: string) {
      const app = createSSRApp(RoleImageSourceLayers, {
        source: text,
        environments: [entry],
        generated,
        preview: true,
      });
      app.use(i18n);
      return renderToString(app);
    }
    const current = await render(source);
    expect(current).toContain(i18n.global.t("roleImages.platformSource"));
    expect(current).toContain("b".repeat(40));
    const historical = await render(
      source.replace(digest, "sha256:" + "e".repeat(64)),
      "FROM exact",
    );
    expect(historical).not.toContain("b".repeat(40));
    expect(historical).toContain(i18n.global.t("roleImages.baseSourceMissing"));
    expect(historical).toContain(
      i18n.global.t("roleImages.generatedBuildDockerfile"),
    );
    expect(historical).not.toContain(
      i18n.global.t("roleImages.platformSource"),
    );
  });

  it("не связывает ревизию с другой попыткой по одному номеру поколения", () => {
    const revision = {
      recipeRef: "image",
      recipeGeneration: 4,
      specSha256: "d".repeat(64),
      immutableBuildSha256: "e".repeat(64),
    } as RoleImageRecipeRevision;
    const generatedDockerfile =
      'RUN --network=none --mount=type=bind,from=kodex-final-rootfs,source=/,target=/image,readonly ["/usr/local/bin/kodex-agent-runner","image-tool-inventory","' +
      revision.specSha256 +
      '","' +
      revision.immutableBuildSha256 +
      '","' +
      "f".repeat(64) +
      '"]\nFROM kodex-final-rootfs\nCOPY --from=kodex-tool-probe /tmp/kodex-tool-inventory.json /usr/share/kodex/tool-inventory.json\n';
    const build = {
      recipeRef: "image",
      recipeGeneration: 4,
      stage: "COMPLETED",
      dockerfile: source,
      sourceAvailable: true,
      generatedDockerfile,
    } as RoleImageBuild;
    const stale = {
      ...build,
      generatedDockerfile: generatedDockerfile.replace(
        revision.specSha256,
        "0".repeat(64),
      ),
    };
    expect(revisionSource(revision, [stale, build])).toBe(build);
    for (const candidates of [
      [stale],
      [
        {
          ...build,
          generatedDockerfile: generatedDockerfile.replace(",readonly", ""),
        },
      ],
      [{ ...build, generatedDockerfile: "# " + generatedDockerfile }],
      [
        {
          ...build,
          generatedDockerfile: generatedDockerfile.replace(
            "f".repeat(64),
            "invalid",
          ),
        },
      ],
      [build, build],
      [{ ...build, sourceAvailable: false }],
      [{ ...build, recipeRef: "foreign" }],
      [
        {
          ...build,
          generatedDockerfile: generatedDockerfile + "\nRUN echo later",
        },
      ],
    ]) {
      expect(revisionSource(revision, candidates)).toBeUndefined();
    }
  });
});

describe("Обновление базы многостадийного рецепта", () => {
  const next = "ghcr.io/codex-k8s/kodex/agent-runner@" + digest;
  const template = "FROM " + next + "\n";
  it.each(["mirror.invalid:5000", "ghcr.io/codex-k8s"])(
    "меняет только прямые ссылки из %s",
    (host) => {
      const previous = host + "/kodex/agent-runner@sha256:" + "b".repeat(64);
      const recipe = (base: string) =>
        [
          "# " + previous,
          "FROM " + base + " AS build",
          "RUN echo " + previous,
          "FROM Build",
          "from  " + base + " as final",
          "",
        ].join("\n");
      const result = reviewDockerfileBase(recipe(previous), template);
      expect(result).toEqual({
        changed: true,
        update: { previous, next, source: recipe(next) },
      });
      expect(reviewDockerfileBase(recipe(next), template)).toEqual({
        changed: false,
      });
    },
  );
  it("отличает переносимую ссылку от изменения дайджеста и не разрешает иной реестр", () => {
    const mirror = "mirror.invalid:5000/kodex/agent-runner@" + digest;
    const source = (image: string) =>
      `FROM ${image} AS build\nRUN echo ${mirror}\nFROM build\nFROM ${image}\n`;
    expect(reviewDockerfileBase(source(mirror), template)).toEqual({
      changed: true,
      portable: true,
      update: { previous: mirror, next, source: source(next) },
    });
    expect(reviewDockerfileBase(source(mirror), "FROM " + mirror)).toEqual({
      changed: false,
    });
    expect(
      reviewDockerfileBase(source("other.invalid/image@" + digest), template),
    ).toEqual({ changed: true });
    expect(
      reviewDockerfileBase(source(mirror) + "FROM unknown:latest\n", template),
    ).toEqual({ changed: true });
    expect(
      reviewDockerfileBase(source(mirror) + "RUN <<END\ntrue\nEND\n", template),
    ).toEqual({ changed: true, portable: true });
  });
  it("обнаруживает чужую промежуточную стадию и сохраняет без правки текст скрипта", () => {
    expect(
      reviewDockerfileBase(
        template + "FROM unknown:latest\n" + template,
        template,
      ),
    ).toEqual({ changed: true });
    expect(
      reviewDockerfileBase(
        template + "RUN <<END\nFROM unknown:latest\nEND\n",
        template,
      ),
    ).toEqual({ changed: false });
    expect(
      reviewDockerfileBase(
        template.replace(digest, "sha256:" + "b".repeat(64)) +
          "RUN <<END\ntrue\nEND\n",
        template,
      ),
    ).toEqual({ changed: true });
  });
});
