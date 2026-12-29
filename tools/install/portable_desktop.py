"""Локальный интерфейс переносимого мастера. Не открывает порт и не принимает команды оболочки."""

from dataclasses import dataclass, field as dataclass_field, replace
import os
from pathlib import Path
import queue
import sys
import threading
import time

import portable_wizard as wizard
import portable_queue_upgrade as queue_upgrade
import provider_catalog_service as routes
import portable_availability as availability
import portable_backup as backup
import portable_backup_catalog as catalog
import maintenance_backup_service as copies_service
import portable_policy as policy
import portable_release_acquisition as releases
import portable_restore_targets as targets


@dataclass(frozen=True)
class Review:
    directory: Path
    profile: str
    receipt: str
    summary: str
    classes: tuple[str, ...]
    readback_only: bool = False
    workload: dict | None = dataclass_field(default=None, hash=False)

    upgrade: queue_upgrade.Approval | None = None

    def details(self):
        if self.upgrade:
            return self.summary.replace("Кластер  выполните проверку установки\n", "") + "\n" + self.upgrade.summary()
        if self.readback_only:
            return self.summary.rsplit("\n", 1)[0] + "\nЗапуск служб уже начат. Нажмите «Сверить состояние» для проверки целевого манифеста."
        if not self.workload:
            return self.summary
        proof = self.workload
        return "\n".join((
            self.summary.splitlines()[0],
            f"Кластер  {proof['clusterUID']}",
            f"kodex-system  {proof['namespaceUID']}",
            f"Ревизия  {proof['sourceSHA']}  ·  Найдено служб Deployment  {proof['deployments']}",
            f"Исходный SHA-256  {proof['previousSHA256']}",
            f"Целевой SHA-256  {proof['renderSHA256']}",
            f"Состав ресурсов  {proof['inventorySHA256']}",
            WORKLOAD_EFFECTS[proof["stage"]],
        ))


ACTIONS = {
    "plan": "Рассчитать план",
    "preflight": "Проверить установку",
    "readback": "Сверить состояние",
    "probe-storage": "Проверить том",
    "export-profile": "Сохранить профиль",
    "apply": "Установить",
    "resume-plan": "Проверить продолжение",
    "resume": "Продолжить установку",
    "upgrade-readback": "Сверить обновление…",
    "queue-plan": "Проверить очередь…",
    "queue-upgrade": "Обновить без миграций…",
}
RESUME_STAGES = {
    "published": "Первая политика уже опубликована",
    "initial": "Издатель остановлен до первой публикации",
    "workloads": "Часть служб запущена · без изменений",
    "workloads-api": "Часть служб запущена · доступ к Kubernetes API",
    "workloads-egress": "Часть служб запущена · чтение ключей шлюзом",
}
WORKLOAD_EFFECTS = {
    "workloads": "Запуск оставшихся служб по исходному манифесту.",
    "workloads-api": "Запуск служб с маршрутами Kubernetes API из исходного плана для control-plane, secret-broker и издателя.",
    "workloads-egress": "Запуск служб с группой 10001 для чтения ключей egress-gateway. Содержимое ключей сохраняется.",
}
CONFIRM = {
    "apply": "Будут созданы ресурсы установки в выбранном кластере.",
    "resume": "Мастер сверит состояние и завершит прерванную установку.",
    "probe-storage": "В выбранном классе будет создан временный том с последующей очисткой.",
}


def load_inputs(fields):
    state = wizard.path_of(fields["state"])
    wizard.private_directory(state)
    wizard.require(state.resolve() == state, "PRIVATE_WORK_DIRECTORY_REQUIRED")
    wizard.require(not (fields.get("config") and fields.get("portable")), "PORTABLE_PROFILE_ARGUMENTS_REJECTED")
    portable = None
    if fields.get("config"):
        config = wizard.validate(wizard.read_json(wizard.path_of(fields["config"])))
    elif fields.get("portable"):
        portable = wizard.read_portable_profile(wizard.path_of(fields["portable"]))
        target = {key: fields[key] for key in wizard.TARGET_FIELDS | wizard.TARGET_OPTIONAL if fields.get(key)}
        config = wizard.restored_configuration(portable, target)
    else:
        config = wizard.validate({"schema": wizard.FORMAT, **{
            key: fields[key] for key in wizard.REQUIRED | wizard.TARGET_OPTIONAL if fields.get(key)
        }})
    return state, wizard.render_options(config), portable


def preview(state, config, plan, receipt=None):
    info = (receipt or {}).get("preflight", {})
    target = (receipt or {}).get("target", {})
    classes = tuple(info.get("storageClassUIDs", info.get("storageClasses", ())))
    summary = [
        f"Контекст  {config['context']}",
        f"Кластер  {target.get('clusterUID') or 'выполните проверку установки'}",
        f"{wizard.IDENTITY[config['identity']]}  ·  {wizard.TLS[config['tls']]}",
        f"Образы  {len(plan['images'])}  ·  Ревизия  {plan['sourceSHA']}",
        "Миграции  " + ", ".join(f"{key} {v}" for key, v in plan["schemaHeads"].items()),
        f"SHA-256  {plan['renderSHA256']}",
    ]
    readback_only = wizard.workload_started(state)
    if target:
        summary.append("Найдена установка. Доступна сверка." if target["hasInstallation"] else "Новая установка")
    return Review(state, wizard.checksum(wizard.read_file(state / "installation.json", 256 * 1024, private=True)) if receipt else "",
                  wizard.checksum(wizard.read_file(state / "preflight.json", 256 * 1024, private=True)) if receipt else "",
                  "\n".join(summary), classes, readback_only)


def execute(action, fields, approved=None, storage_class=None, *, include_result=False):
    """Сверка и исполнение происходят под той же блокировкой, что и при вызове CLI."""
    wizard.require(action in ACTIONS, "UNKNOWN_OPERATION")
    state, config, portable = load_inputs(fields)
    with wizard.lock_directory(state):
        saved = state / "installation.json"
        checked = state / "preflight.json"
        if saved.exists():
            wizard.require(wizard.read_json(saved) == config, "WORK_DIRECTORY_PROFILE_CHANGED")
        if action in {"upgrade-readback", "queue-plan", "queue-upgrade"}:
            wizard.require(isinstance(approved, Review) and not approved.receipt
                           and not approved.readback_only, "UPGRADE_READBACK_INPUT")
            render = wizard.path_of(config["render"])
            wizard.require((action != "upgrade-readback" or render.name == "candidate-render.yaml") and render.resolve() == render
                           and render.parent != state, "UPGRADE_READBACK_INPUT")
            wizard.private_directory(render.parent)
            wizard.require(wizard.checksum(wizard.read_file(render, wizard.RENDER_SIZE_LIMIT, private=True))
                           == config["render_sha256"], "UPGRADE_READBACK_INPUT")
            expected = {key: fields.get(key, "") for key in ("clusterUID", "namespaceUID")}
            if action == "queue-upgrade":
                wizard.require(approved.upgrade is not None, "UPGRADE_EVIDENCE_REQUIRED")
                expected = dict(clusterUID=approved.upgrade.cluster, namespaceUID=approved.upgrade.namespace)
            wizard.require(all(wizard.UID.fullmatch(uid) for uid in expected.values()), "UPGRADE_READBACK_INPUT")
            plan = wizard.plan(config, state)
            if portable:
                wizard.verify_portable_plan(portable, config, plan)
            wizard.require(preview(state, config, plan) == replace(approved, upgrade=None), "PREFLIGHT_PLAN_MISMATCH")
            target = wizard.target_state(config)
            wizard.require(target["hasInstallation"] and all(target[k] == v for k,v in expected.items()),
                           "READBACK_TARGET_MISMATCH")
            if action == "queue-plan":
                evidence = queue_upgrade.checked_queue(
                    config, state, target, plan["schemaHeads"]["control-plane"], fields["maintenance_version"],
                    wizard.path_of(fields["completion_path"]), fields["completion_digest"], capture=True)
                return replace(approved, upgrade=evidence)
            if action == "queue-upgrade":
                return queue_upgrade.apply(config, state, target, plan["schemaHeads"]["control-plane"], approved.upgrade)
            return wizard.installer(config, action, state, target=target)
        if action == "plan":
            plan = wizard.plan(config, state)
            if portable:
                wizard.verify_portable_plan(portable, config, plan)
            return preview(state, config, plan)
        if action == "preflight" and not checked.exists():
            receipt = wizard.preflight(config, state, portable_profile=portable)
            wizard.write_json(checked, receipt)
        else:
            receipt = wizard.load_preflight(config, state)
        if portable:
            wizard.verify_portable_plan(portable, config, receipt["plan"])
        if action == "preflight" and not saved.exists():
            wizard.write_json(saved, config)
        review = preview(state, config, receipt["plan"], receipt)
        if action == "preflight":
            return review
        wizard.require(isinstance(approved, Review) and review == replace(approved, workload=None),
                       "PREFLIGHT_PLAN_MISMATCH")
        wizard.require(wizard.read_json(saved) == config, "WORK_DIRECTORY_PROFILE_CHANGED")
        if action == "probe-storage":
            wizard.require(not storage_class or storage_class in review.classes, "STORAGE_PROBE_CLASS_UNSUPPORTED")
            result = wizard.probe_storage(config, state, storage_class or None)
        elif action in wizard.RESUME_MODES:
            stage = fields.get("resume_stage", "published")
            wizard.require(stage in RESUME_STAGES, "UNKNOWN_OPERATION")
            if stage in wizard.WORKLOAD_PROFILES:
                proof = approved.workload if action == "resume" else None
                if action == "resume":
                    wizard.require(proof and proof["stage"] == stage, "WORKLOAD_REVIEW_REQUIRED")
                result = wizard.resume_workloads(config, state, stage, approval=proof)
                if result["status"] == wizard.WORKLOAD_RESUME_READY:
                    return replace(review, workload=result)
                return result if include_result else result["status"]
            wizard.require(not approved.workload, "WORKLOAD_REVIEW_REQUIRED")
            options = {"initial": True} if stage == "initial" else {}
            result = wizard.resume_installation(config, state, check_only=True, **options)
            if action == "resume" and result["status"] != "READ_BACK":
                expected = wizard.INITIAL_RESUME_READY if options else wizard.RESUME_READY
                wizard.require(result["status"] == expected, "RESUME_PLAN_MISMATCH")
                result = wizard.resume_installation(config, state, **options)
        elif action == "apply":
            result = wizard.reconcile(config, state)
        elif action == "readback":
            result = wizard.check_installed(config, state)
        else:
            result = wizard.export_profile(config, state)
        wizard.require(result.get("status") != "STORAGE_PROBE_FAILED", "STORAGE_PROBE_FAILED")
        if include_result and result.get("receipt") == wizard.READBACK_FILENAME:
            return result
        return result.get("status", "OK")


def scrollable_page(root):
    """Держим низ формы и результаты проверки доступными при небольшой высоте экрана."""
    import tkinter as tk
    from tkinter import ttk

    # Каталог копий подменяет всю главную страницу вместе с её полосой прокрутки.
    main_page = ttk.Frame(root)
    main_page.pack(fill="both", expand=True)
    viewport = tk.Canvas(main_page, borderwidth=0, highlightthickness=0, takefocus=False)
    bar = ttk.Scrollbar(main_page, orient="vertical", command=viewport.yview)
    viewport.configure(yscrollcommand=bar.set)
    viewport.pack(side="left", fill="both", expand=True)
    frame = ttk.Frame(viewport, padding=18)
    page = viewport.create_window(0, 0, window=frame, anchor="nw")

    def fit(*_):
        width = frame.winfo_reqwidth()
        height = frame.winfo_reqheight()
        limit = root.winfo_screenheight() - 112
        viewport.configure(width=width, height=min(height, limit), scrollregion=(0, 0, width, height))
        viewport.itemconfigure(page, width=viewport.winfo_width())
        if height > viewport.winfo_height():
            if not bar.winfo_manager():
                bar.pack(side="right", fill="y", before=viewport)
        else:
            bar.pack_forget()

    def scroll(event):
        if not main_page.winfo_ismapped() or isinstance(event.widget, ttk.Combobox):
            return
        up = event.num == 4 or event.delta > 0
        viewport.yview_scroll(-1 if up else 1, "units")

    def reveal(event):
        widget = event.widget
        if not main_page.winfo_ismapped() or widget in (root, viewport, bar) or widget != root.focus_get():
            return
        top = widget.winfo_rooty() - viewport.winfo_rooty()
        bottom = top + (28 if isinstance(widget, ttk.Notebook) else widget.winfo_height())
        if top < 0 or bottom > viewport.winfo_height():
            shift = top - 8 if top < 0 else bottom - viewport.winfo_height() + 8
            viewport.yview_moveto((viewport.canvasy(0) + shift) / max(frame.winfo_height(), 1))

    for signature in ("<MouseWheel>", "<Button-4>", "<Button-5>"):
        root.bind(signature, scroll, add="+")
    root.bind("<FocusIn>", reveal, add="+")
    frame.bind("<Configure>", fit)
    viewport.bind("<Configure>", fit)
    return main_page, frame, viewport


def main():
    import tkinter as tk
    from tkinter import filedialog, messagebox, simpledialog, ttk

    os.umask(0o077)
    root = tk.Tk()
    root.title("Kodex · Установка и восстановление")
    root.minsize(720, 550)
    main_page, frame, viewport = scrollable_page(root)
    tabs = ttk.Notebook(frame)
    tabs.pack(fill="x")
    values, buttons = {}, {}
    reviewed = None
    availability_review = None
    backup_review = None
    targets_review = None
    targets_digest = tk.StringVar()
    release_review = None
    release_results = {
        "Папка комплекта": tk.StringVar(),
        "Ревизия": tk.StringVar(),
        "SHA-256 файла версий": tk.StringVar(),
    }

    stage_results = {"Папка подготовки": tk.StringVar(), "SHA-256 квитанции": tk.StringVar()}

    policy_review = None
    busy = False
    result = queue.Queue()
    status = tk.StringVar(value="Выберите приватный каталог состояния и параметры установки.")
    summary = tk.StringVar()
    controls = []

    def show_release(review):
        if not review:
            for field_value in stage_results.values():
                field_value.set("")
        release_results["Папка комплекта"].set(str(review.directory) if review else "")
        release_results["Ревизия"].set(review.revision if review else "")
        release_results["SHA-256 файла версий"].set(review.lock if review else "")
        summary.set((f"{review.tag} · {review.profile} · Control Plane {review.control_plane}\n"
                     f"{releases.schema_notice(review.control_plane)}") if review else "")

    def show_schema_steps():
        if not busy and release_review:
            messagebox.showinfo("Переход к схеме мастера", releases.schema_notice(release_review.control_plane),
                                detail=releases.schema_details(release_review), parent=root)

    def tab(title):
        page = ttk.Frame(tabs, padding=14)
        page.columnconfigure(1, weight=1)
        tabs.add(page, text=title)
        return page

    def field(page, key, title, *, path=False, options=()):
        row = page.grid_size()[1]
        ttk.Label(page, text=title).grid(row=row, column=0, sticky="w", pady=5, padx=4)
        value = values[key] = tk.StringVar()
        if options:
            control = ttk.Combobox(page, textvariable=value, values=tuple(options.values()), state="readonly")
            control.current(0)
        else:
            control = ttk.Entry(page, width=58, textvariable=value)
        control.grid(row=row, column=1, sticky="ew", padx=6)
        controls.append(control)
        if path:
            def choose():
                if key in {"release_output", "release_bundle"}:
                    item = filedialog.askdirectory(title=title, mustexist=True)
                else:
                    item = filedialog.askdirectory() if key == "state" else filedialog.askopenfilename()
                if item:
                    value.set(item)
            button = ttk.Button(page, text="Обзор…", command=choose)
            button.grid(row=row, column=2)
            controls.append(button)

    target = tab("Установка")
    field(target, "state", "Рабочий каталог (0700)", path=True)
    field(target, "config", "Готовый installation.json", path=True)
    field(target, "portable", "Переносимый профиль", path=True)
    field(target, "context", "Контекст Kubernetes")
    field(target, "kubeconfig", "Kubeconfig (0600)", path=True)
    field(target, "render", "Манифест поставки", path=True)
    field(target, "render_sha256", "SHA-256 из ведомости")
    field(target, "resume_stage", "Этап для продолжения", options=RESUME_STAGES)
    def open_components():
        if not busy:
            import portable_components
            portable_components.ComponentsPanel(root, values["state"].get())

    def open_cleanup():
        if not busy:
            import portable_cleanup
            portable_cleanup.CleanupPanel(root, values["context"].get(), values["kubeconfig"].get())

    def open_local_cache():
        if not busy:
            import portable_local_cache
            portable_local_cache.LocalCachePanel(root, values["context"].get(), values["kubeconfig"].get())

    def open_node_cache():
        if not busy:
            import portable_node_cache
            portable_node_cache.NodeCachePanel(root, values["context"].get(), values["kubeconfig"].get())

    def open_upgrade_delivery():
        if not busy:
            import portable_upgrade_delivery
            portable_upgrade_delivery.UpgradeDeliveryPanel(root, values["context"].get(), values["kubeconfig"].get())

    def open_local_transition():
        if not busy:
            import portable_local_transition
            portable_local_transition.LocalTransitionPanel(root, values["context"].get(), values["kubeconfig"].get())

    local_tools = ttk.Frame(target)
    local_tools.grid(row=target.grid_size()[1], column=0, columnspan=3, sticky="ew", padx=4, pady=4)
    for index, (name, callback) in enumerate((("Установка по компонентам…", open_components),
                                             ("Очистка прежней установки…", open_cleanup),
                                             ("Локальные кэши…", open_local_cache),
                                             ("Кэш исполнителей на узлах…", open_node_cache),
                                             ("Продолжение установки и обновление…", open_upgrade_delivery),
                                             ("Перенастройка стенда…", open_local_transition))):
        row, column = divmod(index, 2)
        local_tools.columnconfigure(column, weight=1)
        button = ttk.Button(local_tools, text=name, command=callback)
        button.grid(row=row, column=column, sticky="ew", padx=3, pady=3)
        controls.append(button)

    access = tab("Вход и сеть")
    field(access, "identity", "Вход", options=wizard.IDENTITY)
    field(access, "tls", "HTTPS", options=wizard.TLS)
    field(access, "oidc_ca_file", "CA внешнего OIDC", path=True)
    for name in wizard.TLS_IPS:
        field(access, name, "Публичные адреса " + name[-4:].upper())
    for name, title in zip(wizard.INGRESS, ("Пространство имён", "Deployment", "Service"), strict=True):
        field(access, name, "Внешний прокси · " + title)

    def open_profile():
        if not busy:
            import portable_deployment_profile
            portable_deployment_profile.show(root)

    network_tools = ttk.Frame(access)
    network_tools.grid(row=access.grid_size()[1], column=0, columnspan=3, sticky="ew", pady=6)
    profile_editor = ttk.Button(network_tools, text="Профиль развёртывания…", command=open_profile)

    def open_kubernetes():
        if not busy:
            import portable_kubernetes
            portable_kubernetes.MaterialPanel(root)

    kubernetes = ttk.Button(network_tools, text="Файлы Kubernetes…", command=open_kubernetes)

    def open_tunnel():
        if not busy:
            import portable_kubernetes_tunnel
            portable_kubernetes_tunnel.TunnelPanel(root)

    tunnel = ttk.Button(network_tools, text="Туннель Kubernetes…", command=open_tunnel)

    def open_keys():
        if not busy:
            import portable_keys
            portable_keys.KeyPanel(root, values["context"].get(), values["kubeconfig"].get())

    keys = ttk.Button(network_tools, text="Ключи установки…", command=open_keys)

    def open_diagnostics():
        if not busy:
            import portable_diagnostics
            portable_diagnostics.DiagnosticsPanel(root, values["context"].get(), values["kubeconfig"].get())

    diagnostics = ttk.Button(network_tools, text="Диагностика k3d…", command=open_diagnostics)

    def open_sandbox():
        if not busy:
            import portable_sandbox
            portable_sandbox.SandboxPanel(root, values["context"].get(), values["kubeconfig"].get())

    sandbox = ttk.Button(network_tools, text="Изоляция поставщика…", command=open_sandbox)

    def open_capacity():
        if not busy:
            import portable_capacity
            portable_capacity.CapacityPanel(root)

    capacity = ttk.Button(network_tools, text="Ресурсы локального стенда…", command=open_capacity)

    def open_local_secret():
        if not busy:
            import portable_local_secret
            portable_local_secret.LocalSecretPanel(root, values["context"].get(), values["kubeconfig"].get())

    local_secret = ttk.Button(network_tools, text="Секреты локального стенда…", command=open_local_secret)

    def open_ssh():
        if not busy:
            import portable_ssh
            portable_ssh.ComposePanel(root)

    ssh = ttk.Button(network_tools, text="Узел SSH Compose…", command=open_ssh)

    def open_api_access():
        if not busy:
            import portable_api_access
            portable_api_access.ApiAccessPanel(root, values["context"].get(), values["kubeconfig"].get())

    api_access = ttk.Button(network_tools, text="Доступ к API…", command=open_api_access)

    def open_public_edge():
        if not busy:
            import portable_public_edge
            portable_public_edge.PublicEdgePanel(root, values["context"].get(), values["kubeconfig"].get())

    public_edge = ttk.Button(network_tools, text="Публичный вход…", command=open_public_edge)

    def open_teleport():
        if not busy:
            import portable_teleport
            portable_teleport.TeleportPanel(root)

    teleport = ttk.Button(network_tools, text="Доступ Teleport…", command=open_teleport)

    for index, control in enumerate((profile_editor, kubernetes, tunnel, keys, diagnostics, sandbox, capacity, local_secret,
                                     ssh, api_access, public_edge, teleport)):
        row, column = divmod(index, 3)
        network_tools.columnconfigure(column, weight=1)
        control.grid(row=row, column=column, sticky="ew", padx=3, pady=3)
        controls.append(control)

    publication = tab("Маршруты")
    ttk.Label(publication, text="Публикация одобренных маршрутов", font="TkHeadingFont").grid(
        row=0,column=0,columnspan=3,sticky="w",pady=6)
    ttk.Label(publication, text=(
        "На вкладке «Установка» выберите рабочий каталог, контекст и kubeconfig. "
        "Обработчик проверяет DNS и TLS заявок и меняет каталог только после решения в Control Center. "
        "Для работы нужны чистая копия текущего выпуска и пользовательский сеанс systemd. "
        "Окно можно закрыть. После выхода из сеанса проверьте состояние и при необходимости запустите снова."
    ), wraplength=610, justify="left").grid(row=1,column=0,columnspan=3,sticky="w",pady=8)
    for index,(action,label) in enumerate(routes.ACTIONS.items()):
        button = ttk.Button(publication,text=label,command=lambda key=action:run(key))
        controls.append(button)
        button.grid(row=2,column=index,padx=3,pady=8,sticky="ew")

    def open_provider():
        if not busy:
            import portable_provider
            portable_provider.ProviderPanel(root, values["context"].get(), values["kubeconfig"].get())

    provider = ttk.Button(publication, text="Начальная настройка провайдера…", command=open_provider)
    controls.append(provider)
    provider.grid(row=3, column=0, columnspan=3, sticky="ew", padx=3, pady=8)

    def open_manual_route():
        if not busy:
            import portable_manual_route
            portable_manual_route.RoutePanel(root, values["context"].get(), values["kubeconfig"].get())

    manual_route = ttk.Button(publication, text="Отдельная публикация маршрута…", command=open_manual_route)
    controls.append(manual_route)
    manual_route.grid(row=4, column=0, columnspan=3, sticky="ew", padx=3, pady=8)

    readiness = tab("Доступность")
    ttk.Label(readiness, text="Проверка поэтапного обновления", font="TkHeadingFont").grid(
        row=0, column=0, columnspan=2, sticky="w", pady=6)
    ttk.Label(readiness, text=(
        "На вкладке «Установка» выберите рабочий каталог, контекст и kubeconfig. "
        "Проверьте готовность пяти служб и время ожидания перед выводом старой реплики. "
        "Можно увеличить ожидание до десяти секунд. Более длительное ожидание сохранится. "
        "Шаблоны и количество реплик не меняются."
    ), wraplength=610, justify="left").grid(row=1, column=0, columnspan=2, sticky="w", pady=8)
    health_buttons = {}
    for index, (action, label) in enumerate(availability.ACTIONS.items()):
        button = ttk.Button(readiness, text=label, command=lambda key=action: run(key))
        health_buttons[action] = button
        button.grid(row=2, column=index, padx=4, pady=8, sticky="ew")

    ttk.Label(readiness, text=(
        "Подключение для k3d-kodex. После подключения владелец подтверждает план "
        "в Control Center. Доступ к копиям базы настраивается отдельно."
    ), wraplength=610, justify="left").grid(row=3, column=0, columnspan=2, sticky="w", pady=8)
    for index, (action, label) in enumerate(copies_service.READINESS.items()):
        button = ttk.Button(readiness, text=label, command=lambda key=action: run(key))
        health_buttons[action] = button
        button.grid(row=4+index//2, column=index%2, padx=4, pady=8, sticky="ew")

    def open_session_watch():
        if not busy:
            import portable_session_watch
            portable_session_watch.SessionWatchPanel(root, values["context"].get(), values["kubeconfig"].get())

    def open_image_evidence():
        if not busy:
            import portable_image_evidence
            portable_image_evidence.ImageEvidencePanel(root, values["context"].get(), values["kubeconfig"].get())

    diagnostic_tools = ttk.LabelFrame(readiness, text="Диагностика k3d-kodex", padding=6)
    diagnostic_tools.grid(row=readiness.grid_size()[1], column=0, columnspan=2, sticky="ew", pady=6)
    for index, (label, callback) in enumerate((("Проверить архив сессии…", open_session_watch),
                                               ("Сверить отчёт сканера…", open_image_evidence))):
        diagnostic_tools.columnconfigure(index, weight=1)
        button = ttk.Button(diagnostic_tools, text=label, command=callback)
        button.grid(row=0, column=index, sticky="ew", padx=4)
        controls.append(button)

    copies = tab("Копия базы")
    ttk.Label(copies, text="Локальная копия Control Plane перед миграцией", font="TkHeadingFont").grid(
        row=0, column=0, columnspan=3, sticky="w", pady=6)
    ttk.Label(copies, text=(
        "Для k3d-kodex. На вкладке «Установка» выберите приватный каталог, контекст и kubeconfig. "
        "Нужны pg_restore, минимум 4 ГиБ свободного места и права на запуск pg_dump в Pod базы. "
        "В копию входят конфиденциальные данные. Храните её в защищённом месте. "
        "Для повторной сверки выберите receipt.json в папке копии. "
        "Перед миграцией проверьте версию службы. Для замены откройте мастер из нового выпуска "
        "и нажмите «Подключить к Control Center» в прежнем каталоге."
    ), wraplength=610, justify="left").grid(row=1, column=0, columnspan=3, sticky="w", pady=8)
    copy_buttons = {}
    for index,(action,label) in enumerate(backup.ACTIONS.items()):
        button = ttk.Button(copies,text=label,command=lambda key=action:run(key))
        copy_buttons[action]=button
        button.grid(row=2+index//2,column=index%2,padx=4,pady=8,sticky="ew")

    for index,(action,label) in enumerate(copies_service.ACTIONS.items()):
        button = ttk.Button(copies,text=label,command=lambda key=action:run(key))
        copy_buttons[action]=button
        button.grid(row=4,column=index,padx=4,pady=8,sticky="ew")

    recovery = tab("Цели пробы")
    field(recovery, "targets_environment", "Среда", options=targets.ENVIRONMENTS)
    field(recovery, "targets_file", "Цели · targets.json", path=True)
    field(recovery, "targets_approval", "Допуск · approval.json", path=True)
    field(recovery, "targets_backup_id", "ID копии")
    def open_backups():
        if not busy:
            environment = next(key for key, label in targets.ENVIRONMENTS.items()
                               if label == values["targets_environment"].get())
            catalog.open_catalog(root, main_page, environment, values)

    catalog_button = ttk.Button(recovery, text="Копии в S3…", command=open_backups)
    catalog_button.grid(row=3, column=2)
    controls.append(catalog_button)
    field(recovery, "targets_restore_id", "ID пробы")
    field(recovery, "targets_approval_id", "ID допуска")
    ttk.Label(recovery, text=(
        "Для отпечатка достаточно среды и файла целей. Для сверки с допуском дополнительно выберите "
        "его файл и укажите три идентификатора из плана. Нужны ваши файлы 0400 в каталоге 0700, "
        "Go и локальный кеш зависимостей. Доступ к кластеру не нужен."
    ), wraplength=625, justify="left").grid(row=6, column=0, columnspan=3, sticky="w", pady=6)
    target_actions = ttk.Frame(recovery)
    target_actions.grid(row=7, column=0, columnspan=3, sticky="ew", pady=4)
    targets_buttons = {}
    for index, (action, label) in enumerate(targets.ACTIONS.items()):
        button = ttk.Button(target_actions, text=label, command=lambda key=action: run(key))
        targets_buttons[action] = button
        target_actions.columnconfigure(index, weight=1)
        button.grid(row=0, column=index, padx=4, sticky="ew")
    ttk.Label(recovery, text="Отпечаток целей").grid(row=8, column=0, sticky="w")
    ttk.Entry(recovery, textvariable=targets_digest, state="readonly", width=58).grid(
        row=8, column=1, columnspan=2, sticky="ew", padx=6, pady=4)

    def open_drill():
        if not busy:
            import portable_drill
            portable_drill.DrillPanel(root, values["context"].get(), values["kubeconfig"].get())

    drill = ttk.Button(recovery, text="Проба на отдельном стенде…", command=open_drill)
    drill.grid(row=9, column=0, columnspan=3, sticky="ew", pady=6)
    controls.append(drill)

    def open_backup_run():
        if not busy:
            import portable_backup_run
            fields = {key: value.get() for key, value in values.items() if key.startswith("targets_")}
            portable_backup_run.BackupPanel(root, dict(fields, target=targets_digest.get()))

    run_backup = ttk.Button(recovery, text="Копирование и хранение в S3…", command=open_backup_run)
    run_backup.grid(row=10, column=0, columnspan=3, sticky="ew", pady=6)
    controls.append(run_backup)

    rpc = tab("Политика RPC")
    field(rpc,"policy_profile","Обновление",options=policy.PROFILES)
    field(rpc,"policy_step","Шаг",options=policy.STEPS)
    ttk.Label(rpc,text=(
        "Для установки новой версии. Остановка API прерывает доступ до возврата трафика. "
        "Перед началом завершите задания и проверьте копию. Сверьте номер политики и цель. "
        "Используйте один каталог и версию исходников на все шаги. После перерыва выберите "
        "прежний шаг и нажмите «Сверить результат»."
    ), wraplength=625,justify="left").grid(row=2,column=0,columnspan=3,sticky="w",pady=12)
    policy_buttons={}
    for index,(action,label) in enumerate(policy.ACTIONS.items()):
        button=ttk.Button(rpc,text=label,command=lambda key=action:run(key))
        policy_buttons[action]=button
        if action == "policy-diagnose":
            button.grid(row=4,column=0,columnspan=3,padx=4,pady=4,sticky="ew")
        else:
            button.grid(row=3,column=index,padx=4,pady=8,sticky="ew")

    def open_paired_release():
        if not busy:
            import portable_paired_release
            portable_paired_release.PairedReleasePanel(root, values["context"].get(), values["kubeconfig"].get())

    paired_release = ttk.Button(rpc, text="Сверить парное обновление служб…", command=open_paired_release)
    paired_release.grid(row=5, column=0, columnspan=3, sticky="ew", padx=4, pady=4)
    controls.append(paired_release)

    def open_authority():
        if not busy:
            import portable_authority
            portable_authority.AuthorityPanel(root, values["context"].get(), values["kubeconfig"].get())

    authority = ttk.Button(rpc, text="Состояние и восстановление доверия…", command=open_authority)
    authority.grid(row=6, column=0, columnspan=3, sticky="ew", padx=4, pady=4)
    controls.append(authority)

    def open_authority_restore():
        if not busy:
            import portable_authority_restore
            portable_authority_restore.RestorePanel(root, values["context"].get(), values["kubeconfig"].get())

    authority_restore = ttk.Button(rpc, text="Восстановление БД полномочий…", command=open_authority_restore)
    authority_restore.grid(row=7, column=0, columnspan=3, sticky="ew", padx=4, pady=4)
    controls.append(authority_restore)

    def open_trust_delivery():
        if not busy:
            import portable_trust_delivery
            portable_trust_delivery.TrustDeliveryPanel(root, values["context"].get(), values["kubeconfig"].get())

    trust_delivery = ttk.Button(rpc, text="Доставка доверия и издатель очистки…", command=open_trust_delivery)
    trust_delivery.grid(row=8, column=0, columnspan=3, sticky="ew", padx=4, pady=4)
    controls.append(trust_delivery)

    release = tab("Выпуск")
    release_candidate = None

    def forget_candidate(*_):
        nonlocal release_candidate
        release_candidate = None

    def select_candidate(candidate):
        nonlocal release_candidate
        values["release_tag"].set(candidate[0])
        release_candidate = candidate
        status.set("Тег выбран. Проверьте выпуск перед сохранением комплекта.")

    def find_release():
        if not busy:
            import portable_release_discovery
            portable_release_discovery.DiscoveryPanel(root, select_candidate)

    field(release, "release_tag", "Точный тег")
    values["release_tag"].trace_add("write", forget_candidate)
    find_button = ttk.Button(release, text="Найти выпуск…", command=find_release)
    find_button.grid(row=0, column=2)
    controls.append(find_button)
    field(release, "release_output", "Куда сохранить (0700)", path=True)
    field(release, "release_bundle", "Местный комплект (0700)", path=True)
    ttk.Label(release, text=(
        "Выберите выпуск в Control Center → Администрирование → Обновления или в публикации GitHub. "
        "Здесь можно получить манифест, подпись и файл версий. Для загрузки с GitHub оставьте "
        "поле местного комплекта пустым. Для любого источника нужен доступ к GitHub для сверки тега. "
        "Сохранение не запускает установку или обновление."
    ), wraplength=625, justify="left").grid(row=3, column=0, columnspan=3, sticky="w", pady=8)
    release_actions = ttk.Frame(release)
    release_actions.grid(row=4, column=0, columnspan=3, sticky="ew", pady=4)
    release_buttons = {}
    for index, (action, label) in enumerate(releases.ACTIONS.items()):
        button = ttk.Button(release_actions, text=label, command=lambda key=action: run(key))
        release_buttons[action] = button
        release_actions.columnconfigure(index, weight=1)
        button.grid(row=0, column=index, padx=4, sticky="ew")
    for row, (title, variable) in enumerate(release_results.items(), start=5):
        ttk.Label(release, text=title).grid(row=row, column=0, sticky="w")
        ttk.Entry(release, textvariable=variable, state="readonly", width=58).grid(
            row=row, column=1, columnspan=2, sticky="ew", padx=6, pady=4)
    schema_button = ttk.Button(release, text="Переход к схеме мастера", command=show_schema_steps)
    schema_button.grid(row=8, column=0, sticky="ew", padx=4, pady=5)
    ttk.Label(release, text=(
        "Для оценки перехода проверьте исходный выпуск. После перезапуска укажите тег, нажмите "
        "«Сверить сохранённый» и выберите папку комплекта."
    ), wraplength=420, justify="left").grid(row=8, column=1, columnspan=2, sticky="w", padx=6, pady=5)

    prepare_button = ttk.Button(release, text=releases.STAGE_TITLE, command=lambda: run(releases.STAGE_ACTION))
    prepare_button.grid(row=9, column=0, sticky="ew", padx=4, pady=5)
    ttk.Label(release, text=(
        "Сохраните или сверьте комплект. Для одинаковых схем и профиля выберите снимок установки. "
        "Передайте квитанцию и verified-lock.json в раздел «Обновления»."
    ), wraplength=420, justify="left").grid(row=9, column=1, columnspan=2, sticky="w", padx=6, pady=5)
    for row, (title, variable) in enumerate(stage_results.items(), start=10):
        ttk.Label(release, text=title).grid(row=row, column=0, sticky="w")
        ttk.Entry(release, textvariable=variable, state="readonly", width=58).grid(
            row=row, column=1, columnspan=2, sticky="ew", padx=6, pady=3)

    def open_release_steps():
        if not busy:
            import portable_release_steps
            portable_release_steps.ReleasePanel(root, values["context"].get(), values["kubeconfig"].get())

    release_steps = ttk.Button(release, text="Пошаговое обновление служб…", command=open_release_steps)
    release_steps.grid(row=12, column=0, columnspan=3, sticky="ew", padx=4, pady=4)
    controls.append(release_steps)

    def open_maintenance():
        if not busy:
            import portable_maintenance
            portable_maintenance.MaintenancePanel(root, values["context"].get(), values["kubeconfig"].get())

    maintenance = ttk.Button(release, text="Миграции и остановка служб…", command=open_maintenance)
    maintenance.grid(row=13, column=0, columnspan=3, sticky="ew", padx=4, pady=4)
    controls.append(maintenance)

    def open_sessions():
        if not busy:
            import portable_sessions
            portable_sessions.SessionPanel(root, values["context"].get(), values["kubeconfig"].get())

    def open_runtime():
        if not busy:
            import portable_runtime
            portable_runtime.RuntimePanel(root, values["context"].get(), values["kubeconfig"].get())

    def open_database():
        if not busy:
            import portable_database
            portable_database.DatabasePanel(root)

    def open_change_delivery():
        if not busy:
            import portable_change_delivery
            portable_change_delivery.ChangeDeliveryPanel(root, values["context"].get(), values["kubeconfig"].get())

    def open_runner_delivery():
        if not busy:
            import portable_runner_delivery
            portable_runner_delivery.RunnerDeliveryPanel(root, values["context"].get(), values["kubeconfig"].get())

    release_tools = ttk.Frame(release)
    release_tools.grid(row=14, column=0, columnspan=3, sticky="ew", padx=4, pady=4)
    for index, (name, callback) in enumerate((("Сеансы и вход…", open_sessions),
                                             ("Контроллер и очередь…", open_runtime),
                                             ("Базы данных и права копии…", open_database),
                                             ("Интерфейс, Telegram и образы…", open_change_delivery),
                                             ("Исполнители и допуск образов…", open_runner_delivery))):
        row, column = divmod(index, 2)
        release_tools.columnconfigure(column, weight=1)
        button = ttk.Button(release_tools, text=name, command=callback)
        button.grid(row=row, column=column, sticky="ew", padx=3, pady=3)
        controls.append(button)

    def toggle():
        prepare_button.state(["disabled" if busy or not (release_review and release_review.saved) else "!disabled"])
        schema_button.state(["disabled" if busy or not release_review else "!disabled"])
        for key, button in release_buttons.items():
            disabled = busy or (key == "release-save" and (not release_review or release_review.saved))
            button.state(["disabled" if disabled else "!disabled"])
        for key, button in targets_buttons.items():
            disabled = busy or (key == "targets-save" and not targets_review)
            button.state(["disabled" if disabled else "!disabled"])
        for key,button in policy_buttons.items():
            if key == "policy-diagnose":
                if values["policy_step"].get() != policy.STEPS["rotate"]:
                    button.grid_remove()
                    continue
                button.grid()
            disabled=busy or (key=="policy-apply" and not policy_review)
            button.state(["disabled" if disabled else "!disabled"])
        for key, button in copy_buttons.items():
            disabled = busy or (key == "backup-create" and not (backup_review and backup_review.changes))
            if key == "backup-trial":
                disabled = busy or not (backup_review and not backup_review.changes)
            button.state(["disabled" if disabled else "!disabled"])
        tabs.state(["disabled" if busy else "!disabled"])
        for key, button in health_buttons.items():
            disabled = busy or (key == "availability-apply" and not (availability_review and availability_review.changes))
            button.state(["disabled" if disabled else "!disabled"])
        for key, button in buttons.items():
            disabled = busy or (key not in {"plan", "preflight"} and not (reviewed and reviewed.receipt))
            if key in {"upgrade-readback", "queue-plan", "queue-upgrade"}:
                disabled = busy or not reviewed or reviewed.receipt or reviewed.readback_only
            if key == "queue-upgrade":
                disabled = disabled or reviewed.upgrade is None
            if key in {"apply", "resume", "resume-plan"} and reviewed and reviewed.readback_only:
                disabled = True
            if key in {"apply", "resume"} and any(values["resume_stage"].get() == RESUME_STAGES[stage]
                                                for stage in wizard.WORKLOAD_PROFILES):
                disabled = disabled or key == "apply" or not reviewed.workload
            button.state(["disabled" if disabled else "!disabled"])
        for control in controls:
            control.state(["disabled" if busy else "!disabled"])

    def change(*_):
        nonlocal reviewed, availability_review, backup_review, policy_review, targets_review, release_review
        reviewed = None
        availability_review = None
        backup_review = None
        targets_review = None
        targets_digest.set("")
        release_review = None
        show_release(None)
        policy_review = None
        storage.set("")
        if tabs.select() == str(recovery):
            status.set("Проверьте выбранные файлы заново. Восстановление не запускалось.")
        if tabs.select() == str(release):
            status.set("Перед сохранением заново проверьте выпуск и каталог.")
        toggle()

    def expire_targets(review):
        nonlocal targets_review
        if targets_review is not review:
            return
        try:
            review.fresh()
        except wizard.Rejected:
            targets_review = None
            targets_digest.set("")
            if tabs.select() == str(recovery):
                summary.set("")
                status.set(targets.HELP["TARGETS_EXPIRY"])
            toggle()
            return
        root.after(1000, expire_targets, review)

    def run(action):
        nonlocal busy
        if busy:
            return
        fields = {key: value.get() if key.startswith(("targets_", "release_")) else value.get().strip()
                  for key, value in values.items()}
        for name, options in (("identity", wizard.IDENTITY), ("tls", wizard.TLS), ("resume_stage", RESUME_STAGES)):
            fields[name] = next(k for k, v in options.items() if v == fields[name])
        previous_targets = targets_review
        previous_release = release_review
        selection = None
        if action == releases.STAGE_ACTION:
            filename = filedialog.askopenfilename(title="Выберите installation-release.json")
            if not filename:
                return
            try:
                selection = releases.prepare_selection(previous_release, filename)
            except wizard.Rejected as error:
                status.set(releases.HELP[str(error)])
                return
            if not messagebox.askokcancel(releases.STAGE_TITLE, selection.summary, default="cancel"):
                return
            for field_value in stage_results.values():
                field_value.set("")
        if action in releases.ACTIONS:
            fields["release_candidate"] = release_candidate
            if action == "release-save":
                if not previous_release or previous_release.saved:
                    return
                origin = previous_release.source.path if previous_release.source else "GitHub · codex-k8s/kodex"
                if not messagebox.askokcancel(
                        releases.ACTIONS[action], previous_release.summary +
                        f"\nИсточник · {origin}\nПапка комплекта · {previous_release.directory}\n"
                        "После повторной проверки сохранятся манифест, подпись и файл версий. "
                        "Существующие файлы останутся без изменений.", default="cancel"):
                    return
            if action == "release-readback":
                fields["release_saved"] = filedialog.askdirectory(title="Папка сохранённого комплекта", mustexist=True)
                if not fields["release_saved"]:
                    return
            show_release(None)
        if action in targets.ACTIONS:
            fields["targets_environment"] = next(key for key, label in targets.ENVIRONMENTS.items()
                                                 if label == fields["targets_environment"])
            if action == "targets-save":
                if not previous_targets:
                    return
                fields["targets_directory"] = filedialog.askdirectory(title="Каталог для отчёта (0700)", mustexist=True)
                if not fields["targets_directory"] or not messagebox.askokcancel(
                        targets.ACTIONS[action], previous_targets.summary +
                        "\nНовый отчёт сохранит отпечаток и сверенные идентификаторы без реквизитов доступа."
                        "\nКаталог · " + fields["targets_directory"], default="cancel"):
                    return
            if action == "targets-readback":
                fields["targets_report"] = filedialog.askopenfilename(
                    title="Выберите локальный отчёт", filetypes=[("Отчёт", "report.json")])
                if not fields["targets_report"]:
                    return
            targets_digest.set("")
            summary.set("")
        if action in policy.ACTIONS:
            for name,options in (("policy_profile",policy.PROFILES),("policy_step",policy.STEPS)):
                fields[name]=next(k for k,v in options.items() if v==fields[name])
            if action=="policy-diagnose" and not messagebox.askokcancel(
                "Сверить ротацию", "Если наблюдение прервалось, новое задание прочитает состояние исходной операции. "
                "Ротация и возврат трафика не запускаются. Продолжить?", default="cancel"):
                return
            if action=="policy-apply":
                if not policy_review or not messagebox.askokcancel(
                    policy.STEPS[policy_review.step],policy_review.summary+"\n"+
                    ("API будет недоступен до завершения поставки. " if policy_review.step=="close" else "")+
                    ("Продолжить по сохранённому журналу?" if policy_review.applied else "Выполнить этот шаг?"),
                    default="cancel"):
                    return
            if action=="policy-plan" and fields["policy_step"]=="restore" and not messagebox.askokcancel(
                "Проверка возврата трафика","Для проверки потребуется новое задание чтения статуса ротации. Продолжить?",
                default="cancel"):
                return
        if action == "backup-create" and (not backup_review or not messagebox.askokcancel(
            "Создать копию Control Plane", backup_review.summary +
            "\nБудет записан приватный архив данных. Другие копии сохранятся.", default="cancel")):
            return
        if action == "backup-trial" and (not backup_review or not messagebox.askokcancel(
            "Пробное восстановление", backup_review.summary +
            "\nПодтвердите, что доверяете источнику копии. В отдельном контейнере Docker без сети "
            "будет выполнен SQL из архива и проверена схема. Нужны локальный образ PostgreSQL 18.3 "
            "и 5 ГиБ памяти. Временная база будет удалена. Продолжить?", default="cancel")):
            return
        if action == "backup-verify":
            fields["backup_receipt"] = filedialog.askopenfilename(initialdir=fields["state"], filetypes=[("Квитанция","receipt.json")])
            if not fields["backup_receipt"]:
                return
        if action == "availability-apply" and (not availability_review or not messagebox.askokcancel(
            "Настроить ожидание готовности", availability_review.summary +
            "\nИзменится только время ожидания. При прерывании снова проверьте службы.", default="cancel")):
            return
        if action in copies_service.READINESS and action != "readiness-status":
            impact = ("Владелец сможет подтвердить увеличение времени устойчивой готовности служб до 10 секунд. "
                      "Нужны чистая копия выпуска и пользовательский сеанс systemd.") if action=="readiness-start" else (
                      "Новые заявки обрабатываться не будут. Дождитесь завершения изменений.")
            if action == "readiness-start":
                impact += " При смене выпуска заменим прежнюю службу между заявками. Приложение продолжит работу."
            if not messagebox.askokcancel(copies_service.READINESS[action],
                    f"{impact}\nКонтекст Kubernetes · {fields['context']}\nКаталог · {fields['state']}",default="cancel"):
                return
        if action in copies_service.ACTIONS and action != "copies-status":
            impact = ("Владелец установки сможет создавать копии и проверять восстановление из Control Center. "
                      "Нужны чистая копия выпуска и пользовательский сеанс systemd.") if action=="copies-start" else (
                      "Новые заявки обрабатываться не будут. Перед отключением дождитесь конца копирования.")
            if action == "copies-start":
                impact += (" При смене выпуска заменим прежнюю службу между заявками. До подтверждения нового "
                           "запуска не запрашивайте копии и пробы. Архивы останутся в прежнем каталоге.")
            if not messagebox.askokcancel(copies_service.ACTIONS[action],
                    f"{impact}\nКонтекст Kubernetes · {fields['context']}\nКаталог · {fields['state']}",default="cancel"):
                return
        if action in routes.ACTIONS and action != "routes-status":
            impact = ("Будут проверяться ожидающие заявки. После одобрения автоматически изменятся "
                      "сетевые адреса и настройки трёх служб.") if action=="routes-start" else (
                      "Публикация приостановится до следующего запуска обработчика.")
            if not messagebox.askokcancel(routes.ACTIONS[action],
                    f"{impact}\nКонтекст Kubernetes · {fields['context']}\nКаталог · {fields['state']}",default="cancel"):
                return
        if action in ACTIONS and fields["portable"] and fields["config"]:
            status.set("Выберите один профиль установки.")
            return
        if action in {"upgrade-readback", "queue-plan"}:
            if not reviewed or reviewed.receipt or reviewed.readback_only:
                return
            for key, title in (("clusterUID", "кластера (kube-system)"), ("namespaceUID", "пространства kodex-system")):
                uid = simpledialog.askstring(ACTIONS[action], f"UID {title} из исходного плана", parent=root)
                if uid is None:
                    return
                fields[key] = uid.strip()
                if not wizard.UID.fullmatch(fields[key]):
                    status.set("Проверьте UID в исходном плане обновления.")
                    return
            if action == "queue-plan":
                version = simpledialog.askinteger(ACTIONS[action], "Версия включённого обслуживания в Control Center",
                                                  minvalue=1, maxvalue=2**53-1, parent=root)
                if version is None:
                    return
                path = filedialog.askopenfilename(title="Выберите квитанцию обновления без смены схемы")
                if not path:
                    return
                digest = simpledialog.askstring(ACTIONS[action], "SHA-256 квитанции из плана обновления", parent=root)
                if digest is None:
                    return
                if not wizard.HEX.fullmatch(digest.strip()):
                    status.set("Проверьте SHA-256 квитанции обновления.")
                    return
                fields.update(maintenance_version=version, completion_path=path, completion_digest=digest.strip())
                if not messagebox.askokcancel(ACTIONS[action],
                        f"Будет сохранена квитанция очереди в новом подкаталоге queue-upgrade. "
                        f"Службы не изменятся.\n{reviewed.details()}\nКластер  {fields['clusterUID']}"
                        f"\nkodex-system  {fields['namespaceUID']}\nОбслуживание  версия {version}", default="cancel"):
                    return
            elif not messagebox.askokcancel(ACTIONS[action],
                    f"Только проверка служб и очереди. Обновление не повторится.\n{reviewed.details()}"
                    f"\nКластер  {fields['clusterUID']}\nkodex-system  {fields['namespaceUID']}", default="cancel"):
                return
        if action == "queue-upgrade":
            if not reviewed or not reviewed.upgrade or not messagebox.askokcancel(ACTIONS[action],
                    "Будут обновлены службы. Возможен перерыв доступа. Обслуживание останется включённым. "
                    "Подтверждаю наличие свежей отдельной резервной копии и сверку исходной и целевой версий."
                    + "\n" + reviewed.details(), default="cancel"):
                return
        selected = storage.get()
        detail = RESUME_STAGES[fields["resume_stage"]] if action == "resume" else selected
        if action == "resume" and fields["resume_stage"] in wizard.WORKLOAD_PROFILES:
            if not reviewed or not reviewed.workload or reviewed.workload["stage"] != fields["resume_stage"]:
                return
            detail += "\nМиграции и первая публикация не повторяются. Подтверждаю наличие актуальной отдельной резервной копии данных."
        if action in CONFIRM and (not reviewed or not messagebox.askokcancel(
                ACTIONS[action], CONFIRM[action]+"\n"+reviewed.details()+"\n"+detail, default="cancel")):
            return
        busy = True
        toggle()
        progress.start()
        started = time.monotonic()

        def work():
            try:
                if action in policy.ACTIONS:
                    value=policy.execute(action,fields,policy_review)
                elif action in targets.ACTIONS:
                    value = targets.execute(action, fields, previous_targets)
                elif action == releases.STAGE_ACTION:
                    value = releases.stage(selection)
                elif action in releases.ACTIONS:
                    value = releases.execute(action, fields, previous_release)
                elif action in backup.ACTIONS:
                    value = backup.execute(action,fields,backup_review)
                elif action in availability.ACTIONS:
                    value = availability.execute(action, fields, availability_review)
                elif action in copies_service.ACTIONS or action in copies_service.READINESS:
                    value = copies_service.service(action,fields)
                elif action in routes.ACTIONS:
                    value = routes.service(action, fields)
                else:
                    value = execute(action, fields, reviewed, selected, include_result=True)
                result.put((True, value))
            except (wizard.Rejected, wizard.storage_probe.ProbeError) as error:
                code = str(error)
                result.put((False, wizard.failure_help(code) or targets.HELP.get(code) or releases.HELP.get(code) or policy.HELP.get(code) or {
                    "POLICY_PLAN_CHANGED": "Проверьте версию исходников, установку и каталог сохранённого плана.",
                    "POLICY_OUTCOME_UNKNOWN": "Шаг не подтверждён. Сверьте журнал и состояние перед продолжением.",
                    "REHEARSAL_CATALOG_INVALID": "Схема или контрольные данные расходятся с эталоном. Не применяйте миграцию.",
                    "REHEARSAL_FAILED": "Проверка прервана. Проверьте локальный Docker, образ PostgreSQL и память.",
                    "BACKUP_LOCAL_CONTEXT_REQUIRED": "Этот профиль копирует базу локальной установки k3d-kodex.",
                    "BACKUP_NODE_REQUIRED": "Установите Node.js и запустите мастер из сеанса, в котором доступна команда node.",
                    "BACKUP_SERVICE_UNKNOWN": "Результат не подтверждён. Нажмите «Проверить подключение» и сверьте журнал пользовательской службы systemd.",
                    "BACKUP_SERVICE_RELEASE": "Откройте мастер из чистой копии целевого выпуска.",
                    "BACKUP_SERVICE_BUSY": "Есть незавершённая заявка. Сначала сверьте её результат в Control Center.",
                    "BACKUP_SCHEMA_UNSUPPORTED": "Схема базы не входит в профиль восстановления этого выпуска. Выберите совместимый выпуск.",
                    "BACKUP_TARGET_CHANGED": "Источник копии изменился. Проверьте установку перед повтором.",
                    "BACKUP_DATABASE_NOT_READY": "База данных недоступна. Проверьте состояние PostgreSQL.",
                    "BACKUP_RECEIPT_INVALID": "Не удалось подтвердить источник, права или целостность архива.",
                    "BACKUP_UNCONFIRMED": "Проверьте доступ, место на диске и pg_restore. Сверьте квитанцию перед повтором.",
                    "AVAILABILITY_TARGET_CHANGED": "Изменились параметры установки. Повторите проверку перед применением.",
                    "AVAILABILITY_NOT_READY": "Не все реплики готовы. Дождитесь окончания обновления и проверьте службы снова.",
                    "AVAILABILITY_DEADLINE": "Срок обновления должен быть больше времени ожидания готовности.",
                    "AVAILABILITY_UNCONFIRMED": "Изменения не подтверждены. Проверьте службы снова и сверьте журнал.",
                    "ROUTE_SERVICE_UNAVAILABLE": "Проверьте доступность пользовательского сеанса systemd.",
                    "INVALID_KUBERNETES_CONTEXT": "Укажите контекст на вкладке «Установка».",
                    "ROUTE_TARGET_CHANGED": "Цель или выпуск изменились. Сверьте установку и сохранённый план.",
                    "ROUTE_TARGET_UNAVAILABLE": "Проверьте чистоту Git, версию схемы, права и параметры поэтапного обновления.",
                    "ROUTE_SERVICE_START_UNKNOWN": "Не удалось подтвердить запуск. Проверьте состояние обработчика.",
                    "ROUTE_SERVICE_STOP_UNKNOWN": "Не удалось подтвердить остановку. Проверьте состояние обработчика.",
                    "UPGRADE_EVIDENCE_REQUIRED": "Проверьте квитанцию обновления без смены схемы, её SHA-256 и обе UID.",
                    "UPGRADE_QUEUE_CHANGED": "Сверьте версию обслуживания и очередь. Дождитесь завершения работ и решений.",
                    "UPGRADE_ATTEMPT_EXISTS": "Найдена прошлая попытка. Сначала сверьте её результат. Не повторяйте применение.",
                    "QUEUE_UPGRADE_FAILED": "Обновление не подтверждено. Оставьте обслуживание включённым. Сверьте журнал и попытку в queue-upgrade/preimage.",
                    "UPGRADE_READBACK_INPUT": "Рассчитайте план по candidate-render.yaml из защищённой папки попытки. Для журнала выберите отдельный каталог.",
                    "UPGRADE_READBACK_FAILED": "Состояние служб или очереди не подтверждено. Оставьте обслуживание включённым и сверьте журнал.",
                    "READBACK_TARGET_MISMATCH": "Установка не совпала с исходным планом. Проверьте контекст и обе UID.",
                    "STORAGE_PROBE_FAILED": "Запись или чтение тома не подтверждены. Проверьте журнал пробы.",
                    "PRIVATE_WORK_DIRECTORY_REQUIRED": "Выберите свой каталог с правами 0700.",
                    "ABSOLUTE_PATH_REQUIRED": "Укажите абсолютные пути в обязательных полях.",
                }.get(code)
                            or "Проверьте профиль, доступ к кластеру и квитанции в рабочем каталоге."))
            except availability.rollout.Rejected as error:
                if str(error) == "PROVIDER_PUBLICATION_ROLLING_STRATEGY_REQUIRED":
                    result.put((False, "Проверьте стратегию поэтапной замены. Нужна дополнительная реплика без вывода действующих."))
                else:
                    result.put((False, "Проверьте доступ к установке и состояние служб. Перед повтором обновите сведения."))
            except Exception:
                result.put((False, "Операция прервана. Сверьте состояние перед повтором."))

        def poll():
            nonlocal reviewed, busy, availability_review, backup_review, policy_review, targets_review, release_review
            if result.empty():
                names = (ACTIONS | routes.ACTIONS | copies_service.READINESS | copies_service.ACTIONS |
                         availability.ACTIONS | backup.ACTIONS | policy.ACTIONS | targets.ACTIONS | releases.ACTIONS |
                         releases.STAGE_ACTIONS)
                status.set(f"{names[action]} · {int(time.monotonic()-started)} с")
                root.after(200, poll)
                return
            ok, value = result.get()
            busy = False
            progress.stop()
            if action == releases.STAGE_ACTION:
                if ok:
                    stage_results["Папка подготовки"].set(str(value[0]))
                    stage_results["SHA-256 квитанции"].set(value[1])
                    status.set("Квитанция и файл для рендера проверены. Установка не запускалась.")
                else:
                    status.set(str(value))
                toggle()
                return
            if action in releases.ACTIONS:
                release_review = value if ok else None
                show_release(release_review)
                status.set(str(value) if not ok else (
                    "Сохранённый комплект проверен. Установка не запускалась." if value.saved else
                    "Подпись и файл версий проверены. Сверьте выпуск и папку перед сохранением."))
                toggle()
                return
            if action in targets.ACTIONS:
                targets_review, note = value if ok else (None, str(value))
                targets_digest.set(targets_review.digest if targets_review else "")
                summary.set(targets_review.summary if targets_review else "")
                status.set(note)
                if targets_review and targets_review.expires:
                    expire_targets(targets_review)
                toggle()
                return
            if action in policy.ACTIONS:
                policy_review=value if ok and action != "policy-diagnose" else None
                summary.set(value.summary if ok else "")
                status.set(policy.ACTIONS[action] if ok else str(value))
                toggle()
                return
            if action in backup.ACTIONS:
                backup_review = value if ok else None
                summary.set(value.summary if ok else "")
                status.set("Пробное восстановление завершено. Рабочая база не изменялась." if ok and action == "backup-trial"
                    else str(value) if not ok else ("Проверьте источник перед копированием." if value.changes else
                    "Архив и квитанция совпадают. Восстановление не выполнялось."))
                toggle()
                return
            if action in availability.ACTIONS:
                availability_review = value if ok else None
                summary.set(value.summary if ok else "")
                status.set(str(value) if not ok else ("Проверьте изменения перед применением." if value.changes
                                                      else "Все службы готовы. Изменения не требуются."))
                toggle()
                return
            if action in routes.ACTIONS or action in copies_service.ACTIONS or action in copies_service.READINESS:
                status.set((routes.ACTIONS|copies_service.READINESS|copies_service.ACTIONS)[action]+" · "+str(value))
                toggle()
                return
            if ok and action in {"upgrade-readback", "queue-upgrade"}:
                if action == "queue-upgrade":
                    reviewed = None
                    summary.set("Подтверждение сохранено в queue-upgrade/verified.json.")
                status.set(f"Службы и очередь проверены. Ожидающих работ верхнего уровня — {value['parkedRoots']}. Обслуживание остаётся включённым.")
                toggle()
                return
            if not ok:
                change()
            confirmed = value if ok and isinstance(value, dict) and value.get("receipt") == wizard.READBACK_FILENAME else None
            if confirmed:
                value = confirmed["status"]
            if isinstance(value, Review):
                reviewed = value
                summary.set(value.details())
                storage.set(value.classes[0] if len(value.classes) == 1 else "")
                storage.configure(values=value.classes)
                if value.upgrade:
                    status.set("Очередь проверена. Сверьте план. Службы ещё не изменены.")
                    toggle()
                    return
                if value.workload:
                    value = wizard.WORKLOAD_RESUME_READY
            elif reviewed and reviewed.workload and value in {"READ_BACK", "ORIGINAL_READ_BACK", "RESUMED_AND_READ_BACK"}:
                reviewed = replace(reviewed, workload=None, readback_only=wizard.workload_started(reviewed.directory))
                summary.set(reviewed.details())
            success = {
                wizard.WORKLOAD_RESUME_READY: "Сверьте манифесты, сохраните отдельную резервную копию и подтвердите продолжение.",
                "STORAGE_PROBE_PASSED": "Запись и чтение тома подтверждены.",
                "STORAGE_PROBE_CLEANED_UP": "Временные ресурсы удалены. Повторите пробу для проверки тома.",
                wizard.INITIAL_RESUME_READY: "Публикаций ещё нет. Можно продолжить с запуска издателя.",
                wizard.RESUME_READY: "Политика опубликована. Можно продолжить с запуска служб.",
                "READ_BACK": "Установка уже соответствует плану. Состояние проверено.",
                "ORIGINAL_READ_BACK": "Исходная установка уже готова. Исправление не применялось.",
                "APPLIED_AND_READ_BACK": "Установка завершена и проверена.",
                "RESUMED_AND_READ_BACK": "Установка продолжена и проверена.",
                "PROFILE_EXPORTED": "В рабочем каталоге сохранён portable-profile.json.",
            }
            message = str(value) if not ok else success.get(value, "Готово")
            if confirmed:
                schemas = ", ".join(f"{key}={version}" for key, version in sorted(confirmed["schemaHeads"].items()))
                summary.set(f"Ревизия  {confirmed['sourceSHA']}\n"
                            f"Подтверждено образов  {confirmed['imageCount']}\n"
                            f"Миграции  {schemas}\n"
                            f"SHA-256 манифеста  {confirmed['renderSHA256']}\n"
                            f"SHA-256 ведомости поставки  {confirmed['releaseLockSHA256']}")
                message += f" Сводка в рабочем каталоге — {wizard.READBACK_FILENAME}."
            status.set(ACTIONS[action] + " · " + message)
            toggle()

        threading.Thread(target=work, daemon=False).start()
        poll()

    area = ttk.Frame(frame, padding=(0, 10))
    area.pack(fill="x")
    def select_tab(*_):
        # Иначе высоту всех вкладок задаёт самая длинная страница выпуска.
        selected = tabs.nametowidget(tabs.select())
        tabs.configure(height=selected.winfo_reqheight())
        viewport.yview_moveto(0)
        if tabs.select() == str(release):
            area.pack_forget()
            show_release(release_review)
            status.set("Получение файлов требует Node.js, Git и инструментов проверки из поставки.")
        elif tabs.select() == str(rpc):
            area.pack_forget()
            summary.set(policy_review.summary if policy_review else "")
            status.set("Проверьте контекст и приватный каталог на вкладке «Установка».")
        elif tabs.select() == str(recovery):
            area.pack_forget()
            summary.set(targets_review.summary if targets_review else "")
            status.set("Проверка локальных файлов не выдаёт допуск и не запускает восстановление.")
        elif tabs.select() == str(copies):
            area.pack_forget()
            summary.set(backup_review.summary if backup_review else "")
            status.set("Проверьте источник копии или выберите существующую квитанцию.")
        elif tabs.select() == str(readiness):
            area.pack_forget()
            summary.set(availability_review.summary if availability_review else "")
            status.set("Проверьте готовность служб перед выпуском.")
        elif tabs.select() == str(publication):
            area.pack_forget()
            summary.set("")
            status.set("Проверьте состояние обработчика для выбранной установки.")
        elif not area.winfo_manager():
            area.pack(fill="x",after=tabs)
            summary.set(reviewed.details() if reviewed else "")
            status.set("Проверьте параметры установки.")
    storage = ttk.Combobox(area, state="readonly", width=22)
    ttk.Label(area, text="Класс хранения").grid(row=0, column=3, sticky="w")
    storage.grid(row=1, column=3, sticky="ew")
    controls.append(storage)
    for index, (action, label) in enumerate(ACTIONS.items()):
        button = ttk.Button(area, text=label, command=lambda key=action: run(key))
        buttons[action] = button
        row, column = divmod(index, 3)
        area.columnconfigure(column, weight=1)
        button.grid(row=row, column=column, padx=3, pady=3, sticky="ew")
    ttk.Label(frame, textvariable=summary, wraplength=690).pack(fill="x")
    progress = ttk.Progressbar(frame, mode="indeterminate")
    progress.pack(fill="x", pady=6)
    ttk.Label(frame, textvariable=status, wraplength=690).pack(fill="x")
    for value in values.values():
        value.trace_add("write", change)
    toggle()
    root.update_idletasks()
    tabs.bind("<<NotebookTabChanged>>", select_tab)
    select_tab()
    root.protocol("WM_DELETE_WINDOW", lambda: None if busy else root.destroy())
    root.mainloop()


if __name__ == "__main__":
    try:
        main()
    except ImportError:
        sys.exit("Python Tk support is required for desktop installation")
