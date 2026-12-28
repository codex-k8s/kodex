"""Адресная очистка локальных кэшей через закрытые профили исполнителей."""

import json
import os
from pathlib import Path
import re
import sys
import uuid

import portable_wizard as wizard
from portable_local_history import LocalHistory
from portable_operation import (INVALID, OperationPanel, Review, digest, invoke, prior,
                                reconcile, witness, workspace)

STEPS = {"build": "Кэш BuildKit", "oci": "Архивы OCI", "host": "Образы Docker",
         "go": "Кэш компиляции Go", "material": "Временные копии cosign"}
ACTIONS = {"list": "Найти записи", "review": "Проверить", "apply": "Очистить…", "readback": "Сверить результат"}
TOOLS = {"build": "build", "oci": "oci", "host": "host-image", "go": "go-build", "material": "material-install"}
PROFILES = ("shared", "kodex-realtime-1797", "kodex-personal-2145")
BUILDERS = ("kodex-local-dev", "default")
FILES = ("go", "material")
INFO = ("Выберите записи после поиска. Защищённые и занятые объекты исключены. "
        "Сохраняйте каталог до сверки. Объём на диске зависит от общих слоёв.")
PLANS = ("Проверка создаст в личном каталоге адресный план на 15 минут. Очистка возможна "
         "только для файлов из этого плана. Файлы с изменёнными атрибутами защищены.")


def parameters(step, fields):
    if step == "go":
        profile, age = fields["profile"], fields["goage"]
        wizard.require(profile in PROFILES and age in ("72", "24", "Без ограничения") and
                       (age != "Без ограничения" or profile == PROFILES[-1]), INVALID)
        return ["--profile", profile] + (["--drain-idle-personal"] if age == "Без ограничения"
                                        else ["--minimum-age-hours", age])
    if step == "build":
        builder, age = fields["builder"], fields["age"]
        wizard.require(builder in BUILDERS and age in ("24", "4", "1"), INVALID)
        return ["--builder", builder, "--minimum-age-hours", age]
    return []


def cli(step, mode, args):
    raw = invoke([sys.executable, "-B", "tools/dev/local-" + TOOLS[step] + "-cache.py", mode, *args], 420,
                 keep=16 << 20)
    return json.loads(raw, object_pairs_hook=wizard.unique_fields)


def inventory(step, params):
    data = cli(step, "audit", params)
    key = {"build": "records", "oci": "archives", "host": "images"}[step]
    name = "name" if step == "oci" else "id"
    wizard.require(data.get("status", "PASS") == "PASS" and data["mode"].lower() == "audit", INVALID)
    rows = {item[name]: item for item in data[key]}
    wizard.require(len(rows) == len(data[key]), INVALID)
    if step == "build":
        all_ids = set(data["allRecordIDs"])
        wizard.require(rows.keys() <= all_ids, INVALID)
        return rows, all_ids
    return {key: item for key, item in rows.items() if item["state"] == "OBSOLETE"}, set(rows)


def selection(step, params, fields):
    rows, _ = inventory(step, params)
    keys = sorted(fields["selected"])
    wizard.require(0 < len(keys) <= {"build": 128, "host": 32, "oci": 256}[step] and
                   len(set(keys)) == len(keys) and set(keys) <= rows.keys(), INVALID)
    chosen = [rows[key] for key in keys]
    args = params.copy()
    for key, item in zip(keys, chosen):
        if step == "build":
            args.extend(["--targetid", key, "--expected-fingerprint", item["fingerprint"]])
        else:
            args.extend(["--target", key + "@" + item["manifestDigest"] if step == "oci" else key])
    selected = "\n".join(keys[:5]) + (f"\nИ ещё {len(keys)-5}" if len(keys) > 5 else "")
    details = f"Удалить выбранные записи ({len(keys)})\n{selected}"
    if step == "build":
        details += f"\n{params[1]} · старше {params[3]} ч. Следующая сборка может занять больше времени."
    if step == "host":
        details += "\nЗащита образов рассчитана на локальные узлы k3d-kodex."
    return dict(keys=keys, selection=digest(chosen)), args, details


def file_plan(step, params, folder, approved):
    if approved is None:
        filename = uuid.uuid4().hex + ".cache-plan.json"
        report = cli(step, "audit", [*params, "--output-plan", str(folder / filename)])
        wizard.require(report["status"] == "PASS" and report["outputPlan"] == str(folder / filename), INVALID)
        fingerprint = report["fingerprint"]
    else:
        filename, fingerprint = approved.binding[1]["filename"], approved.binding[1]["fingerprint"]
    plan = plan_data(folder, filename, fingerprint)
    count = len(plan["records"])
    if approved is None:
        wizard.require(count == report["recordCount"] and plan["totalBytes"] == report["totalBytes"], INVALID)
    details = (f"Удалить файлы ({count}) · {plan['totalBytes']} байт\n{plan['root']}\n"
               f"Старше {plan['ageHours']} ч.\nПлан {filename}")
    if step == "go" and "--drain-idle-personal" in params:
        details += "\nВозраст не ограничен. Продолжайте только после остановки сборок личного профиля."
    args = [*params, "--plan", str(folder / filename), "--expected-fingerprint", fingerprint]
    if step == "material":
        args.append("--apply")
    return dict(filename=filename, fingerprint=fingerprint, count=count), args, details


def plan_data(folder, filename, fingerprint):
    wizard.require(re.fullmatch(r"[a-f0-9]{32}\.cache-plan\.json", filename) and
                   wizard.HEX.fullmatch(fingerprint), INVALID)
    raw = wizard.read_file(folder / filename, 128 << 20, private=True)
    data = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    wizard.require(data.pop("fingerprint") == fingerprint == digest(data), INVALID)
    return data


def remaining_files(plan):
    root = Path(plan["root"])
    wizard.require(root.resolve(strict=True) == root and root.is_absolute(), INVALID)

    def check(folder, expected):
        stat = folder.lstat()
        wizard.require([stat.st_dev, stat.st_ino, stat.st_uid, stat.st_gid, stat.st_mode] == expected, INVALID)

    check(root, plan["rootIdentity"])
    remaining = 0
    for item in plan["records"]:
        key, name = item["path"].split("/")
        wizard.require(key not in ("", ".", "..") and name not in ("", ".", ".."), INVALID)
        check(root / key, plan["shards"][key] if "shards" in plan else item["directoryIdentity"])
        try:
            (root / key / name).lstat()
            remaining += 1
        except FileNotFoundError:
            pass
    check(root, plan["rootIdentity"])
    return remaining


def readback(folder, history, step, params):
    with wizard.lock_directory(folder):
        group = history.latest()
        if not group:
            return "В этом каталоге ещё нет попыток."
        record = prior(folder, group)
        proof = wizard.read_json(folder / (record["attempt"] + ".cache.json"))
        wizard.require(record["action"] == step and record["evidence"] == witness(digest(proof)) and
                       proof["params"] == params and proof["step"] == step, INVALID)
        if step in FILES:
            remaining = remaining_files(plan_data(folder, proof["filename"], proof["fingerprint"]))
        else:
            _, current = inventory(step, params)
            remaining = len(current.intersection(proof["keys"]))
        state = "VERIFIED" if remaining == 0 else "RESUMABLE"
        reconcile(folder, group, step, state, {"remaining": remaining}, evidence=digest(proof))
        result = ("Выбранные записи отсутствуют." if not remaining else
                  f"Сохранилось записей или замен по тому же адресу · {remaining}. Перед очисткой проверьте новый план.")
        return result + "\nПопытка " + record["attempt"]


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    step = next(key for key, title in STEPS.items() if title == fields["step"])
    params = parameters(step, fields)
    if action == "list":
        wizard.require(step not in FILES, INVALID)
        rows, _ = inventory(step, params)
        return [(key, item.get("size", item.get("bytes"))) for key, item in sorted(rows.items())]
    folder = workspace(fields["directory"])
    history = LocalHistory(folder, "local-cache", digest([step, params, os.getuid()]))
    if action == "readback":
        return readback(folder, history, step, params)
    wizard.require(action == "review" or isinstance(approved, Review) and approved.action == step, INVALID)
    if step in FILES:
        proof, args, details = file_plan(step, params, folder, approved)
        if not proof["count"]:
            return "Нет подходящих файлов."
    else:
        proof, args, details = selection(step, params, fields)
    proof.update(step=step, params=params)
    review = Review(step, f"{STEPS[step]}\n{details}", (str(folder), proof))
    if action == "review":
        return review

    def apply(group):
        record = prior(folder, group)
        wizard.write_json(folder / (record["attempt"] + ".cache.json"), proof)
        result = cli(step, "prune", args)
        if step in FILES:
            wizard.require(result["status"] == "PASS" and
                           result["removedCount"] + result.get("skippedChangedOrAbsent", 0) == proof["count"], INVALID)
            return (f"Удалено файлов · {result['removedCount']}. "
                    f"Пропущено · {result.get('skippedChangedOrAbsent', 0)}. Сверьте результат.")
        if step == "build":
            wizard.require(result["status"] == "PASS" and
                           sorted(item["id"] for item in result["outcomes"] if item["effect"] == "ABSENT_AFTER")
                           == proof["keys"], INVALID)
        else:
            wizard.require(result["mode"] == "PRUNE" and
                           sorted(item["name"] if step == "oci" else item for item in result["removed"])
                           == proof["keys"], INVALID)
        return f"Удалено записей · {len(proof['keys'])}. Сверьте результат."

    return history.perform(digest(proof), review, approved, apply)


class LocalCachePanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        from tkinter import ttk
        super().__init__(parent, "Локальные кэши", INFO)
        self.field("step", "Вид кэша", options=list(STEPS.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        self.rows = {}
        for step, key, title, options in (("build", "builder", "Сборщик", BUILDERS),
                                          ("build", "age", "Минимальный возраст, ч", ("24", "4", "1")),
                                          ("go", "profile", "Профиль", PROFILES),
                                          ("go", "goage", "Минимальный возраст, ч", ("72", "24", "Без ограничения"))):
            row = self.page.grid_size()[1]
            self.field(key, title, options=options)
            self.rows[row] = step, self.page.grid_slaves(row=row)
        row = self.page.grid_size()[1]
        self.items = ttk.Treeview(self.page, columns=("item", "size"), show="headings", height=7)
        self.items.heading("item", text="Запись")
        self.items.heading("size", text="Размер")
        self.items.column("item", width=560)
        self.items.column("size", width=110)
        self.items.grid(row=row, column=0, columnspan=2, sticky="ew")
        self.bar = ttk.Scrollbar(self.page, command=self.items.yview)
        self.items.configure(yscrollcommand=self.bar.set)
        self.bar.grid(row=row, column=2, sticky="ns")
        self.items.bind("<<TreeviewSelect>>", self.selected)
        self.controls.append(self.items)
        self.bind(ACTIONS, execute, INFO)

    def selected(self, *_):
        if not self.pending:
            self.approved = None
            self.status.set(f"Выбрано записей · {len(self.items.selection())}. Нажмите «Проверить».")
            self.refresh()

    def invalidate(self, *_):
        step = next(key for key, title in STEPS.items() if self.values["step"].get() == title)
        self.items.delete(*self.items.get_children())
        self.info = PLANS if step in FILES else INFO
        for key, controls in self.rows.values():
            for control in controls:
                control.grid() if key == step else control.grid_remove()
        for control in (self.items, self.bar):
            control.grid_remove() if step in FILES else control.grid()
        button = self.action_buttons["list"]
        if step in FILES:
            button.pack_forget()
        elif not button.winfo_manager():
            button.pack(side="left", padx=3, before=self.action_buttons["review"])
        super().invalidate()

    def fields(self):
        return super().fields() | {"selected": list(self.items.selection())}

    def start(self, action):
        if action != "list":
            return super().start(action)
        self.invalidate()
        fields = self.fields()

        def display(rows):
            for name, size in rows:
                self.items.insert("", "end", iid=name, values=(name, size))
            self.status.set(f"Доступно записей · {len(rows)}. Для выбора нескольких используйте Ctrl или Shift.")

        self.run(lambda: execute(action, fields), display, "Не удалось проверить кэш и права.", "Проверка кэша…")
