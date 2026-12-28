"""Адрес последнего плана для сверки после изменения или исчезновения цели."""

import portable_wizard as wizard
from portable_operation import INVALID, Scope, UNRESOLVED, perform, prior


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

    def perform(self, anchor, review, approved, operation, *, bind_remainder=False):
        group = Scope(self.name, self.target, anchor)

        def validate():
            previous = self.latest()
            record = prior(self.folder, previous) if previous else None
            wizard.require(not record or record["state"] not in UNRESOLVED, "OPERATION_READBACK_REQUIRED")
            if bind_remainder and record and record["state"] == "RESUMABLE":
                wizard.require(record["proof"] == anchor, INVALID)
            wizard.write_json(self.path, {"anchor": anchor, "scope": str(group)}, replace=True)

        return perform(self.folder, group, review, approved, lambda: operation(group), evidence=anchor,
                       validate=validate)
