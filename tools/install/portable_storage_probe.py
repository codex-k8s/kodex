"""Изолированная проба выдачи временного тома и повторная сверка её ресурсов."""

import json
import re
import subprocess
import time
from uuid import uuid4


ACTIVE = "storage-probe.json"
FORMAT = "kodex.portable-storage-probe/v1"
OWNER = "kodex.dev/storage-probe"
SIZE = "64Mi"
CLAIM = "scratch"
NAMESPACE_PREFIX = "kodex-probe-"
UID = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}")
NAME = re.compile(r"[a-z0-9][a-z0-9.-]{0,251}[a-z0-9]|[a-z0-9]")
IMAGE = re.compile(r"docker\.io/library/postgres:[0-9.]+-alpine[0-9.]+@sha256:[0-9a-f]{64}")
MODES = ("Immediate", "WaitForFirstConsumer")
CLASS_FIELDS = ("provisioner", "parameters", "mountOptions", "allowedTopologies", "volumeBindingMode", "reclaimPolicy")
DEFAULT_ANNOTATIONS = ("storageclass.kubernetes.io/is-default-class", "storageclass.beta.kubernetes.io/is-default-class")
RESOURCES = {
    "namespace": ("Namespace", "/api/v1/namespaces/{name}"),
    "class": ("StorageClass", "/apis/storage.k8s.io/v1/storageclasses/{name}"),
    "claim": ("PersistentVolumeClaim", "/api/v1/namespaces/{namespace}/persistentvolumeclaims/{name}"),
    "writer": ("Pod", "/api/v1/namespaces/{namespace}/pods/{name}"),
    "reader": ("Pod", "/api/v1/namespaces/{namespace}/pods/{name}"),
}


class ProbeError(Exception):
    """Код отказа для оператора, без stderr внешнего API."""


def require(condition, code):
    if not condition:
        raise ProbeError(code)


def class_settings(resource):
    values = {key: resource[key] for key in CLASS_FIELDS if key in resource}
    return {"volumeBindingMode": "Immediate", "reclaimPolicy": "Delete"} | values


def source_settings(resource, name, uid, details):
    settings = class_settings(resource)
    require(resource["kind"] == "StorageClass" and resource["metadata"]["name"] == name and
            resource["metadata"]["uid"] == uid and not resource["metadata"].get("deletionTimestamp") and
            settings["volumeBindingMode"] == details["bindingMode"] and
            settings.get("provisioner") == details["provisioner"] and settings["reclaimPolicy"] == details["reclaimPolicy"],
            "STORAGE_PROBE_CLASS_CHANGED")
    require(settings.get("provisioner") not in (None, "", "kubernetes.io/no-provisioner") and
            settings["volumeBindingMode"] in MODES and settings["reclaimPolicy"] == "Delete",
            "STORAGE_PROBE_CLASS_UNSUPPORTED")
    return settings


class Kubernetes:
    def __init__(self, config, *, environment):
        self.environment = environment
        self.connection = ("kubectl", "--kubeconfig", config["kubeconfig"], "--context", config["context"],
                           "--request-timeout=12s")

    def call(self, *args, body=None):
        data = json.dumps(body).encode() if body is not None else b""
        try:
            result = subprocess.run([*self.connection, *args], input=data, capture_output=True, timeout=16, check=False,
                                    env=self.environment)
        except subprocess.TimeoutExpired:
            raise ProbeError("STORAGE_PROBE_API_TIMEOUT") from None
        require(result.returncode == 0, "STORAGE_PROBE_API_FAILED")
        return json.loads(result.stdout) if result.stdout.strip() else None

    def get(self, kind, name, namespace=None):
        scope = ("-n", namespace) if namespace is not None else ()
        return self.call("get", kind, name, *scope, "--ignore-not-found", "-o", "json")

    def list(self, kind, namespace=None):
        scope = ("-n", namespace) if namespace is not None else ()
        return self.call("get", kind, *scope, "-o", "json")["items"]

    def create(self, resource, *, dry_run=False):
        options = ("--dry-run=server",) if dry_run else ()
        return self.call("create", "-f", "-", "-o", "json", *options, body=resource)

    def delete(self, path, uid):
        return self.call("delete", "--raw", path, "-f", "-", body={
            "apiVersion": "v1", "kind": "DeleteOptions", "preconditions": {"uid": uid},
        })


def wait_for(predicate, code, *, seconds=100):
    deadline = time.monotonic() + seconds
    while True:
        result = predicate()
        if result:
            return result
        require(time.monotonic() < deadline, code)
        time.sleep(2)


def new_attempt(connection, name, uid, settings):
    return {"schema": FORMAT, "attempt": uuid4().hex, "connection": connection, "storageClass": name,
            "storageClassUID": uid, "bindingMode": settings["volumeBindingMode"],
            "provisioner": settings["provisioner"], "request": SIZE, "objects": {}, "volume": None,
            "ioVerified": False, "failure": None, "stage": "prepare"}


class Probe:
    def __init__(self, kube, journal, data, store):
        require(data.get("schema") == FORMAT and re.fullmatch(r"[0-9a-f]{32}", data.get("attempt", "")) and
                set(data["objects"]) <= RESOURCES.keys() and
                all(uid is None or UID.fullmatch(uid) for uid in data["objects"].values()),
                "STORAGE_PROBE_RECEIPT_REJECTED")
        saved_volume = data["volume"]
        require(saved_volume is None or (NAME.fullmatch(saved_volume["name"]) and UID.fullmatch(saved_volume["uid"])),
                "STORAGE_PROBE_RECEIPT_REJECTED")
        self.kube = kube
        self.journal = journal
        self.data = data
        self.store = store
        self.name = NAMESPACE_PREFIX + data["attempt"]
        self.labels = {OWNER: data["attempt"]}

    def save(self, stage=None):
        if stage is not None:
            self.data["stage"] = stage
        self.store(self.journal, self.data)

    def check_target(self):
        system = self.kube.get("Namespace", "kube-system")
        require(system is not None and system["metadata"]["uid"] == self.data["connection"]["clusterUID"],
                "STORAGE_PROBE_TARGET_CHANGED")

    def coordinates(self, key):
        if key in ("namespace", "class"):
            return self.name, None
        return (CLAIM if key == "claim" else key), self.name

    def read(self, key):
        name, namespace = self.coordinates(key)
        return self.kube.get(RESOURCES[key][0], name, namespace)

    def check_object(self, key, observed):
        name, namespace = self.coordinates(key)
        metadata = observed["metadata"]
        uid = metadata["uid"]
        expected = self.data["objects"][key]
        require(observed["kind"] == RESOURCES[key][0] and metadata["name"] == name and
                metadata.get("namespace") == namespace and UID.fullmatch(uid) and
                metadata.get("labels", {}).get(OWNER) == self.data["attempt"] and (expected is None or expected == uid),
                "STORAGE_PROBE_OWNERSHIP_CONFLICT")
        if expected is None:
            self.data["objects"][key] = uid
            self.save()
        return observed

    def own(self, key):
        observed = self.read(key)
        if observed is None:
            require(self.data["objects"][key] is not None, "STORAGE_PROBE_CREATE_UNCONFIRMED")
            return None
        return self.check_object(key, observed)

    def create(self, key, spec):
        self.check_target()
        if self.coordinates(key)[1] is not None:
            namespace = self.own("namespace")
            require(namespace is not None and not namespace["metadata"].get("deletionTimestamp"),
                    "STORAGE_PROBE_NAMESPACE_UNAVAILABLE")
        require(self.read(key) is None, "STORAGE_PROBE_OWNERSHIP_CONFLICT")
        name, namespace = self.coordinates(key)
        kind, path = RESOURCES[key]
        api_version = "storage.k8s.io/v1" if path.startswith("/apis/") else "v1"
        metadata = {"name": name, "labels": self.labels}
        if namespace is not None:
            metadata["namespace"] = namespace
        if key == "namespace":
            metadata["labels"] = self.labels | {"pod-security.kubernetes.io/enforce": "restricted"}
        if key == "class":
            metadata["annotations"] = dict.fromkeys(DEFAULT_ANNOTATIONS, "false")
        resource = {"apiVersion": api_version, "kind": kind, "metadata": metadata} | spec
        self.save(key)
        dry_run = self.kube.create(resource, dry_run=True)
        if key == "class":
            self.check_temporary_class(dry_run, spec)
        if key in ("writer", "reader"):
            self.check_pod(dry_run, spec["spec"])
        if key == "claim":
            self.check_claim(dry_run)
            require(not dry_run["spec"].get("volumeName"), "STORAGE_PROBE_CLAIM_CLASS_CHANGED")
        self.data["objects"][key] = None
        self.save()
        try:
            created = self.kube.create(resource)
        except ProbeError:
            observed = self.own(key)  # Читаем тот же nonce. Никакого повторного POST.
            require(observed is not None, "STORAGE_PROBE_CREATE_UNCONFIRMED")
            return observed
        self.check_object(key, created)
        observed = self.own(key)
        require(observed is not None, "STORAGE_PROBE_CREATE_UNCONFIRMED")
        return observed

    def check_temporary_class(self, observed, settings):
        require(class_settings(observed) == settings and all(
            observed["metadata"].get("annotations", {}).get(key) != "true" for key in DEFAULT_ANNOTATIONS
        ), "STORAGE_PROBE_TEMPORARY_CLASS_CHANGED")

    def pod(self, key, image, *, read_only=False):
        marker = self.data["attempt"]
        script = (f'test "$(cat /probe/qualification)" = "{marker}"' if read_only else
                  f"umask 027; printf '%s' '{marker}' > /probe/qualification; sync")
        spec = {
            "restartPolicy": "Never", "activeDeadlineSeconds": 90, "automountServiceAccountToken": False,
            "enableServiceLinks": False,
            "securityContext": {"runAsNonRoot": True, "runAsUser": 70, "runAsGroup": 70, "fsGroup": 70,
                                "seccompProfile": {"type": "RuntimeDefault"}},
            "containers": [{"name": "probe", "image": image, "imagePullPolicy": "IfNotPresent",
                "command": ["/bin/sh", "-ec", script],
                "securityContext": {"allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True,
                                    "capabilities": {"drop": ["ALL"]}},
                "resources": {"requests": {"cpu": "10m", "memory": "8Mi", "ephemeral-storage": "8Mi"},
                              "limits": {"cpu": "150m", "memory": "32Mi", "ephemeral-storage": "32Mi"}},
                "volumeMounts": [{"name": "scratch", "mountPath": "/probe", "readOnly": read_only}]}],
            "volumes": [{"name": "scratch", "persistentVolumeClaim": {"claimName": CLAIM, "readOnly": read_only}}],
        }
        self.create(key, {"spec": spec})

        def completed():
            observed = self.own(key)
            require(observed is not None, "STORAGE_PROBE_POD_DISAPPEARED")
            self.check_pod(observed, spec)
            status = observed.get("status", {})
            require(status.get("phase") != "Failed", "STORAGE_PROBE_POD_FAILED")
            if status.get("phase") != "Succeeded":
                return False
            containers = status.get("containerStatuses", [])
            require(len(containers) == 1 and containers[0]["name"] == "probe" and
                    containers[0]["imageID"].endswith("@" + image.split("@", 1)[1]) and
                    containers[0]["state"]["terminated"]["exitCode"] == 0,
                    "STORAGE_PROBE_POD_RESULT_MISMATCH")
            return True

        wait_for(completed, "STORAGE_PROBE_POD_TIMEOUT")

    def check_pod(self, resource, expected):
        observed = resource["spec"]
        containers = observed["containers"]
        source = expected["containers"][0]
        expected_mount = source["volumeMounts"][0]
        expected_claim = expected["volumes"][0]["persistentVolumeClaim"]
        require(len(containers) == 1 and not observed.get("initContainers") and not observed.get("ephemeralContainers") and
                all(observed.get(key) == expected[key] for key in (
                    "restartPolicy", "activeDeadlineSeconds", "automountServiceAccountToken", "enableServiceLinks")) and
                all(observed["securityContext"].get(key) == value for key, value in expected["securityContext"].items()),
                "STORAGE_PROBE_POD_SPEC_CHANGED")
        container, = containers
        mounts = container.get("volumeMounts", [])
        volumes = observed.get("volumes", [])
        require(all(container.get(key) == source[key] for key in ("name", "image", "command", "securityContext")) and
                not container.get("args") and not container.get("volumeDevices") and len(mounts) == len(volumes) == 1,
                "STORAGE_PROBE_POD_SPEC_CHANGED")
        mount, = mounts
        volume, = volumes
        claim = volume.get("persistentVolumeClaim", {})
        require(mount["name"] == volume["name"] == expected_mount["name"] and
                mount["mountPath"] == expected_mount["mountPath"] and not mount.get("subPath") and
                not mount.get("subPathExpr") and mount.get("readOnly", False) == expected_mount["readOnly"] and
                claim.get("claimName") == expected_claim["claimName"] and
                claim.get("readOnly", False) == expected_claim["readOnly"], "STORAGE_PROBE_POD_SPEC_CHANGED")

    def save_volume(self, volume):
        spec = volume["spec"]
        metadata = volume["metadata"]
        claim = spec.get("claimRef", {})
        require(volume["kind"] == "PersistentVolume" and UID.fullmatch(metadata["uid"]) and
                NAME.fullmatch(metadata["name"]) and self.data["objects"].get("claim") is not None and
                (claim.get("namespace"), claim.get("name"), claim.get("uid")) ==
                (self.name, CLAIM, self.data["objects"]["claim"]) and spec.get("storageClassName") == self.name and
                spec.get("persistentVolumeReclaimPolicy") == "Delete" and
                metadata.get("annotations", {}).get("pv.kubernetes.io/provisioned-by") == self.data["provisioner"],
                "STORAGE_PROBE_VOLUME_OWNERSHIP_CONFLICT")
        proof = {"name": metadata["name"], "uid": metadata["uid"]}
        require(self.data["volume"] in (None, proof), "STORAGE_PROBE_VOLUME_OWNERSHIP_CONFLICT")
        if self.data["volume"] is None:
            self.data["volume"] = proof
            self.save()

    def check_claim(self, claim):
        require(claim["spec"]["storageClassName"] == self.name and
                claim["spec"]["accessModes"] == ["ReadWriteOnce"] and
                claim["spec"]["resources"]["requests"]["storage"] == SIZE and
                not claim["spec"].get("dataSource") and not claim["spec"].get("dataSourceRef") and
                "volume.beta.kubernetes.io/storage-class" not in claim["metadata"].get("annotations", {}),
                "STORAGE_PROBE_CLAIM_CLASS_CHANGED")

    def verify_bound_volume(self):
        claim = self.own("claim")
        require(claim is not None and claim["status"]["phase"] == "Bound", "STORAGE_PROBE_CLAIM_NOT_BOUND")
        self.check_claim(claim)
        volume = self.kube.get("pv", claim["spec"]["volumeName"])
        require(volume is not None, "STORAGE_PROBE_VOLUME_MISSING")
        self.save_volume(volume)

    def measure(self, settings, image):
        self.create("namespace", {})
        self.check_temporary_class(self.create("class", settings), settings)
        claim = self.create("claim", {"spec": {"accessModes": ["ReadWriteOnce"], "storageClassName": self.name,
                                              "resources": {"requests": {"storage": SIZE}}}})
        self.check_claim(claim)
        self.pod("writer", image)
        self.verify_bound_volume()
        self.pod("reader", image, read_only=True)
        self.verify_bound_volume()
        current = self.kube.get("StorageClass", self.data["storageClass"])
        require(current is not None and current["metadata"]["uid"] == self.data["storageClassUID"] and
                class_settings(current) == settings, "STORAGE_PROBE_CLASS_CHANGED")
        self.data["ioVerified"] = True
        self.save()

    def delete(self, key):
        if key not in self.data["objects"]:
            return
        self.check_target()
        observed = self.own(key)
        if observed is None:
            return
        if not observed["metadata"].get("deletionTimestamp"):
            name, namespace = self.coordinates(key)
            path = RESOURCES[key][1].format(namespace=namespace, name=name)
            self.kube.delete(path, observed["metadata"]["uid"])
        wait_for(lambda: self.own(key) is None, "STORAGE_PROBE_DELETE_TIMEOUT", seconds=65)

    def observe_volumes(self):
        if "class" not in self.data["objects"]:
            return []
        claim_uid = self.data["objects"].get("claim")
        matches = [volume for volume in self.kube.list("pv") if volume["spec"].get("storageClassName") == self.name or
                   (claim_uid is not None and volume["spec"].get("claimRef", {}).get("uid") == claim_uid)]
        require(len(matches) <= 1, "STORAGE_PROBE_VOLUME_OWNERSHIP_CONFLICT")
        for volume in matches:
            self.save_volume(volume)
        return matches

    def cleanup(self):
        self.check_target()
        self.save("cleanup")
        # Разрешаем потерянные ACK по nonce до удаления, чтобы не оставить поздний POST без проверки.
        for key in self.data["objects"]:
            self.own(key)
        for key in ("reader", "writer"):
            self.delete(key)
        if "claim" in self.data["objects"] and (claim := self.own("claim")) is not None:
            self.check_claim(claim)
            if volume_name := claim["spec"].get("volumeName"):
                volume = self.kube.get("pv", volume_name)
                require(volume is not None, "STORAGE_PROBE_VOLUME_MISSING")
                self.save_volume(volume)
        self.observe_volumes()
        self.delete("claim")

        def volumes_removed():
            if self.observe_volumes():
                return False
            known = self.data["volume"]
            if known is None:
                return True
            volume = self.kube.get("pv", known["name"])
            if volume is None:
                return True
            self.save_volume(volume)
            return False

        wait_for(volumes_removed, "STORAGE_PROBE_VOLUME_RECLAIM_TIMEOUT", seconds=85)
        if "namespace" in self.data["objects"] and self.own("namespace") is not None:
            require(not self.kube.list("pods", self.name) and not self.kube.list("pvc", self.name),
                    "STORAGE_PROBE_NAMESPACE_NOT_EMPTY")
        self.delete("namespace")
        self.delete("class")
        require(volumes_removed(), "STORAGE_PROBE_VOLUME_RECLAIM_TIMEOUT")

    def finish(self, *, recovered):
        self.cleanup()
        status = "STORAGE_PROBE_PASSED" if self.data["ioVerified"] else (
            "STORAGE_PROBE_CLEANED_UP" if recovered else "STORAGE_PROBE_FAILED"
        )
        self.data.update({"stage": "completed", "status": status, "cleanupVerified": True,
                          "volumeReclaimed": self.data["volume"] is not None})
        self.save()
        # Перенос выполняет вызывающий код после сохранения результата.
        return {key: self.data[key] for key in ("status", "storageClass", "bindingMode", "request", "ioVerified",
                                               "cleanupVerified", "volumeReclaimed", "failure")}

    def fail(self, reason):
        self.data["failure"] = {"stage": self.data["stage"], "code": reason}
        self.save()
