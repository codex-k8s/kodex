"""Сверка цикла доказательства маршрута с представлением заявок в Control Center на временной PostgreSQL."""

import json
import os
from pathlib import Path
import shutil
import tempfile
import unittest
from unittest.mock import patch

import provider_catalog_online as online
from test_portable_archive_equivalence import LocalDatabase


class Registration(LocalDatabase, unittest.TestCase):
    def setUp(self):
        if not shutil.which("postgres"):
            self.skipTest("PostgreSQL 18 required on PATH")
        self.pg = Path(shutil.which("postgres")).resolve().parent
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.sock = self.root
        self.env = {k: os.environ[k] for k in ("LANG", "LD_LIBRARY_PATH") if k in os.environ}
        self.env.update(HOME=str(self.root), PATH=str(self.pg))
        self.start_db()
        migrations = Path(__file__).resolve().parents[2] / "services/internal/control-plane/cmd/cli/migrations"
        source = (migrations / "20261222000200_provider_route_decisions.sql").read_text()
        # Из миграции берём настоящий журнал исполнителя и защищённое представление API.
        # Смежные отношения содержат только поля, участвующие в проверке конкретной заявки.
        reviews = source[source.index("CREATE TABLE control_plane.provider_route_reviews"):source.index("REVOKE ALL")]
        view = source[source.index("CREATE VIEW control_plane.provider_route_review_status"):
                      source.index("REVOKE ALL ON control_plane.provider_route_review_status")]
        self.sql("postgres", """
            CREATE SCHEMA control_plane;
            CREATE TABLE control_plane.owner_claim_contracts (organization_id int, stable_key text, state text);
            INSERT INTO control_plane.owner_claim_contracts VALUES (1,'installation-owner','CLAIMED');
            CREATE TABLE control_plane.model_provider_route_registrations (
                id uuid PRIMARY KEY DEFAULT gen_random_uuid(), organization_id int, ref text, version bigint,
                provider_id text, registration_sha256 text, registration bytea, state text, problem_code text,
                submitted_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(), decided_by uuid,
                decline_reason text, plan_sha256 text, catalog_sha256 text, cluster_uid uuid, namespace_uid uuid
            );
            INSERT INTO control_plane.model_provider_route_registrations
                (organization_id,ref,version,provider_id,registration_sha256,registration,state)
            VALUES (1,'preg_'||repeat('r',24),1,'test-model-provider',repeat('a',64),
                '{"base_url":"https://model.example.org/v1","api":"CHAT_COMPLETIONS","models":[{"id":"test"}]}',
                'SUBMITTED');
        """ + reviews + view)

    def test_verification_and_expiry(self):
        state = online.rollout.State("cluster")
        binding = dict(backend=json.loads(self.sql("postgres", """
            SELECT jsonb_build_object('system',system_identifier::text,'database',oid::bigint)
            FROM pg_control_system(),pg_database WHERE datname=current_database()
        """)))
        plan = dict(requestRef="preg_" + "r"*24, requestVersion=1, registrationSha256="a"*64, postgres=binding,
                    catalog={"data": {"provider.json": "{}"}}, clusterUID="10000000-0000-4000-8000-000000000001",
                    namespaceUID="10000000-0000-4000-8000-000000000002")
        sha = online.rollout.digest(online.rollout.compact(plan))
        pins = ["203.0.113.2/32", "2001:db8::2/128"]
        committed = []

        def observe():
            return json.loads(self.sql("postgres", """
                SELECT to_jsonb(v) FROM control_plane.provider_route_review_status v
                WHERE v.organization_id=1 AND v.ref='preg_'||repeat('r',24)
            """))

        def execute(target, owner, statement):
            self.assertEqual((target, owner), (state, binding))
            result = json.loads(self.pg_tool("psql", *self.connection, "-XAtq", "-v", "ON_ERROR_STOP=1",
                                             "-d", "postgres", "-c", statement))
            if "step" in result:
                committed.append(result["step"])
                if len(committed) == 1:
                    raise TimeoutError
            return result

        self.enterContext(patch.object(online.rollout, "source_identity"))
        self.enterContext(patch.object(online.rollout, "postgres_binding", return_value=binding))
        self.enterContext(patch.object(online.requests, "execute", side_effect=execute))

        def prepare(*args):
            self.assertEqual(observe()["step"], "CHECKING")
            if committed:
                raise online.Rejected("PROVIDER_TLS_PROOF_HANDSHAKE_FAILED")
            return dict(plan=plan, sha=sha, addresses=pins)

        worker = self.enterContext(patch.object(online.review, "prepare", side_effect=prepare))
        self.assertEqual(observe()["step"], "WAITING")
        with self.assertRaises(TimeoutError):
            online.cycle(state, "a"*40, self.root)
        self.assertEqual(online.cycle(state, "a"*40, self.root), {"step": "IDLE"})
        worker.assert_called_once()
        verified = observe()
        self.assertEqual((verified["step"], verified["plan_sha256"], verified["addresses"]),
                         (committed[0], sha, pins))
        self.assertEqual((verified["model_ids"], verified["version"], verified["state"]), (["test"], 1, "SUBMITTED"))
        self.sql("postgres", "UPDATE control_plane.provider_route_reviews SET expires_at=now()-interval '1 second'")
        waiting = observe()
        self.assertEqual((waiting["step"], waiting["addresses"], waiting["plan_sha256"]), ("WAITING", None, None))
        result = online.cycle(state, "a"*40, self.root)
        failed = observe()
        self.assertEqual((failed["step"], failed["reason_code"], failed["version"]), (result["step"], "TLS_FAILED", 1))
        self.assertIsNone(failed["plan_sha256"])
        self.assertEqual(committed, ["VERIFIED", "CHECK_FAILED"])
