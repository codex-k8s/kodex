// Формат файлов и ограничения совпадают с tools/dev/workspace_packages.py.
// Профиль зеркала, файлы и право на публикацию остаются у оператора.
export interface PackageLine {
  manager: "pip" | "npm";
  name: string;
  version: string;
  sha256: string;
}
export const catalogLimit = 512;
const wheel =
  /^([a-zA-Z0-9][a-zA-Z0-9._]*)-([0-9][a-zA-Z0-9._+!]*)(?:-[0-9][a-zA-Z0-9_]*)?(?:-[a-zA-Z0-9_.]+){3}\.whl$/;
const npmName = /^(?:@[a-z0-9][a-z0-9._-]*\/)?[a-z0-9][a-z0-9._-]*$/;
const exactVersion =
  /^(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}(?:-[a-zA-Z0-9.-]+)?$/;
const digest = /^[a-f0-9]{64}$/;
export function workspaceCatalog(lines: readonly PackageLine[]) {
  if (lines.length < 1 || lines.length > catalogLimit)
    return { error: "size", row: 0 } as const;
  const pip: { wheel: string; sha256: string }[] = [];
  const npm: { name: string; version: string; sha256: string }[] = [];
  const names = new Set<string>();
  const archives = new Set<string>();
  for (const [index, item] of lines.entries()) {
    const row = index + 1;
    const { name, version, sha256 } = item;
    if (!digest.test(sha256)) return { error: "hash", row } as const;
    let key: string;
    if (item.manager === "pip") {
      const match = name.length <= 225 ? wheel.exec(name) : null;
      if (!match?.[1] || version !== "")
        return { error: "wheel", row } as const;
      key = "pip:" + match[1].toLowerCase().replace(/[._]+/g, "-");
      pip.push({ wheel: name, sha256 });
    } else {
      const path =
        "/npm/" +
        name +
        "/-/" +
        name.slice(name.lastIndexOf("/") + 1) +
        "-" +
        version +
        ".tgz";
      if (
        !npmName.test(name) ||
        !exactVersion.test(version) ||
        path.length >= 512
      )
        return { error: "npm", row } as const;
      key = "npm:" + name;
      if (archives.has(sha256)) return { error: "archive", row } as const;
      archives.add(sha256);
      npm.push({ name, version, sha256 });
    }
    if (names.has(key)) return { error: "duplicate", row } as const;
    names.add(key);
  }
  return { text: JSON.stringify({ pip, npm }, null, 2) + "\n" } as const;
}

export async function catalogDownload(text: string) {
  const bytes = new TextEncoder().encode(text);
  const sum = await crypto.subtle.digest("SHA-256", bytes);
  const hash = Array.from(new Uint8Array(sum), (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");
  return { hash, file: new Blob([bytes], { type: "application/json" }) };
}
