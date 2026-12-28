"""Сверка состояния маршрута в PostgreSQL 18 со списком заявок и диалогом решения в Control Center."""

import json
import os
from pathlib import Path
import shutil
import tempfile
import unittest
from unittest.mock import patch

import provider_catalog_online as online
from test_portable_archive_equivalence import LocalDatabase
from test_portable_observations_equivalence import ObservationSandbox
import test_portable_release_web_equivalence as web


# В изоляцию попадают только поля видимой проекции временной заявки.
# Транспорт HTTP имитируется. Проверку формата и обе панели выполняет Control Center.
COMPONENT_TEST = "e2e/registration-review.test.ts"
RENDER = r"""
import { readFileSync } from 'node:fs';
import { renderToString } from '@vue/server-renderer';
import { createSSRApp, h } from 'vue';
import { createI18n } from 'vue-i18n';
import { expect, it, vi } from 'vitest';
import Panel from '@/features/providers/ProviderRouteRegistrationsPanel.vue';
import Decision from '@/features/providers/ProviderRouteDecisionDialog.vue';
import { decodeProviderRouteRegistration } from '@/features/providers/route-registration';
import { routeReviewMessages } from '@/features/providers/route-review-messages';

it('Показывает только действующее решение о доступе к адресам', async () => {
  const values = JSON.parse(readFileSync('/tmp/registrations.json', 'utf8'));
  const ru = routeReviewMessages.ru;
  async function render(component, props) {
    const app = createSSRApp({ render: () => h(component, props) });
    app.use(createI18n({ legacy: false, locale: 'ru', missingWarn: false,
      messages: { ru: { routeReview: ru } } }));
    return await renderToString(app);
  }
  expect(values.map(value => value.review.step)).toEqual([
    'WAITING', 'CHECKING', 'VERIFIED', 'WAITING', 'CHECKING', 'CHECK_FAILED',
  ]);
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
  try {
    for (const value of values) {
      const item = decodeProviderRouteRegistration(value);
      const review = item.review!;
      const ready = review.step === 'VERIFIED';
      const props = { loading: false, items: [item] };
      const owner = await render(Panel, { ...props, canDecide: true });
      const reader = await render(Panel, { ...props, canDecide: false });
      for (const html of [owner, reader]) {
        expect(html).toContain(item.providerId);
        expect(html).toContain(item.ref);
        expect(html).toContain(ru.steps[review.step]);
        expect(html.includes(ru.reasons.TLS_FAILED)).toBe(review.step === 'CHECK_FAILED');
      }
      expect(reader).not.toContain(ru.decline);
      expect(reader).not.toContain(ru.approve);
      expect(owner).toContain(ru.decline);
      expect(owner.includes(ru.approve)).toBe(ready);
      const dialog = await render(Decision, { item, decline: false, loading: false });
      expect(dialog).toContain(ru.steps[review.step]);
      expect(dialog).toContain(review.baseUrl);
      expect(dialog).toContain(review.protocol);
      expect(dialog).toContain(review.modelIds.join(', '));
      expect(dialog.includes(ru.confirm)).toBe(ready);
      expect(dialog.includes('type="checkbox"')).toBe(ready);
      expect(dialog.includes(ru.network)).toBe(ready);
      expect(dialog.includes(ru.reasons.TLS_FAILED)).toBe(review.step === 'CHECK_FAILED');
      expect(dialog).toMatch(/<button[^>]*disabled[^>]*>\s*Одобрить\s*<\/button>/);
      if (ready) {
        expect(dialog).toContain(review.addresses!.join(', '));
        expect(review.planSha256).toBe(value.review.planSha256);
        // Проверяем локальное истечение уже открытого подтверждения до обновления списка.
        const stale = decodeProviderRouteRegistration({ ...value, review: { ...review, expiresAt: "2000-01-01T00:00:00Z" } });
        const expired = await render(Decision, { item: stale, decline: false, loading: false });
        expect(expired).toContain(ru.expired);
        expect(expired).not.toContain(ru.confirm);
        expect(expired).not.toContain('type="checkbox"');
        expect(() => decodeProviderRouteRegistration({ ...value, review: { ...review, planSha256: undefined } })).toThrow();
      } else {
        expect(review.planSha256).toBeUndefined();
        expect(review.addresses).toBeUndefined();
        for (const address of values[2].review.addresses) expect(dialog).not.toContain(address);
      }
    }
  } finally {
    vi.clearAllTimers();
    vi.useRealTimers();
  }
});
"""


def response(row):
    """Форма HTTP-ответа повторяет поля providerRouteRegistrationView без исполнения шлюза."""
    review = dict(step=row["step"], protocol=row["protocol"], modelIds=row["model_ids"], baseUrl=row["base_url"])
    for column, key in (("addresses", "addresses"), ("plan_sha256", "planSha256"), ("expires_at", "expiresAt"),
                        ("reason_code", "reasonCode")):
        if row[column] not in (None, ""):
            review[key] = row[column]
    return dict(ref=row["ref"], version=row["version"], providerId=row["provider_id"],
                definitionKey="opencode-" + row["provider_id"], registrationSha256=row["registration_sha256"],
                submittedAt=row["submitted_at"], updatedAt=row["updated_at"], state=row["state"], review=review)


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class Registration(LocalDatabase, ObservationSandbox, unittest.TestCase):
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
        rows = []

        def observe():
            row = json.loads(self.sql("postgres", """
                SELECT to_jsonb(v) FROM control_plane.provider_route_review_status v
                WHERE v.organization_id=1 AND v.ref='preg_'||repeat('r',24)
            """))
            rows.append(response(row))
            return row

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
        source = self.root / "registration-review.test.ts"
        source.write_text(RENDER)
        data = self.root / "registrations.json"
        data.write_text(json.dumps(rows))
        mounts = [*web.app_mounts(self.root), "--ro-bind", source, web.APP / COMPONENT_TEST,
                  "--ro-bind", data, "/tmp/registrations.json"]
        self.sandbox(__file__, "view", "#!/bin/sh\nexit 1\n", mounts)


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not Path("/tmp/registrations.json").is_file():
        raise SystemExit("Isolated fixture required")
    case = Registration()
    tests = web.run_suite(case, COMPONENT_TEST)
    case.assertEqual([test["status"] for test in tests], ["passed"])
    print("PASS")
