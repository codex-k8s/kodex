"""Адрес последнего плана для сверки после изменения или исчезновения цели."""

import os

import portable_wizard as wizard
from portable_operation import INVALID, Scope, UNRESOLVED, perform, prior, reconcile


class LocalHistory:
    def __init__(self, folder, name, target):
        self.folder = folder
        self.name = name
        self.target = target
        self.path = folder / f"{Scope(name, target, 'current')}.pointer.json"

    def latest(self):
        if not self.path.exists() and not self.path.is_symlink():
            return None
        pointer = wizard.read_json(self.path)
        wizard.require(wizard.HEX.fullmatch(pointer["anchor"]), INVALID)
        group = Scope(self.name, self.target, pointer["anchor"])
        wizard.require(pointer["scope"] == str(group), INVALID)
        return group

    def perform(self, anchor, review, approved, operation, *, bind_remainder=False, prepare=None):
        group = Scope(self.name, self.target, anchor)
        pointer = {"anchor": anchor, "scope": str(group)}

        def staged(attempt):
            return self.folder / f"{group}-{attempt}.staged.json"

        def recover():
            # Переименование атомарно убирает подготовленный файл до первого эффекта.
            # Если last уже записан, но указатель ещё не опубликован, прежний
            # план остаётся действующим. Закрываем только эту локальную заготовку.
            record = prior(self.folder, group)
            if not record or record["state"] != "STARTED" or self.latest() == group:
                return
            path = staged(record["attempt"])
            if os.path.lexists(path):
                wizard.require(wizard.read_json(path) == pointer and
                               reconcile(self.folder, group, review.action, "NOT_APPLIED",
                                         {"unpublished": pointer}, evidence=anchor), INVALID)

        def validate():
            previous = self.latest()
            record = prior(self.folder, previous) if previous else None
            wizard.require(not record or record["state"] not in UNRESOLVED, "OPERATION_READBACK_REQUIRED")
            if bind_remainder and record and record["state"] == "RESUMABLE":
                wizard.require(record["proof"] == anchor, INVALID)
            if not prepare:
                wizard.write_json(self.path, pointer, replace=True)

        def stage(attempt):
            prepare(attempt)
            wizard.write_json(staged(attempt), pointer)

        def publish():
            if prepare:
                attempt = prior(self.folder, group)["attempt"]
                os.replace(staged(attempt), self.path)
                wizard.sync_directory(self.folder)
            return operation(group)

        return perform(self.folder, group, review, approved, publish, evidence=anchor, validate=validate,
                       recover=recover if prepare else None, prepare=stage if prepare else None)
