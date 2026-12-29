"""Явный состав дальнейших шагов после частичного запуска рабочих служб."""

from dataclasses import asdict, dataclass
from pathlib import Path

import yaml

import authority_registry
import component_image_profile as images
import portable_wizard as wizard

STAGE = "workloads-profile"
INVALID = "WORKLOAD_PROFILE_REQUIRED"


@dataclass(frozen=True)
class Profile:
    preserve: bool
    buildkit: str
    api: bool
    egress: bool
    apparmor: str | None
    scanner: str
    antivirus: str
    storage: str
    mirrors: str = ""
    component: str = ""
    component_sha: str = ""
    lock: str = ""
    previous: str = ""
    previous_sha: str = ""

    def resources(self):
        wizard.require(type(self.preserve) is bool and type(self.api) is bool and type(self.egress) is bool and
                       self.buildkit in ("standard", "nested-userns") and
                       self.apparmor in (None, "", "kodex-provider-runtime") and
                       self.scanner in wizard.OPTIONS["clamav_mode"] and
                       self.antivirus in wizard.OPTIONS["artifact_antivirus_mode"] and
                       self.storage in wizard.OPTIONS["clamav_storage_profile"] and
                       isinstance(self.mirrors, str) and len(self.mirrors) <= 8192, INVALID)
        if not self.component:
            wizard.require(not (self.previous or self.previous_sha or self.component_sha or self.lock), INVALID)
            return None, None
        for path in (self.component, self.lock, self.previous):
            if path:
                file = wizard.path_of(path)
                wizard.require(file.resolve() == file, INVALID)
                wizard.read_file(file, 4 << 20, private=True)
        wizard.require(self.lock and bool(self.previous) == bool(self.previous_sha), INVALID)
        lock = Path(self.lock)
        current = images.load(Path(self.component), self.component_sha, lock)
        previous = images.load_predecessor(current[0], Path(self.previous) if self.previous else None,
                                            self.previous_sha or None, lock)
        return current, previous

    def render(self, raw):
        current, previous = self.resources()
        original = [row for row in yaml.safe_load_all(raw) if row is not None]
        wizard.require(0 < len(original) <= 10000, INVALID)
        result, _, _ = authority_registry.workload_variants(
            original, preserve_observability_profile=self.preserve, buildkit_profile=self.buildkit,
            repair_api_endpoints=self.api, repair_egress_secret_access=self.egress,
            provider_apparmor_profile=self.apparmor, clamav_mode=self.scanner, artifact_antivirus_mode=self.antivirus,
            clamav_storage_profile=self.storage, clamav_mirrors=self.mirrors,
            component_image=current, previous_component_image=previous)
        return raw if result == original else yaml.safe_dump_all(result, sort_keys=False).encode()

    def options(self):
        return dict(clamav_mode=self.scanner, artifact_antivirus_mode=self.antivirus,
                    clamav_storage_profile=self.storage, clamav_mirrors=self.mirrors)

    def flags(self):
        flags = ["--buildkit-runtime-profile", self.buildkit]
        if self.preserve:
            flags.append("--preserve-observability-profile")
        if self.api:
            flags.append("--repair-kubernetes-api-endpoints")
        if self.egress:
            flags.append("--repair-egress-secret-access")
        if self.apparmor is not None:
            flags.extend(("--provider-apparmor-profile", self.apparmor))
        if self.component:
            flags.extend(("--component-image-profile", self.component, "--component-image-profile-sha256",
                          self.component_sha, "--base-release-lock", self.lock))
        if self.previous:
            flags.extend(("--previous-component-image-profile", self.previous,
                          "--previous-component-image-profile-sha256", self.previous_sha))
        return flags

    def pins(self):
        return asdict(self)
