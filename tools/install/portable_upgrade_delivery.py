"""Подготовка обновления, проверка миграции и продолжение частичной установки из графического мастера."""

from contextlib import contextmanager
import json
from pathlib import Path
import sys

import bootstrap_completion as completion
import bootstrap_upgrade as upgrade
import portable_wizard as wizard
import portable_workload_profile as workloads
from portable_maintenance import ACTIONS, DocumentPanel
from portable_operation import INVALID, Review, Scope, invoke, perform, receipt, reconcile, workspace
from portable_release_steps import target

STEPS = {
    "prepare": "Собрать манифест обновления",
    "capture": "Получить квитанцию обновления",
    "apply": "Обновить после миграции",
    "observe": "Сверить обновление после миграции",
    "resume": "Продолжить частичную установку",
    "inspect": "Сверить продолжение установки",
}
TITLES = {
    "previous": "Прежний манифест", "target": "Новый манифест", "render": "Собранный манифест обновления",
    "original": "Прежняя квитанция", "receipt": "Квитанция обновления",
    "configuration": "Настройки подключения (installation.json)", "dossier": "Досье принятой миграции",
    "component": "Новый профиль образов", "previous-component": "Промежуточный профиль образов",
    "lock": "Базовый файл версий образов",
}
REQUIRED = {
    "prepare": ("previous", "target"),
    "capture": ("previous", "target", "render", "original"),
    "apply": ("configuration", "render", "receipt"),
    "observe": ("configuration", "render", "receipt"),
    "resume": (), "inspect": (),
}
OPTIONAL = {"apply": ("dossier",), "observe": ("dossier",),
            "resume": ("component", "lock", "previous-component")}
SCHEMAS = {"Обычная схема": "plain", "С резервированием": "backup"}
APPARMOR = {"Не менять": None, "Профиль Kodex": "kodex-provider-runtime", "Убрать проекцию": ""}
POLICY = {
    "preserve": ("Наблюдаемость", ("Сохранить", "Отключить")),
    "buildkit": ("Профиль BuildKit", ("standard", "nested-userns")),
    "api": ("Маршруты Kubernetes API", ("Сохранить", "Исправить")),
    "egress": ("Чтение ключей шлюзом", ("Сохранить", "Исправить")),
    "apparmor": ("Песочница AppArmor", tuple(APPARMOR)),
    "scanner": ("ClamAV", wizard.OPTIONS["clamav_mode"]),
    "antivirus": ("Проверка артефактов", wizard.OPTIONS["artifact_antivirus_mode"]),
    "storage": ("Хранилище ClamAV", wizard.OPTIONS["clamav_storage_profile"]),
}
HELP = ("Для продолжения укажите исходный каталог установки. Для обновления выберите отдельный каталог. "
        "Сверьте отпечатки с ведомостью поставки. Квитанцию для обновления одной схемы используйте на вкладке установки.")


def documents(step, fields):
    files, hashes = {}, {}
    for key in REQUIRED[step] + OPTIONAL.get(step, ()):
        if key not in REQUIRED[step] and not fields.get(key):
            continue
        path = wizard.path_of(fields[key])
        wizard.require(path.resolve() == path, INVALID)
        files[key] = path
        hashes[key] = wizard.checksum(wizard.read_file(path, wizard.RENDER_SIZE_LIMIT, private=True))
    wizard.require(len(set(files.values())) == len(files), INVALID)
    return files, hashes


def describe(raw):
    record = upgrade.installation(upgrade.decode_render(raw))
    return record["source.sha"], json.loads(record["schema-heads.json"], object_pairs_hook=wizard.unique_fields)


def prepare(files, schema):
    old = wizard.read_file(files["previous"], 8 << 20, private=True)
    new = wizard.read_file(files["target"], 8 << 20, private=True)
    source, before = describe(old)
    revision, after = describe(new)
    profile = dict(schema=upgrade.SCHEMA, managed_by="git", schema_profile=SCHEMAS[schema],
                   previous_source_sha=source, target_source_sha=revision,
                   previous_render_sha256=wizard.checksum(old), target_render_sha256=wizard.checksum(new),
                   from_schema_heads=before, to_schema_heads=after)
    if before == after:
        profile.update(schema=upgrade.IMAGE_SCHEMA, upgrade_kind=upgrade.IMAGE_KIND)
    return profile, upgrade.render_bytes(upgrade.prepare(old, new, profile))


def prepare_step(action, fields, folder, approved):
    files, hashes = documents("prepare", fields)
    profile, raw = prepare(files, fields["schema"])
    wizard.require(hashes["previous"] == profile["previous_render_sha256"] and
                   hashes["target"] == profile["target_render_sha256"], INVALID)
    digest = wizard.checksum(raw)
    output = folder / ("upgrade-" + digest + ".yaml")
    summary = [STEPS["prepare"] + " · " + fields["schema"],
               "Исходники · " + profile["previous_source_sha"] + " → " + profile["target_source_sha"],
               "Схема · " + str(profile["from_schema_heads"]["control-plane"]) + " → " +
               str(profile["to_schema_heads"]["control-plane"]),
               "Прежний манифест · " + hashes["previous"], "Новый манифест · " + hashes["target"],
               ("История пяти заданий сохранена." if profile["schema"] == upgrade.IMAGE_SCHEMA else
                "После миграции потребуется новая квитанция."),
               "Подключённые службы оператора требуют отдельной проверки выпуска. "
               "До смены схемы откройте «Копия базы» и проверьте пробное восстановление.",
               "Результат · " + output.name]
    review = Review("prepare", "\n".join(summary), (files, hashes, digest, output, folder.stat().st_ino))
    if action == "review":
        return review
    if action == "apply":
        wizard.require(review == approved, INVALID)
        with wizard.lock_directory(folder):
            if not output.exists():
                upgrade.write_new(output, raw)
                wizard.sync_directory(folder)
    wizard.require(wizard.read_file(output, 8 << 20, private=True) == raw, INVALID)
    return "Проверен файл · " + output.name + "\nSHA-256 · " + digest


def capture_step(action, fields, folder, approved):
    files, hashes = documents("capture", fields)
    digest = fields["receipt-sha"]
    wizard.require(digest == hashes["original"], INVALID)
    previous = completion.load(files["original"], digest, True, previous_upgrade=True)
    raw = wizard.read_file(files["render"], 8 << 20, private=True)
    profile, _ = upgrade.render_profile(upgrade.decode_render(raw))
    wizard.require(profile["previous_render_sha256"] == hashes["previous"] and
                   profile["target_render_sha256"] == hashes["target"], INVALID)
    with target(fields) as (pinned, identity):
        uid = wizard.namespace_uid(pinned, "kodex-system")
        wizard.require(previous["cluster_uid"] == identity[1] and previous["namespace_uid"] == uid, INVALID)
        output = folder / ("completion-" + hashes["render"] + ".json")
        summary = [STEPS["capture"], fields["context"] + " · " + identity[1], "kodex-system · " + uid,
                   "Ревизия · " + profile["target_source_sha"], "Прежняя квитанция · " + digest,
                   "Манифест · " + hashes["render"], "Запись в личный каталог · " + output.name]
        review = Review("capture", "\n".join(summary), (files, hashes, identity, output, folder.stat().st_ino))
        if action == "review":
            return review
        if action == "apply":
            wizard.require(review == approved, INVALID)
            with wizard.lock_directory(folder):
                wizard.require(not output.exists() and not output.is_symlink() and
                               documents("capture", fields) == (files, hashes), INVALID)
                invoke([sys.executable, "-B", str(wizard.ROOT / "tools/install/bootstrap_upgrade.py"), "capture",
                        "--previous-render", str(files["previous"]), "--target-render", str(files["target"]),
                        "--render", str(files["render"]), "--previous-receipt", str(files["original"]),
                        "--previous-receipt-sha256", digest, "--context", pinned["context"],
                        "--kubeconfig", pinned["kubeconfig"], "--output", str(output)], 900,
                       kubeconfig=pinned["kubeconfig"])
        receipt_sha = wizard.checksum(wizard.read_file(output, 4 << 20, private=True))
        current = completion.load(output, receipt_sha, True)
        origin = upgrade.IMAGE_ORIGIN if profile["schema"] == upgrade.IMAGE_SCHEMA else upgrade.ORIGIN
        wizard.require(current["origin"] == origin and current["cluster_uid"] == identity[1] and
                       current["namespace_uid"] == uid and current["evidence"]["previous_receipt_sha256"] == digest,
                       INVALID)
        completion.verify_render_pin(current, hashes["render"])
        next_step = ("Проверьте очередь на вкладке установки." if origin == upgrade.IMAGE_ORIGIN else
                     "Перейдите к обновлению после миграции.")
        return f"Квитанция · {output.name}\nSHA-256 · {receipt_sha}\n{next_step}"


def upgrade_command(step, files, hashes, pinned, config, folder, identity):
    cmd = wizard.installation_command(config | pinned,
                                      "upgrade" if step == "apply" else "readback", folder,
                                      target=identity, completion=(files["receipt"], hashes["receipt"]))
    cmd.append("--allow-reconciled-bootstrap-completion")
    if step == "apply":
        cmd.extend(("--preimage-directory", str(folder / ("preimage-" + hashes["render"]))))
    if "dossier" in files:
        cmd.extend(("--migration-adoption-dossier", str(files["dossier"])))
    return cmd


@contextmanager
def upgrade_target(config):
    with target(config) as (pinned, identity):
        if "oidc_ca_file" not in config:
            yield pinned, identity
            return
        with wizard.sealed_connection(config) as (sealed, hashes):
            wizard.require(hashes | {"oidcCASHA256": None} == identity[0], INVALID)
            yield sealed, (hashes, *identity[1:])


def change_step(step, action, fields, folder, approved):
    files, hashes = documents(step, fields)
    wizard.require(hashes["receipt"] == fields["receipt-sha"], INVALID)
    proof = completion.load(files["receipt"], hashes["receipt"], True)
    wizard.require(proof["origin"] in (upgrade.ORIGIN, completion.ADOPTION_ORIGIN) and
                   (proof["origin"] == completion.ADOPTION_ORIGIN) == ("dossier" in files), INVALID)
    completion.verify_render_pin(proof, hashes["render"])
    config = wizard.validate(wizard.read_json(files["configuration"]))
    wizard.require(all(config[key] == fields[key] for key in ("context", "kubeconfig")), INVALID)
    # Сохранённые сетевые настройки принадлежат этой установке. Режимы образов и сканера читаем из нового манифеста.
    config = wizard.render_options({k: v for k, v in config.items() if k not in wizard.OPTIONS} |
                                   dict(render=str(files["render"]), render_sha256=hashes["render"]))
    cluster, namespace = proof["cluster_uid"], proof["namespace_uid"]
    scope = Scope("migration-upgrade", cluster, hashes["render"])
    if action == "receipt":
        return receipt(folder, scope, STEPS)
    with upgrade_target(config) as (pinned, identity):
        wizard.require(cluster == identity[1] and namespace == wizard.namespace_uid(pinned, "kodex-system"), INVALID)
        details = [STEPS[step], config["context"] + " · " + cluster, "kodex-system · " + namespace,
                   "Манифест · " + hashes["render"], "Квитанция · " + hashes["receipt"],
                   "Исполнитель · " + identity[2]]
        if "dossier" in hashes:
            details.append("Досье · " + hashes["dossier"])
        if step == "apply":
            details.append("Обновление ресурсов и перезапуск служб остановят обслуживание. "
                           "Подтвердите резервную копию и окно работ. Миграция не повторяется. "
                           "При подключённой службе копирования заранее проверьте её выпуск и пробное "
                           "восстановление на вкладке «Копия базы». Службы оператора обновляются отдельно.")
        review = Review(step, "\n".join(details), (files, hashes, identity, config, folder, folder.stat().st_ino))
        if action == "review":
            return review

        def validate():
            wizard.require(documents(step, fields) == (files, hashes) and
                           wizard.namespace_uid(pinned, "kube-system") == cluster and
                           wizard.namespace_uid(pinned, "kodex-system") == namespace, INVALID)

        def run():
            command = upgrade_command(step, files, hashes, pinned, config, folder,
                                      dict(clusterUID=cluster, namespaceUID=namespace))
            invoke(command, 3600, kubeconfig=pinned["kubeconfig"],
                   tls={key: config[key] for key in wizard.TLS_IPS if key in config})
            validate()
            return "Штатная сверка обновления завершена."

        if step == "apply":
            return perform(folder, scope, review, approved, run, evidence=files["receipt"], validate=validate)
        wizard.require(review == approved, INVALID)
        with wizard.lock_directory(folder):
            validate()
            message = run()
            reconcile(folder, scope, "apply", "VERIFIED", hashes, evidence=files["receipt"])
            return message


def selected_profile(fields, hashes):
    for key, (_, choices) in POLICY.items():
        wizard.require(fields[key] in choices, INVALID)
    return workloads.Profile(
        preserve=fields["preserve"] == "Сохранить", buildkit=fields["buildkit"], api=fields["api"] == "Исправить",
        egress=fields["egress"] == "Исправить", apparmor=APPARMOR[fields["apparmor"]], scanner=fields["scanner"],
        antivirus=fields["antivirus"], storage=fields["storage"], mirrors=fields["mirrors"],
        component=fields.get("component", ""), component_sha=hashes.get("component", ""),
        lock=fields.get("lock", ""), previous=fields.get("previous-component", ""),
        previous_sha=hashes.get("previous-component", ""))


def resume_step(step, action, fields, folder, approved):
    with wizard.lock_directory(folder):
        config = wizard.validate(wizard.read_json(folder / "installation.json"))
        wizard.require(all(config[key] == fields[key] for key in ("context", "kubeconfig")), INVALID)
        if action == "receipt":
            if not wizard.workload_started(folder):
                return "Продолжение установки ещё не начиналось."
            intent = wizard.read_json(folder / wizard.WORKLOAD_ATTEMPT / "intent.json")
            wizard.require(wizard.HEX.fullmatch(intent["renderSHA256"]), INVALID)
            return "Попытка зарегистрирована. Сверьте результат.\nМанифест · " + intent["renderSHA256"]
        if step == "inspect":
            wizard.require(wizard.workload_started(folder), INVALID)
            review = Review(step, "Сверить результат запуска служб · " + config["context"], (folder, config))
            if action == "review":
                return review
            wizard.require(review == approved, INVALID)
            result = wizard.check_installed(config, folder)
            wizard.require(result["status"] == "READ_BACK", INVALID)
            return "Запуск служб подтверждён."
        wizard.require(not wizard.workload_started(folder), "WORKLOAD_READBACK_REQUIRED")
        files, hashes = documents(step, fields)
        profile = selected_profile(fields, hashes)
        if action == "review":
            plan = wizard.resume_workloads(config, folder, workloads.STAGE, profile=profile)
            if plan["status"] in ("READ_BACK", "ORIGINAL_READ_BACK"):
                return "Рабочие службы уже запущены. Продолжение не требуется."
            wizard.require(plan["status"] == wizard.WORKLOAD_RESUME_READY, INVALID)
            summary = [STEPS[step], config["context"] + " · " + plan["clusterUID"],
                       "kodex-system · " + plan["namespaceUID"], "Манифест · " + plan["renderSHA256"],
                       "Состав ресурсов · " + plan["inventorySHA256"],
                       "Служб найдено · " + str(plan["deployments"])]
            summary.extend(label + " · " + fields[key] for key, (label, _) in POLICY.items())
            summary.extend(TITLES[key] + " · " + value for key, value in hashes.items())
            if profile.mirrors:
                summary.append("Новые зеркала ClamAV · " + profile.mirrors)
            summary.append("Подтвердите отдельную резервную копию. Миграции и публикация полномочий не повторяются.")
            return Review(step, "\n".join(summary), (folder, config, files, hashes, profile, plan))
        wizard.require(approved and approved.action == step and
                       approved.binding[:-1] == (folder, config, files, hashes, profile), INVALID)
        result = wizard.resume_workloads(config, folder, workloads.STAGE, profile=profile, approval=approved.binding[-1])
        wizard.require(result["status"] in ("READ_BACK", "ORIGINAL_READ_BACK", "RESUMED_AND_READ_BACK"), INVALID)
        return "Запуск рабочих служб подтверждён."


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    step = next(key for key, title in STEPS.items() if title == fields["step"])
    folder = workspace(fields["directory"])
    if step == "prepare":
        return prepare_step(action, fields, folder, approved)
    if step == "capture":
        return capture_step(action, fields, folder, approved)
    if step in ("resume", "inspect"):
        return resume_step(step, action, fields, folder, approved)
    return change_step(step, action, fields, folder, approved)


class UpgradeDeliveryPanel(DocumentPanel):
    def __init__(self, parent, context, kubeconfig):
        import tkinter as tk
        from tkinter import ttk

        super().__init__(parent, "Продолжение установки и обновление", HELP)
        self.field("step", "Операция", options=list(STEPS.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        start = self.page.grid_size()[1]
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        self.field("schema", "Профиль схемы", options=list(SCHEMAS))
        self.field("receipt-sha", "SHA-256 входной квитанции")
        self.rows = {widget: widget.grid_info()["row"] - start for widget in self.page.winfo_children()
                     if widget.grid_info()["row"] >= start}
        self.policy = ttk.Frame(self.page)
        self.policy.grid(row=self.page.grid_size()[1], column=0, columnspan=3, sticky="ew")
        for index, (key, (label, choices)) in enumerate(POLICY.items()):
            row, col = index // 2, 2 * (index % 2)
            ttk.Label(self.policy, text=label).grid(row=row, column=col, sticky="w", padx=4)
            self.values[key] = tk.StringVar(self.window, choices[0])
            entry = ttk.Combobox(self.policy, textvariable=self.values[key], values=choices, state="readonly", width=20)
            entry.grid(row=row, column=col + 1, sticky="ew", padx=4, pady=3)
            self.controls.append(entry)
        ttk.Label(self.policy, text="Зеркала ClamAV (HTTPS через запятую)").grid(row=4, column=0, columnspan=2, sticky="w")
        self.values["mirrors"] = tk.StringVar(self.window)
        mirrors = ttk.Entry(self.policy, textvariable=self.values["mirrors"])
        mirrors.grid(row=4, column=2, columnspan=2, sticky="ew")
        self.controls.append(mirrors)
        self.document_list()
        self.bind(ACTIONS, execute, HELP)

    def invalidate(self, *_):
        step = next(key for key, title in STEPS.items() if title == self.values["step"].get())
        for widget, row in self.rows.items():
            visible = (row < 2 and step != "prepare" or row == 2 and step == "prepare" or
                       row == 3 and step in ("capture", "apply", "observe"))
            if visible:
                widget.grid()
            else:
                widget.grid_remove()
        if step == "resume":
            self.policy.grid()
        else:
            self.policy.grid_remove()
        self.show_documents(REQUIRED[step], OPTIONAL.get(step, ()), TITLES)
        self.table.configure(height=max(1, len(self.table.get_children())))
        super().invalidate()
