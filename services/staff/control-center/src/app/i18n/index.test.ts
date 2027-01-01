import { describe, expect, it, vi } from "vitest";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { resolve, relative } from "node:path";
import ts from "typescript";
import { parse, compileTemplate } from "vue/compiler-sfc";
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
import { i18n } from "./index";
import integrationPackageSchema from "@/shared/api/generated/integration-package/schema.json";
function entries(value: unknown, prefix = ""): [string, string][] {
  if (typeof value === "string") return [[prefix, value]];
  if (!value || typeof value !== "object") return [];
  return Object.entries(value).flatMap(([key, child]) =>
    entries(child, prefix ? `${prefix}.${key}` : key),
  );
}
const translationRoot = fileURLToPath(new URL("../../", import.meta.url));
// Проверки синтаксиса, шаблона и AST сохраняются отдельно для каждого файла с прежним бюджетом.
const translationSources = readdirSync(translationRoot, {
  recursive: true,
  withFileTypes: true,
})
  .filter(
    (file) =>
      file.isFile() &&
      /\.(?:vue|ts)$/.test(file.name) &&
      !/\.(?:test|d)\.ts$/.test(file.name),
  )
  .map((file) => resolve(file.parentPath, file.name))
  .filter((filename) => !filename.includes("/generated/"))
  .map((filename) => [relative(translationRoot, filename), filename] as const);

describe("Control Center translations", () => {
  it.each(["ru", "en"] as const)(
    "не приписывает неподтверждённое сохранение истории только рабочей папке в %s",
    (locale) => {
      const t = (key: string) => i18n.global.t(key, {}, { locale });
      const reason = t("serverMessages.WORKSPACE_WRITER_UNCONFIRMED");
      const closed = t("runs.closedWriter");
      expect(closed).toContain(reason);
      for (const message of [
        reason,
        t("runs.waitingWriter"),
        t("runs.recipientsNotReady"),
      ]) {
        expect(message).toContain("OpenCode");
        expect(message).toMatch(
          locale === "ru" ? /рабоч[а-я]+ папо?к/ : /workspace/i,
        );
        expect(message).not.toMatch(
          /остановк[иу] записи|workspace shutdown|writer has stopped/i,
        );
      }
      expect(closed).toMatch(
        locale === "ru" ? /последнего шага.*проверьте/ : /latest turn.*Check/,
      );
    },
  );
  it.each(["ru", "en"] as const)(
    "различает паузу в работе и отдельный срок согласования в %s",
    (locale) => {
      const key = "workflows.approvalTimeoutHelp";
      expect(i18n.global.te(key, locale)).toBe(true);
      const help = i18n.global.t(key, {}, { locale });
      if (locale === "ru") {
        expect(help).toContain("не расходует время процесса и этого этапа");
        expect(help).toMatch(/поле пустым.*без ограничения/);
        expect(help).toMatch(/срок согласования истечёт.*завершится с ошибкой/);
      } else {
        expect(help).toContain("pauses the workflow and current step timers");
        expect(help).toMatch(/field blank.*indefinitely/);
        expect(help).toMatch(/approval deadline expires.*workflow fails/);
      }
    },
  );
  it("кратко объясняет подключение модели без смешения языков", () => {
    expect(
      i18n.global.t(
        "assistant.providerAccountRequiredHelp",
        {},
        { locale: "ru" },
      ),
    ).toBe("Подключите аккаунт модели, чтобы начать диалог.");
    expect(
      i18n.global.t("assistant.openProviderAccounts", {}, { locale: "ru" }),
    ).toBe("Перейти к аккаунтам моделей");
  });
  it.each([
    ["ru", "Список узлов"],
    ["en", "Node list"],
  ] as const)("называет список узлов в %s без fallback", (locale, label) => {
    expect(i18n.global.te("runs.nodeList", locale)).toBe(true);
    expect(i18n.global.t("runs.nodeList", {}, { locale })).toBe(label);
  });
  it.each([
    ["ru", "Да", "Нет"],
    ["en", "Yes", "No"],
  ] as const)(
    "явно переводит обе boolean подписи в %s без fallback или сырого ключа",
    (locale, yes, no) => {
      for (const [key, expected] of [
        ["common.yes", yes],
        ["common.no", no],
      ] as const) {
        expect(i18n.global.te(key, locale), key).toBe(true);
        expect(i18n.global.t(key, {}, { locale }), key).toBe(expected);
      }
    },
  );
  it.each(["ru", "en"] as const)(
    "объясняет сохранение рецепта, проверку сборки и отдельную публикацию в %s",
    (locale) => {
      const translations = new Map(
        entries(i18n.global.getLocaleMessage(locale)),
      );
      for (const key of [
        "systemImageNextSteps",
        "roleImageCreateNextSteps",
        "roleImageUpdateNextSteps",
      ]) {
        const text = translations.get(`assistant.planEditor.${key}`);
        expect(text, key).toBeDefined();
        if (locale === "ru") {
          expect(text).toMatch(
            /Подтверждение (?:сохранит|создаст).*рецепт.*проверьте состояние сборки.*После успешного допуска отдельно опубликуйте образ.*выберите его в окружении/,
          );
          expect(text).not.toMatch(/начнётся сборка|поставит.*в очередь/);
        } else {
          expect(text).toMatch(
            /Confirmation (?:saves|creates).*recipe.*check the build status.*After successful admission, publish the image separately.*select it in the.*environment/,
          );
          expect(text).not.toMatch(/queues|starts the build/);
        }
      }
    },
  );
  it("переводит каждое поле схемы пакета интеграции", () => {
    const keys = new Set<string>();
    const visited = new Set<object>();
    function visit(value: unknown): void {
      if (!value || typeof value !== "object" || visited.has(value)) return;
      visited.add(value);
      if (Array.isArray(value)) {
        value.forEach(visit);
        return;
      }
      const record = value as Record<string, unknown>;
      if (record.properties && typeof record.properties === "object")
        Object.keys(record.properties).forEach((key) => keys.add(key));
      Object.values(record).forEach(visit);
    }
    visit(integrationPackageSchema);
    const missing = [...keys].filter(
      (key) =>
        !i18n.global.te(`managed.packageFields.${key}`, "ru") ||
        !i18n.global.te(`managed.packageFields.${key}`, "en"),
    );
    expect(missing.sort()).toEqual([]);
  });
  it("переводит все состояния узла графа выполнения", () => {
    for (const state of [
      "PLANNED",
      "QUEUED",
      "RUNNING",
      "WAITING",
      "SUCCEEDED",
      "FAILED",
      "CANCELLED",
      "SKIPPED",
    ]) {
      expect(i18n.global.te(`states.${state}`, "ru"), state).toBe(true);
      expect(i18n.global.te(`states.${state}`, "en"), state).toBe(true);
    }
  });
  it("проверяет непустой набор исходных Vue и TypeScript файлов", () => {
    expect(translationSources.length).toBeGreaterThan(0);
  });
  it.each(translationSources)(
    "разрешает статические ключи без показа идентификаторов в UI: %s",
    (_name, filename) => {
      const root = translationRoot;
      const keys = new Set(
        entries(i18n.global.getLocaleMessage("ru")).map(([key]) => key),
      );
      const missing = new Set<string>();
      function check(source: string, filename: string): void {
        const ast = ts.createSourceFile(
          filename,
          source,
          ts.ScriptTarget.Latest,
          true,
          ts.ScriptKind.TS,
        );
        function visit(node: ts.Node): void {
          if (ts.isCallExpression(node)) {
            const callee = node.expression;
            const name = ts.isIdentifier(callee)
              ? callee.text
              : ts.isPropertyAccessExpression(callee)
                ? callee.name.text
                : "";
            const arg = node.arguments[0];
            if (
              (name === "t" || name === "$t") &&
              arg &&
              ts.isStringLiteralLike(arg) &&
              !keys.has(arg.text)
            )
              missing.add(`${relative(root, filename)}: ${arg.text}`);
          }
          ts.forEachChild(node, visit);
        }
        visit(ast);
      }
      const source = readFileSync(filename, "utf8");
      if (filename.endsWith(".vue")) {
        const parsed = parse(source, { filename });
        expect(parsed.errors, filename).toEqual([]);
        if (parsed.descriptor.script)
          check(parsed.descriptor.script.content, filename);
        if (parsed.descriptor.scriptSetup)
          check(parsed.descriptor.scriptSetup.content, filename);
        if (parsed.descriptor.template) {
          const template = compileTemplate({
            source: parsed.descriptor.template.content,
            filename,
            id: "translation-check",
            compilerOptions: { expressionPlugins: ["typescript"] },
          });
          expect(template.errors, filename).toEqual([]);
          check(template.code, filename);
        }
      } else check(source, filename);
      expect([...missing].sort()).toEqual([]);
    },
  );
  it("имеет явные переводы каждого русского ключа без скрытого fallback в английский интерфейс", () => {
    const ru = entries(i18n.global.getLocaleMessage("ru"));
    const en = entries(i18n.global.getLocaleMessage("en"));
    const englishKeys = new Set(en.map(([key]) => key));
    expect([...englishKeys].sort()).toEqual(ru.map(([key]) => key).sort());
    expect
      .soft(ru.map(([key]) => key).filter((key) => !englishKeys.has(key)))
      .toEqual([]);
    expect
      .soft(
        en
          .filter(
            ([key, value]) =>
              key !== "common.russian" && /[А-Яа-яЁё]/u.test(value),
          )
          .map(([key]) => key),
      )
      .toEqual([]);
  });
});
