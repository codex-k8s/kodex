import { spawnSync } from "node:child_process";
import { mkdir, readFile, readdir, rename, rm } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { withFrontendCodegen } from "./frontend-codegen-barrier.mjs";

if (process.argv.length !== 2)
  throw new Error("OpenAPI generator arguments are not supported");
const root = fileURLToPath(new URL("..", import.meta.url));
const staging = join(root, ".kodex-codegen/openapi/next");
const target = join(root, "src/shared/api/generated/openapi");

async function files(dir) {
  const entries = await readdir(dir, { recursive: true, withFileTypes: true });
  if (entries.some((entry) => !entry.isFile() && !entry.isDirectory()))
    throw new Error("Unexpected SDK entry");
  return entries
    .filter((entry) => entry.isFile())
    .map((entry) => join(entry.parentPath, entry.name).slice(dir.length + 1));
}

await withFrontendCodegen("openapi", async () => {
  const result = spawnSync(
    process.execPath,
    [
      fileURLToPath(
        new URL(
          "../node_modules/@hey-api/openapi-ts/bin/run.js",
          import.meta.url,
        ),
      ),
      "-f",
      "openapi-ts.config.mjs",
    ],
    {
      cwd: root,
      stdio: "inherit",
      timeout: 120_000,
    },
  );
  if (result.error || result.status !== 0)
    throw new Error("Frontend OpenAPI code generation failed");
  // Генератор сначала чистит каталог. Действующий клиент Vite доступен до
  // успешного завершения генерации, одинаковые модули не вызывают перезагрузку.
  const next = new Set(await files(staging));
  if (
    !["index.ts", "types.gen.ts", "sdk.gen.ts", "client.gen.ts"].every((name) =>
      next.has(name),
    )
  )
    throw new Error("Incomplete generated SDK");
  await mkdir(target, { recursive: true });
  const previous = new Set(await files(target));
  for (const name of next) {
    const source = join(staging, name);
    const destination = join(target, name);
    if (
      previous.has(name) &&
      (await readFile(source)).equals(await readFile(destination))
    )
      continue;
    await mkdir(dirname(destination), { recursive: true });
    await rename(source, destination);
  }
  for (const name of previous)
    if (!next.has(name)) await rm(join(target, name));
  await rm(staging, { recursive: true });
});
