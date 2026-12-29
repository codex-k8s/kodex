"""Локальная сверка опубликованных материалов сканера через штатную диагностику."""

import importlib.util
import time
from pathlib import Path
from types import SimpleNamespace

import portable_wizard as wizard
from portable_kubernetes import Panel

spec = importlib.util.spec_from_file_location(
    "image_vulnerability_diagnostic", wizard.ROOT / "tools/diagnostics/read-image-vulnerabilities.py")
diagnostic = importlib.util.module_from_spec(spec)
spec.loader.exec_module(diagnostic)

ACTIONS = {"verify": "Сверить отчёт…"}
CONTEXT = "k3d-kodex"
KUBECONFIG = "/home/s/.kube/config"
FIELDS = {
    "deployment_uid": ("UID развёртывания реестра", diagnostic.UID),
    "artifact_ref": ("Артефакт (imgart_…)", diagnostic.ARTIFACT),
    "image_digest": ("Образ (sha256:…)", diagnostic.DIGEST),
    "evidence_manifest_digest": ("Манифест OCI (sha256:…)", diagnostic.DIGEST),
    "vulnerability_sha256": ("SHA-256 исходного отчёта", diagnostic.SHA),
    "projection_sha256": ("SHA-256 проекции отчёта", diagnostic.SHA),
    "admission_receipt_sha256": ("SHA-256 квитанции допуска", diagnostic.SHA),
    "risk_acceptance_sha256": ("SHA-256 принятия риска, если есть", diagnostic.SHA),
}
INTRO = ("Только k3d-kodex. Укажите данные из независимой ведомости владельца. "
         "Сверка читает сохранённые материалы в реестре и не меняет решение о допуске образа.")
CONNECTION = ("Проверьте контекст k3d-kodex и личный kubeconfig /home/s/.kube/config с правами 0600. "
              "Нужны TLS и подключение без внешнего обработчика входа.")
ERROR = "Сверка не завершена. Проверьте подключение и права на чтение реестра."
FAILURES = {
    "REGISTRY_READBACK_FAILED": "Нет ответа реестра. Проверьте доступ к Pod, ReplicaSet, Deployment и право pods/exec.",
    "REGISTRY_READBACK_TIMEOUT": "Время чтения реестра истекло. Проверьте связь и повторите сверку.",
    "REGISTRY_DEPLOYMENT_UID_MISMATCH": "UID развёртывания не совпал. Уточните цель у владельца установки.",
    "REGISTRY_POD_UID_CHANGED": "Во время проверки сменился Pod. Сверьте цель перед повтором.",
    "REGISTRY_POD_NOT_READY": "Готовность и состав Pod реестра не подтверждены.",
    "INVALID_KUBECONFIG_METADATA": CONNECTION,
    "SAFE_SUMMARY_EXCEEDS_BOUND": "Сводка превышает допустимый размер. Данные не показаны.",
}
MISMATCH = ("Материалы не подтверждены. Сверьте артефакт, образ, манифест, отпечатки отчётов, "
            "квитанции и решения о риске с ведомостью владельца.")


def validate(fields):
    if fields["context"] != CONTEXT or fields["kubeconfig"] != KUBECONFIG:
        return CONNECTION
    for key, (title, pattern) in FIELDS.items():
        if key == "risk_acceptance_sha256" and not fields[key]:
            continue
        if not pattern.fullmatch(fields[key]):
            return "Проверьте поле «" + title + "»."
    return ""


def check_user(config, *, flattened=False):
    """Запрещаем внешнюю авторизацию и подмену пользователя до обращения к кластеру."""
    context, = [item["context"] for item in config["contexts"] if item["name"] == CONTEXT]
    user, = [item["user"] for item in config["users"] if item["name"] == context["user"]]
    wizard.require(isinstance(user, dict) and not {
        "exec", "auth-provider", "as", "as-uid", "as-groups", "as-user-extra", "tokenFile",
    }.intersection(user), "IMAGE_EVIDENCE_USER_REJECTED")
    if flattened:
        cluster, = [item["cluster"] for item in config["clusters"] if item["name"] == context["cluster"]]
        allowed = {"token", "client-certificate-data", "client-key-data"}
        wizard.require(not cluster.get("proxy-url") and not cluster.get("certificate-authority") and
                       user.keys() <= allowed and (user.get("token") or
                       (user.get("client-certificate-data") and user.get("client-key-data"))),
                       "IMAGE_EVIDENCE_CONNECTION_REJECTED")


def verify(fields):
    """Сетевые запросы используют только проверенный снимок штатного подключения."""
    invalid = validate(fields)
    if invalid:
        return invalid, None
    options = SimpleNamespace(context=CONTEXT, kubeconfig=KUBECONFIG, **{key: fields[key] for key in FIELDS})
    config = dict(context=CONTEXT, kubeconfig=KUBECONFIG)
    try:
        diagnostic.registry_binding(options)
        original = wizard.input_bytes(config, "kubeconfig", wizard.KUBECONFIG_SIZE_LIMIT, private=True)
        check_user(wizard.yaml.safe_load(original))
        with wizard.sealed_connection(config) as (pinned, hashes):
            if wizard.checksum(original) != hashes["kubeconfigSHA256"]:
                return CONNECTION, None
            snapshot = diagnostic.decode(wizard.read_file(Path(pinned["kubeconfig"]), 8 << 20, private=True))
            check_user(snapshot, flattened=True)
            encoded = diagnostic.diagnostic_result(options, _snapshot=pinned["kubeconfig"])
            current = wizard.input_bytes(config, "kubeconfig", wizard.KUBECONFIG_SIZE_LIMIT, private=True)
            if wizard.checksum(current) != hashes["kubeconfigSHA256"]:
                return "Во время сверки изменилось подключение. Повторите проверку.", None
    except diagnostic.Rejected as error:
        return FAILURES.get(str(error), MISMATCH), None
    except (OSError, wizard.Rejected, wizard.yaml.YAMLError, ValueError, KeyError, TypeError):
        return CONNECTION, None
    return ("Отпечатки совпали. Подпись не проверялась. Указанные сканером диапазоны "
            "исправлений требуют отдельной проверки."), diagnostic.decode(encoded)


def details(report):
    risk = "есть" if report["riskAcceptancePresent"] else "нет"
    lines = [
        f"Артефакт · {report['artifactRef']}", f"Образ · {report['imageDigest']}",
        f"Совпадений · {report['matchCount']}    Уникальных уязвимостей · {report['uniqueAdvisoryCount']}",
        " · ".join(f"{row['severity']} {row['matchCount']}" for row in report["severityCounts"]),
        f"Высокая или критическая опасность без исключений · {report['highOrCriticalMatchCount']}",
        f"Блокирующих · {report['blockingMatchCount']}    Без исправления · {report['unresolvedNoFixMatchCount']}"
        f"    Исключённых · {report['suppressedMatchCount']}",
        f"Решение о принятии риска · {risk}",
        f"Пакетов с блокирующими уязвимостями · {report['packageCount']}",
    ]
    for item in report["packages"]:
        lines.append(f"{item['package']} {item['version']} ({item['ecosystem']}) · {item['blockingMatchCount']}")
    for item in report["advisories"]:
        lines.append(f"{item['advisory']} · {item['package']} {item['version']} ({item['ecosystem']})"
                     f" · исправления по отчёту · {', '.join(item['fixExpressions'])}")
    return "\n".join(lines)


class ImageEvidencePanel(Panel):
    def __init__(self, parent, context, kubeconfig):
        from tkinter.scrolledtext import ScrolledText
        super().__init__(parent, "Сверка отчёта сканера", INTRO)
        self.field("context", "Контекст Kubernetes", initial=context or CONTEXT)
        self.field("kubeconfig", "Kubeconfig (0600)", initial=kubeconfig, path=True)
        for key, (title, _) in FIELDS.items():
            self.field(key, title)
        self.actions = self.buttons(ACTIONS, self.start)
        self.output = ScrolledText(self.page, width=82, height=10, state="disabled", wrap="word")
        row = self.page.grid_size()[1]
        self.page.rowconfigure(row, weight=1)
        self.output.grid(row=row, column=0, columnspan=3, sticky="nsew")
        for value in self.values.values():
            value.trace_add("write", self.invalidate)
        self.timer = None

    def show(self, text, data=None):
        self.status.set(text)
        self.output.configure(state="normal")
        self.output.delete("1.0", "end")
        if data:
            self.output.insert("1.0", details(data))
        self.output.configure(state="disabled")

    def invalidate(self, *_):
        self.show(INTRO)

    def refresh(self):
        if self.timer is not None:
            self.window.after_cancel(self.timer)
            self.timer = None

    def start(self, action):
        from tkinter import messagebox
        if self.pending or action not in ACTIONS:
            return
        fields = self.fields()
        invalid = validate(fields)
        self.show(invalid or INTRO)
        if invalid or not messagebox.askokcancel(ACTIONS[action],
                f"{CONTEXT} · kodex-system · {diagnostic.DEPLOYMENT}\nUID · {fields['deployment_uid']}\n"
                f"Артефакт · {fields['artifact_ref']}\nОбраз · {fields['image_digest']}\n"
                "Для чтения файлов мастер выполнит штатную команду в контейнере реестра. "
                "Повторного сканирования и записи не будет.", parent=self.window, default="cancel"):
            return
        started = time.monotonic()

        def tick():
            if self.pending:
                self.status.set(f"Сверка отчёта · прошло {int(time.monotonic() - started)} с")
                self.timer = self.window.after(1000, tick)

        def finish(result):
            if fields == self.fields():
                self.show(*result)
            else:
                self.invalidate()

        self.run(lambda: verify(fields), finish, ERROR, "Сверка отчёта…")
        tick()
