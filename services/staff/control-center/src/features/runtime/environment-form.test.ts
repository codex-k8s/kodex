import { describe, expect, it } from "vitest";

import {
  defaultRuntimeEnvironmentPolicy,
  editableRuntimeEnvironmentPolicy,
  effectiveRuntimeResources,
  editableSecretBindings,
  emptySecretBinding,
  normalizeRuntimeEnvironmentInput,
  runtimeEnvironmentCollectionLimit,
  runtimeResourceProblems,
  validateEnvironmentInput,
  validWorkspaceCommands,
  validWorkspaceLimits,
} from "@/features/runtime/environment-form";

describe("runtime environment form", () => {
  it("проверяет независимые квоты результатов, не меняя лимиты рабочих файлов", () => {
    const base = { maxBytes: 4096, maxFiles: 22 };
    expect(validWorkspaceLimits(base)).toBe(true);
    expect(
      validWorkspaceLimits({
        ...base,
        resultCount: 22,
        resultFileBytes: 3000000,
        resultTotalBytes: 5000000,
        resultExtensions: "pdf,xlsx",
      }),
    ).toBe(true);
    for (const bad of [
      { resultExtensions: "pdf," },
      { resultExtensions: "*.pdf" },
      { resultCount: 0 },
      { resultFileBytes: 1.5 },
      { resultTotalBytes: -3 },
      { unknown: 3 },
    ]) {
      expect(validWorkspaceLimits({ ...base, ...bad })).toBe(false);
    }
  });

  it("свободный режим задаётся явно и требует разрешённую рабочую область", () => {
    const policy = defaultRuntimeEnvironmentPolicy();
    expect(policy.resources.workspaceCommands).toBeUndefined();
    policy.resources.workspaceCommands = { mode: "YOLO" };
    const form = {
      name: "Проверка",
      description: "",
      imageArtifactRef: "img_fixture",
      values: [],
      tools: [],
      secretBindings: [],
      policy,
    };
    expect(validateEnvironmentInput(form)).toContainEqual({
      field: "policy.resources.workspaceCommands",
      message: "runtime.errors.workspaceCommands",
    });
    policy.managedWorkspace = true;
    expect(validateEnvironmentInput(form)).toEqual([]);
    expect(
      normalizeRuntimeEnvironmentInput(form).policy.resources.workspaceCommands,
    ).toEqual({ mode: "YOLO" });
  });
  it("отклоняет неизвестные режимы, повторы и пути в списке запретов", () => {
    for (const value of [
      { mode: "unknown" },
      { mode: "YOLO", extra: true },
      { mode: "CORPORATE", deniedCommands: ["git"] },
      { mode: "DENYLIST" },
      { mode: "DENYLIST", deniedCommands: [""] },
      { mode: "DENYLIST", deniedCommands: ["../bin/bash"] },
      { mode: "DENYLIST", deniedCommands: ["git", "git"] },
    ])
      expect(validWorkspaceCommands(value)).toBe(false);
    expect(
      validWorkspaceCommands({
        mode: "DENYLIST",
        deniedCommands: ["git", "bash"],
      }),
    ).toBe(true);
  });
  it("показывает эффективные ресурсы, сохраняя пропуск и отклоняя явный ноль", () => {
    expect(
      effectiveRuntimeResources({
        cpuRequestMilli: 1250,
        ephemeralStorageLimitMib: 8192,
      }),
    ).toEqual({
      cpuRequestMilli: 1250,
      cpuLimitMilli: 2000,
      memoryRequestMib: 4096,
      memoryLimitMib: 4096,
      ephemeralStorageRequestMib: 1024,
      ephemeralStorageLimitMib: 8192,
    });
    expect(runtimeResourceProblems({})).toEqual([]);
    expect(runtimeResourceProblems({ cpuRequestMilli: 0 })).toContainEqual({
      field: "policy.resources.cpuRequestMilli",
      message: "runtime.errors.cpuRequestRange",
    });
    expect(runtimeResourceProblems({ memoryLimitMib: 1000 })).toContainEqual({
      field: "policy.resources.memoryLimitMib",
      message: "runtime.errors.memoryLimitBelowRequest",
    });
  });

  it("различает пустое значение и ноль в сроках исполнения и проверяет границы", () => {
    expect(
      runtimeResourceProblems({
        imagePreparationSeconds: 1800,
        podStartupSeconds: 10,
        turnSeconds: 14400,
      }),
    ).toEqual([]);
    expect(
      runtimeResourceProblems({
        imagePreparationSeconds: 604801,
        podStartupSeconds: 0,
        turnSeconds: 59,
      }),
    ).toHaveLength(3);
    expect(
      effectiveRuntimeResources({ imagePreparationSeconds: 1200 }),
    ).toMatchObject({ imagePreparationSeconds: 1200 });
    expect(effectiveRuntimeResources({})).not.toHaveProperty(
      "imagePreparationSeconds",
    );
  });

  it("сохраняет явный режим рабочей копии при нормализации и редактировании", () => {
    const policy = defaultRuntimeEnvironmentPolicy();
    expect(policy.managedWorkspace).toBeUndefined();
    const input = {
      name: " Go ",
      description: "",
      imageArtifactRef: "img_fixture",
      values: [],
      secretBindings: [],
      tools: [],
      policy: { ...policy, managedWorkspace: true },
    };
    expect(
      normalizeRuntimeEnvironmentInput(input).policy.managedWorkspace,
    ).toBe(true);
    input.policy.managedWorkspace = false;
    expect(
      normalizeRuntimeEnvironmentInput(input).policy.managedWorkspace,
    ).toBe(false);
  });

  it("сохранение иных полей сохраняет точный Secret pin и отклоняет повреждённую revision", () => {
    const input = {
      name: "Changed",
      description: "",
      imageArtifactRef: "image",
      tools: [],
      values: [],
      secretBindings: [{ name: "TOKEN", secretRef: "secret", revision: 7 }],
      policy: defaultRuntimeEnvironmentPolicy(),
    };
    expect(normalizeRuntimeEnvironmentInput(input).secretBindings).toEqual(
      input.secretBindings,
    );
    input.secretBindings = [
      { name: "TOKEN", secretRef: "secret", revision: -1 },
    ];
    expect(
      validateEnvironmentInput(input).map((problem) => problem.message),
    ).toContain("runtime.errors.secretRevision");
  });
  it("принимает несекретные значения и ссылку на runtime secret", () => {
    expect(
      validateEnvironmentInput({
        name: "Документы",
        description: "Работа с документами",
        imageArtifactRef: "imgart_documents",
        tools: [
          {
            name: "GitHub CLI",
            command: "gh",
            description: "Работа с разрешёнными репозиториями",
            usageHint: "Используйте gh для операций с GitHub.",
          },
        ],
        values: [{ name: "OUTPUT_FORMAT", value: "markdown" }],
        secretBindings: [
          {
            name: "PROVIDER_TOKEN",
            secretRef: "secret_provider_token",
          },
        ],
        policy: defaultRuntimeEnvironmentPolicy(),
      }),
    ).toEqual([]);
  });

  it("закрыто отклоняет повторы, небезопасные имена и пустую ссылку", () => {
    const binding = emptySecretBinding();
    binding.name = "bad-name";
    const problems = validateEnvironmentInput({
      name: " ",
      description: "",
      imageArtifactRef: "",
      tools: [
        {
          name: " ",
          command: "bad command",
          description: " ",
          usageHint: "",
        },
        {
          name: "Повтор",
          command: "bad command",
          description: "Описание",
          usageHint: "",
        },
      ],
      values: [
        { name: "DUPLICATE", value: "one" },
        { name: "DUPLICATE", value: "two" },
        { name: "KODEX_INTERNAL", value: "forbidden" },
      ],
      secretBindings: [binding],
      policy: defaultRuntimeEnvironmentPolicy(),
    });

    expect(problems.map((item) => item.message)).toEqual(
      expect.arrayContaining([
        "runtime.errors.nameRequired",
        "runtime.errors.imageRequired",
        "runtime.errors.toolNameRequired",
        "runtime.errors.toolCommand",
        "runtime.errors.toolDescriptionRequired",
        "runtime.errors.duplicateTool",
        "runtime.errors.duplicateVariable",
        "runtime.errors.variableName",
        "runtime.errors.reservedVariableName",
        "runtime.errors.secretBindingRequired",
      ]),
    );
  });

  it("не переносит server-generated descriptor в редактируемый input", () => {
    expect(
      editableSecretBindings([
        {
          name: "PROVIDER_TOKEN",
          secretRef: "secret_provider_token",
          secretName: "runtime-provider-token",
          secretKey: "value",
          secretUid: "4ea063ab-b3ee-49fd-b6d2-d0f44fd85bb1",
          secretResourceVersion: "128",
          revision: 7,
          contentSha256: "a".repeat(64),
        },
      ]),
    ).toEqual([
      {
        name: "PROVIDER_TOKEN",
        secretRef: "secret_provider_token",
        revision: 7,
      },
    ]);
  });

  it("создаёт безопасную policy без доступа к Kubernetes", () => {
    const policy = defaultRuntimeEnvironmentPolicy();

    expect(policy).toEqual({
      resources: {
        cpuRequestMilli: 2000,
        cpuLimitMilli: 2000,
        memoryRequestMib: 4096,
        memoryLimitMib: 4096,
        ephemeralStorageRequestMib: 1024,
        ephemeralStorageLimitMib: 4096,
      },
      volumes: [],
      networkDestinations: ["DNS", "PROVIDER_PROXY", "RUNTIME_CALLBACK"],
      webAccess: { mode: "NONE", rules: [] },
      kubernetesAccess: "NONE",
    });

    expect(policy.networkDestinations).not.toContain("KUBERNETES_API");
  });

  it("преобразует effective policy только в редактируемые поля", () => {
    expect(
      editableRuntimeEnvironmentPolicy({
        resources: defaultRuntimeEnvironmentPolicy().resources,
        volumes: [
          {
            name: "workspace-cache",
            kind: "EPHEMERAL_DISK",
            sizeMib: 2048,
            mountPath: "/workspace/.kodex/volumes/workspace-cache",
          },
        ],
        network: {
          denyByDefault: true,
          egress: [
            { destination: "DNS", protocol: "TCP", port: 53 },
            { destination: "DNS", protocol: "UDP", port: 53 },
            { destination: "PROVIDER_PROXY", protocol: "TCP", port: 8084 },
            { destination: "RUNTIME_CALLBACK", protocol: "TCP", port: 8444 },
          ],
          webAccess: { mode: "NONE", rules: [] },
        },
        kubernetesAccess: {
          kind: "NONE",
          namespace: "kodex-runtime",
        },
        resourcesDigest: "a".repeat(64),
        volumesDigest: "b".repeat(64),
        networkDigest: "c".repeat(64),
        rbacDigest: "d".repeat(64),
      }),
    ).toEqual({
      resources: defaultRuntimeEnvironmentPolicy().resources,
      volumes: [
        {
          name: "workspace-cache",
          kind: "EPHEMERAL_DISK",
          sizeMib: 2048,
        },
      ],
      networkDestinations: ["DNS", "PROVIDER_PROXY", "RUNTIME_CALLBACK"],
      webAccess: { mode: "NONE", rules: [] },
      kubernetesAccess: "NONE",
    });
  });

  it("закрыто отклоняет подставленные старые Kubernetes-права", () => {
    const policy = defaultRuntimeEnvironmentPolicy();
    Object.assign(policy, { kubernetesAccess: "UNSUPPORTED" });
    policy.networkDestinations.push("DNS");
    expect(
      validateEnvironmentInput({
        name: "Среда",
        description: "",
        imageArtifactRef: "imgart_test",
        tools: [],
        values: [],
        secretBindings: [],
        policy,
      }).map((problem) => problem.message),
    ).toEqual(
      expect.arrayContaining([
        "runtime.errors.kubernetesAccess",
        "runtime.errors.networkDestinations",
      ]),
    );
  });

  it("закрыто отклоняет policy вне admission ranges и несогласованную сеть", () => {
    const policy = defaultRuntimeEnvironmentPolicy();
    policy.resources.cpuRequestMilli = 99;
    policy.resources.cpuLimitMilli = 50;
    policy.resources.memoryLimitMib = 64;
    policy.resources.ephemeralStorageLimitMib = 128;
    policy.volumes = [
      { name: "tmp", kind: "EPHEMERAL_MEMORY", sizeMib: 8 },
      { name: "tmp", kind: "EPHEMERAL_DISK", sizeMib: 1024 },
    ];
    policy.networkDestinations.push("DNS");

    const problems = validateEnvironmentInput({
      name: "Окружение",
      description: "",
      imageArtifactRef: "imgart_main",
      tools: [],
      values: [],
      secretBindings: [],
      policy,
    });

    expect(problems.map((item) => item.message)).toEqual(
      expect.arrayContaining([
        "runtime.errors.cpuRequestRange",
        "runtime.errors.cpuLimitRange",
        "runtime.errors.cpuLimitBelowRequest",
        "runtime.errors.memoryLimitRange",
        "runtime.errors.memoryLimitBelowRequest",
        "runtime.errors.ephemeralStorageLimitRange",
        "runtime.errors.ephemeralStorageLimitBelowRequest",
        "runtime.errors.reservedVolumeName",
        "runtime.errors.duplicateVolume",
        "runtime.errors.volumeSizeRange",
        "runtime.errors.networkDestinations",
      ]),
    );
  });

  it("проверяет независимые исключения для обоих публичных режимов", () => {
    const input = {
      name: "Окружение",
      description: "",
      imageArtifactRef: "imgart_main",
      tools: [],
      values: [],
      secretBindings: [],
      policy: defaultRuntimeEnvironmentPolicy(),
    };
    for (const mode of ["PUBLIC_READ_ONLY", "FULL_PUBLIC"] as const) {
      input.policy.webAccess = {
        mode,
        rules: [],
        excludedDomains: ["**.example.org", "blocked.example.net"],
      };
      expect(validateEnvironmentInput(input)).toEqual([]);
      for (const domains of [
        ["*"],
        ["192.168.1.1"],
        ["docs.example.com", "DOCS.EXAMPLE.COM"],
        ["example.org:443"],
      ]) {
        input.policy.webAccess.excludedDomains = domains;
        expect(validateEnvironmentInput(input)).toContainEqual({
          field: "policy.webAccess.excludedDomains",
          message: "runtime.invalidExclusions",
        });
      }
    }
  });
  it("разрешает только доменные allowlist-шаблоны и отклоняет wildcard и IP", () => {
    const input = {
      name: "Окружение",
      description: "",
      imageArtifactRef: "imgart_main",
      tools: [],
      values: [],
      secretBindings: [],
      policy: defaultRuntimeEnvironmentPolicy(),
    };
    input.policy.webAccess = {
      mode: "ALLOWLIST_READ_ONLY",
      rules: [
        {
          domainPattern: "api.example.com",
          protocol: "HTTPS",
          port: 443,
          httpMethods: ["GET", "HEAD", "OPTIONS"],
        },
      ],
    };

    expect(validateEnvironmentInput(input)).toEqual([]);
    const rule = input.policy.webAccess.rules[0];
    expect(rule).toBeDefined();
    if (!rule) return;
    for (const accepted of ["*.example.com", "**.example.com"]) {
      rule.domainPattern = accepted;
      expect(validateEnvironmentInput(input)).toEqual([]);
    }
    for (const rejected of ["*", "127.0.0.1"]) {
      rule.domainPattern = rejected;
      expect(
        validateEnvironmentInput(input).map((problem) => problem.message),
      ).toContain("runtime.errors.webAccessDomain");
    }

    rule.domainPattern = "api.example.com";
    rule.httpMethods = ["GET"];
    expect(validateEnvironmentInput(input)).toEqual([]);
    rule.httpMethods = [];
    expect(
      validateEnvironmentInput(input).map((problem) => problem.message),
    ).toContain("runtime.errors.webAccessMethods");
    rule.httpMethods = ["GET", "GET"];
    expect(
      validateEnvironmentInput(input).map((problem) => problem.message),
    ).toContain("runtime.errors.webAccessMethods");
    rule.httpMethods = ["POST"];
    expect(
      validateEnvironmentInput(input).map((problem) => problem.message),
    ).toContain("runtime.errors.webAccessMethods");
  });

  it("фиксирует единый ограниченный размер редактируемых коллекций", () => {
    expect(runtimeEnvironmentCollectionLimit).toBe(128);
  });
});
