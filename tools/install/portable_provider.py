"""Начальная настройка маршрута и восстановление подключения до входа в Control Center."""

import importlib
import json
import os
from pathlib import Path
import re
import tempfile

import portable_wizard as wizard
from portable_keys import Review, directory, location, perform, run
from portable_kubernetes import Panel

model = importlib.import_module("model-provider")
bootstrap = importlib.import_module("provider-bootstrap")
ACTIONS = {
    "validate": "Проверить каталог",
    "preset-zai-coding-plan": "Добавить Z.ai Coding Plan…",
    "prepare-registration": "Добавить маршрут из файла…",
    "prepare-auth": "Подготовить файл подключения…",
    "verify-metadata": "Сверить подключение",
    "seed": "Создать до запуска…",
    "recover": "Восстановить текущее…",
    "import": "Импортировать…",
}
REMOTE = ("verify-metadata", "seed", "recover", "import")
READ = ("validate", "verify-metadata")
MODELS = ("Сохранить текущую", "glm-5.3", "glm-5.3-flash")
POLICIES = ("Сохранить действующий ключ", "Заменить ключ")
SECTIONS = ("Каталог и файл подключения", "Первый запуск и восстановление")
FAILED = ("Результат не подтверждён. Проверьте права, контекст, каталог и входные файлы. "
          "Если запись началась, сначала сверьте подключение и журнал в рабочем каталоге.")
MAX_AUTH = 1048576


def temporary_file(folder, name, data):
    path = folder / name
    path.touch(exist_ok=False, mode=0o600)
    path.write_bytes(data)
    return path


def describe(config):
    return f"{config['default_provider']} · {config['default_model']} · маршрутов {len(config['providers'])}"


def catalog(action, fields, approved=None):
    """Файлы кандидата создаются отдельно от действующей установки и исходного каталога."""
    config = None
    if fields["catalog"] or action != "preset-zai-coding-plan":
        source = wizard.input_bytes(fields, "catalog", model.CONFIGURATION_MAX_BYTES)
        config = model.validate_configuration(json.loads(source, object_pairs_hook=model.unique_object))
    if action == "validate":
        return f"Каталог проверен. {describe(config)}", None
    wizard.require(action in ACTIONS and action not in REMOTE, "PROVIDER_ACTION_REQUIRED")
    folder = directory(fields)
    target = folder / ("model-provider-auth.json" if action == "prepare-auth" else "provider.json")
    wizard.require(not os.path.lexists(target), "NEW_OUTPUT_REQUIRED")
    with tempfile.TemporaryDirectory(dir=folder) as temp:
        work = Path(temp)
        candidate = work / target.name
        if action == "prepare-auth":
            key = wizard.input_bytes(fields, "api_key", 16384, private=True)
            model.prepare_auth(config, temporary_file(work, "key", key), candidate)
            bootstrap.require_definition(bootstrap.read_private_auth(candidate), config["default_provider"])
            # Новый случайный ключ пространства кэша создаётся при каждом запуске.
            binding = wizard.checksum(source), wizard.checksum(key)
            change = "Создать закрытый файл подключения с новым пространством кэша."
        else:
            revision, addresses = fields["revision"], fields["addresses"].split()
            if action == "prepare-registration":
                registration = wizard.input_bytes(fields, "registration", model.REGISTRATION_MAX_BYTES)
                model.prepare_registration(temporary_file(work, "route", registration),
                                           temporary_file(work, "base", source), revision, addresses, candidate)
                added = json.loads(registration)["provider_id"]
            else:
                selected = fields["model"]
                wizard.require(selected in MODELS, "MODEL_REQUIRED")
                preset = model.zai_coding_plan(revision, addresses, MODELS[1] if selected == MODELS[0] else selected)
                result = model.extend_with_zai_coding_plan(config, preset, selected != MODELS[0]) if config else preset
                temporary_file(work, target.name,
                               (json.dumps(result, ensure_ascii=False, sort_keys=True, indent=2) + "\n").encode())
                added = "zai-coding-plan"
            config = model.configuration(candidate)
            route = next(item for item in config["providers"] if item["provider_id"] == added)
            binding = wizard.checksum(wizard.read_file(candidate, model.CONFIGURATION_MAX_BYTES, private=True))
            host = model.provider_hostname(route["base_url"])
            change = f"Создать отдельный каталог. Маршрут {added} · {host} · {', '.join(route['address_cidrs'])}"
        details = f"{change}\nПо умолчанию · {describe(config)}\nФайл · {target}\nВ установке изменений не будет."
        review = Review(action, details, (binding, location(folder)))
        if approved is None:
            return review

        def publish():
            candidate_bytes = wizard.read_file(candidate, MAX_AUTH + model.CONFIGURATION_MAX_BYTES, private=True)
            os.link(candidate, target)
            candidate.unlink()
            wizard.sync_directory(folder)
            wizard.require(wizard.read_file(target, len(candidate_bytes), private=True) == candidate_bytes,
                           "PROVIDER_FILE_UNCONFIRMED")
            return f"Файл {target.name} сохранён и проверен. {describe(config)}", str(target)

        with wizard.lock_directory(folder):
            return perform(folder, review, approved, publish)


class Operator(bootstrap.Operator):
    """Ограничивает команды штатного исполнителя выбранным закрытым снимком подключения."""

    def __init__(self, config):
        super().__init__(config["context"])
        self.kubeconfig = config["kubeconfig"]

    def call(self, argv, payload=None):
        return run(["kubectl", "--kubeconfig", self.kubeconfig, "--context", self.context,
                    "--request-timeout=30s", *argv], payload, timeout=45)


def metadata(operator):
    return operator.get("configmap", bootstrap.META, "kodex-system", absent=True)


def verify(operator, epoch, state, key, expected_digest=None):
    before = metadata(operator)
    bootstrap.require(before and operator.verify_metadata())
    pins = before["data"]
    if expected_digest:
        bootstrap.require(pins["contentSHA256"] == expected_digest)
    if state == "CURRENT":
        row = operator.snapshot(key)
        bootstrap.require(row["credential"] == pins)
        raw, _ = bootstrap.validate(operator.get("secret", pins["secretName"]), pins, row["accountRef"], key,
                                    seed_epoch=epoch)
        bootstrap.require_definition(raw, row["definitionKey"])
        bootstrap.require(operator.snapshot(key) == row)
        result = f"Подключение {key} совпадает с текущей версией {row['version']}."
    else:
        bootstrap.require(before["metadata"]["annotations"].get(bootstrap.SEED_EPOCH) == epoch)
        raw, canonical = bootstrap.validate(operator.get("secret", pins["secretName"]), pins, "", key, seed_epoch=epoch)
        bootstrap.require(not canonical and bootstrap.bootstrap_key(raw) == key)
        result = f"Начальное подключение {key} подтверждено. После запуска восстановите текущее подключение."
    bootstrap.require(operator.namespace_epoch() == epoch and operator.owner_state() == state and metadata(operator) == before)
    return result + " Доступ к модели не проверялся.", None


def connection(action, fields, approved=None):
    wizard.require(action in REMOTE and wizard.CONTEXT_NAME.fullmatch(fields["context"]), "INVALID_PROVIDER_CONTEXT")
    config = {name: fields[name] for name in ("context", "kubeconfig")}
    with wizard.sealed_connection(config) as (pinned, hashes):
        snapshot = json.loads(wizard.read_file(Path(pinned["kubeconfig"]), 8 << 20, private=True))
        wizard.require(not any("exec" in row["user"] or "auth-provider" in row["user"] for row in snapshot["users"]),
                       "STATIC_KUBECONFIG_REQUIRED")
        operator = Operator(pinned)
        bootstrap.require(operator.call(["config", "current-context"]).decode().strip() == config["context"])
        before = metadata(operator)
        operator.check_metadata = lambda existing: bootstrap.require(existing == before)
        if before is None and not fields["account"] and action in ("verify-metadata", "recover"):
            return "Подключение отложено. Метаданные отсутствуют. Для восстановления укажите ключ учётной записи.", None
        epoch, state = operator.namespace_epoch(), operator.owner_state()
        bootstrap.require(state in ("CURRENT", "FRESH"))
        current = (before or {}).get("metadata", {}).get("annotations", {}).get("kodex.dev/provider-account-key", "")
        key = fields["account"] or current
        raw = None
        if action == "seed":
            bootstrap.require(state == "FRESH")
            raw = bootstrap.auth_valid(wizard.input_bytes(fields, "auth", MAX_AUTH, private=True))
            key = key or bootstrap.bootstrap_key(raw)
            bootstrap.require(key == bootstrap.bootstrap_key(raw))
        bootstrap.require(re.fullmatch(r"[a-z][a-z0-9_-]{1,95}", key) and (not current or key == current))
        operator.bootstrap_account_key = key
        if action == "verify-metadata":
            message, _ = verify(operator, epoch, state, key)
            if fields["auth"]:
                selected = bootstrap.auth_valid(wizard.input_bytes(fields, "auth", MAX_AUTH, private=True))
                bootstrap.require(metadata(operator) == before)
                if bootstrap.digest(selected) == before["data"]["contentSHA256"]:
                    message += " Выбранный файл совпадает."
                else:
                    message += " Выбранный файл отличается от текущего подключения."
            return message, None
        folder = directory(fields)
        version, row = 0, None
        change = "Создать начальный Secret и закрепить его в метаданных этой установки."
        if action != "seed":
            bootstrap.require(state == "CURRENT")
            row = operator.snapshot(key)
            version = row["version"]
            bootstrap.require(fields["policy"] in POLICIES)
            if action == "import" and (fields["policy"] == POLICIES[1] or not row["credential"]):
                raw = bootstrap.auth_valid(wizard.input_bytes(fields, "auth", MAX_AUTH, private=True))
                bootstrap.require_definition(raw, row["definitionKey"])
                change = "Привязать импортированный ключ к учётной записи и обновить метаданные."
            else:
                pins = row["credential"]
                bootstrap.require(pins)
                material, _ = bootstrap.validate(operator.get("secret", pins["secretName"]), pins, row["accountRef"],
                                                  key, seed_epoch=epoch)
                bootstrap.require_definition(material, row["definitionKey"])
                change = "Сохранить текущий ключ и восстановить метаданные. Файл импорта не читается."
            change += f"\nПровайдер · {row['definitionKey']} · версия {version}"
        expected = bootstrap.digest(raw) if raw else row["credential"]["contentSHA256"]
        details = (f"{change}\n{config['context']} · kodex-system · {epoch}\nУчётная запись · {key}\n"
                   f"Журнал · {folder}\nНе запускайте установку параллельно.")
        review = Review(action, details, (hashes, before, state, row, expected, location(folder)), version)
        if approved is None:
            return review

        def publish():
            bootstrap.require(operator.namespace_epoch() == epoch and operator.owner_state() == state and
                              metadata(operator) == before)
            with tempfile.TemporaryDirectory(dir=folder) as temp:
                path = temporary_file(Path(temp), "auth.json", raw) if raw else None
                if action == "seed":
                    operator.seed(path, expected_epoch=epoch)
                else:
                    operator.reconcile(key, path, expected=row)
            return verify(operator, epoch, state, key, expected)

        with wizard.lock_directory(folder):
            return perform(folder, review, approved, publish)


class ProviderPanel(Panel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Начальная настройка провайдера", "")
        self.field("mode", "Этап", options=SECTIONS)
        self.field("directory", "Личный каталог и журнал (0700)", path="directory", readonly=True)
        start = self.page.grid_size()[1]
        self.field("catalog", "Каталог моделей (JSON)", path=True, readonly=True)
        self.field("registration", "Описание нового маршрута", path=True, readonly=True)
        self.field("revision", "Ревизия Git (40 знаков)")
        self.field("addresses", "Адреса CIDR через пробел")
        self.field("model", "Модель Z.ai по умолчанию", options=MODELS)
        self.field("api_key", "Файл ключа API (0600)", path=True, readonly=True)
        self.actions = self.buttons({k: ACTIONS[k] for k in ("validate", "prepare-auth")}, self.start)
        self.actions.update(self.buttons({k: ACTIONS[k] for k in ("preset-zai-coding-plan", "prepare-registration")}, self.start))
        split = self.page.grid_size()[1]
        self.field("context", "Контекст Kubernetes", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        self.field("account", "Ключ учётной записи (если нужен)")
        self.field("auth", "Файл подключения (0600)", path=True, readonly=True)
        self.field("policy", "При импорте", options=POLICIES)
        for group in (REMOTE[:2], REMOTE[2:]):
            self.actions.update(self.buttons({k: ACTIONS[k] for k in group}, self.start))
        self.buttons({"clear": "Снять выбор файла подключения"}, lambda _: self.values["auth"].set(""))
        self.sections = {widget: widget.grid_info()["row"] >= split for widget in self.page.winfo_children()
                         if widget.grid_info()["row"] >= start}
        for value in self.values.values():
            value.trace_add("write", self.refresh)
        self.refresh()

    def refresh(self, *_):
        remote = self.values["mode"].get() == SECTIONS[1]
        for widget, visible in self.sections.items():
            if visible == remote:
                widget.grid()
            else:
                widget.grid_remove()
        self.status.set("До запуска создайте начальное подключение. После сбоя сверьте состояние с выбранным файлом. "
                        "Используйте доверенный kubeconfig без внешних программ." if remote else
                        "Выберите каталог моделей или создайте его из профиля Z.ai. Новый файл сохраняется "
                        "без перезаписи. Ключ API укажите только через выбор закрытого файла.")

    def start(self, action):
        from tkinter import messagebox
        fields = self.fields()
        execute = connection if action in REMOTE else catalog

        def finish(result):
            message, output = result
            if output:
                self.values["auth" if action == "prepare-auth" else "catalog"].set(output)
            self.status.set(message)

        def confirm(review):
            if isinstance(review, tuple):
                finish(review)
                return
            if not messagebox.askokcancel(ACTIONS[action], review.details, parent=self.window, default="cancel"):
                self.status.set("Действие отменено до записи.")
                return
            self.run(lambda: execute(action, fields, review), finish, FAILED, "Проверка назначения, запись и сверка…")

        self.run(lambda: execute(action, fields), finish if action in READ else confirm, FAILED,
                 "Проверка источника и назначения…")
