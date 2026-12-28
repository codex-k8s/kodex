#!/usr/bin/env sh
set -eu

repository_root="$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)"
python3 - "$repository_root" <<'PY'
import json
from pathlib import Path
import re
import sys

root = Path(sys.argv[1])
policy = root / "deploy/k8s/base/internal-rpc-authority-publisher/authority-policy.json"
migrations = root / "services/internal/control-plane/cmd/cli/migrations"

# Разрешён только точный CHECK списка исполнителей. Произвольный SQL нельзя
# проверять сравнением найденных в нём строковых литералов.
name = "worker_grant_high_watermarks_workload_id_check"
table = r"ALTER\s+TABLE\s+control_plane\.worker_grant_high_watermarks\s+"
drop = rf"DROP\s+CONSTRAINT\s+(?:IF\s+EXISTS\s+)?{name}"
literal = r"'[a-z][a-z0-9-]*'"
replacement = re.compile(
    table + rf"(?:{drop}\s*,\s*)?ADD\s+CONSTRAINT\s+{name}\s+"
    rf"CHECK\s*\(\s*workload_id\s+IN\s*\(\s*({literal}(?:\s*,\s*{literal})*)\s*\)\s*\)",
    re.IGNORECASE | re.ASCII,
)


def changes(text):
    if name not in text.lower():
        return
    up = re.split(r"(?m)^-- \+goose Down\s*$", text, maxsplit=1)[0]
    for statement in re.sub(r"(?m)--[^\n]*", "", up).split(";"):
        # Чтение conname из pg_constraint в проверке предшественника не меняет DDL.
        if name not in statement.lower() or not re.search(r"\bconstraint\b", statement, re.I):
            continue
        match = replacement.fullmatch(statement.strip())
        yield set(re.findall(r"'([^']+)'", match[1])) if match else None


# Отрицательные примеры следуют за корректным ограничением. Обе ошибки
# раньше оставляли тест зелёным при полном совпадении списка литералов.
alter = "ALTER TABLE control_plane.worker_grant_high_watermarks"
sample = f"{alter} ADD CONSTRAINT {name} CHECK (workload_id IN ('worker'))"
remove = f"{alter} DROP CONSTRAINT IF EXISTS {name}"
for invalid in (remove, sample.replace("))", ") OR TRUE)")):
    if list(changes(f"-- +goose Up\n{sample}; {invalid};")) != [{"worker"}, None]:
        sys.exit("unsafe worker grant constraint accepted")

producers = json.loads(policy.read_text())["policy"]["authority_proof_producers"]
expected = {p["caller_workload_id"] for p in producers if p["application_credential"] == "PLATFORM_WORKER_GRANT"}
actual = None
latest = "unknown"
# Имена миграций начинаются с 14 цифр. Значимо только последнее изменение в Up.
for path in sorted(migrations.glob("[0-9]*.sql")):
    for updated in changes(path.read_text()):
        actual, latest = updated, path.name
if not actual:
    sys.exit(f"platform worker grant workload constraint missing or unsupported in {latest}")
if actual != expected:
    sys.exit(f"platform worker grant workload mismatch in {latest}: {sorted(actual ^ expected)}")
print("platform worker grant workload contract: PASS")
PY
