"""Настоящий PostgreSQL18: maintenance lock не допускает нового claim и не переживает потерю backend."""
import hashlib
import json
import os
import subprocess
import time
import unittest
from unittest.mock import patch
from deployment_profile import Rejected
from provider_sandbox_transition import preparation_sql, verify_preparations
from provider_sandbox_transition import Fence, POSTGRES_IDENTITY_SQL, retained_lease_sql, require_closed_retained_leases

IMAGE='docker.io/library/postgres:18.3-alpine3.23@sha256:54451ecb8ab38c24c3ec123f2fd501303a3a1856a5c66e98cecf2460d5e1e9d7'


class Native(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.name='kodex-provider-profile-pg-'+str(os.getpid())
        created=subprocess.run(['docker','run','-d','--name',cls.name,'--label','kodex.test=provider-sandbox-fence','--network','none','--memory','256m',
            '--tmpfs','/var/lib/postgresql:rw,nosuid,nodev,size=192m','-e','POSTGRES_HOST_AUTH_METHOD=trust',IMAGE],capture_output=True,timeout=30)
        if created.returncode:raise RuntimeError('disposable native PostgreSQL startup failed')
        cls.addClassCleanup(lambda:subprocess.run(['docker','rm','-f',cls.name],capture_output=True,timeout=20))
        cls.command=['docker','exec','-i',cls.name,'psql','-XqAt','-U','postgres','-d','postgres','-v','ON_ERROR_STOP=1']
        deadline=time.monotonic()+30
        while time.monotonic()<deadline:
            # Временный initdb server слушает только Unix socket; ждём основной TCP listener.
            ready=subprocess.run(['docker','exec',cls.name,'pg_isready','-h','127.0.0.1','-U','postgres'],capture_output=True,timeout=5)
            if ready.returncode==0:break
            time.sleep(.2)
        else:raise RuntimeError('native PostgreSQL readiness timeout')
        cls.sql('CREATE SCHEMA control_plane; CREATE TABLE control_plane.runs(state text,id integer);'
                'CREATE TABLE control_plane.installation_maintenance(singleton boolean, enabled boolean);'
                'INSERT INTO control_plane.installation_maintenance VALUES (true,false);'
                'CREATE TABLE control_plane.run_nodes(state text,id integer, run_id integer);'
                'CREATE TABLE control_plane.runtime_leases(state text,ref text,run_id integer,node_id integer);'
                'CREATE TABLE control_plane.session_workspace_volume_attempts(grant_state text);'
                'CREATE TABLE control_plane.runtime_image_preparations(ref text,attempt integer,state text,'
                'workload_instance text,fence_sha256 text,claim_expires_at timestamptz,work jsonb,observed jsonb);')

    @classmethod
    def sql(cls,value,check=True):
        result=subprocess.run(cls.command,input=value.encode(),capture_output=True,timeout=10)
        if check and result.returncode:raise RuntimeError('native PostgreSQL fixture statement failed')
        return result

    def setUp(self):
        self.sql('TRUNCATE control_plane.runs, control_plane.run_nodes, control_plane.runtime_leases, control_plane.session_workspace_volume_attempts, control_plane.runtime_image_preparations;')

    def test_preparation_handoff_must_match_owner_and_remain_locked(self):
        ref, digest, image = 'rip_synthetic', '1'*64, 'local/runner@sha256:'+'2'*64
        name = 'runtime-image-preparation-'+hashlib.sha256(ref.encode()).hexdigest()[:16]+'-1'
        pinned = {'reference':image,'digest':image.split('@')[1]}
        work = dict(task_ref=ref,task_attempt=1,input_digest=digest,role_image=pinned,relay_image=pinned,deadline_unix=800)
        observed = dict(work,pod_uid='uid',node_uid='node',node_name='local',observed_at_unix=700)
        entries = {digest:['uid','local','node',name,'800',hashlib.sha256(image.encode()).hexdigest(),hashlib.sha256(image.encode()).hexdigest()]}
        table = 'control_plane.runtime_image_preparations'
        self.sql(f"""INSERT INTO {table} VALUES ('{ref}',1,'HANDOFF','','',NULL,
            '{json.dumps(work)}','{json.dumps(observed)}');""")
        with Fence(self.command,reconcile=True) as fence:
            fence.verify_preparations(entries)
            blocked=self.sql(f"SET lock_timeout='100ms'; UPDATE {table} SET state='OPEN';",check=False)
            self.assertNotEqual(blocked.returncode,0)
        query = preparation_sql(entries)
        for change in ("state='OPEN'", "attempt=2", "workload_instance='active'", "claim_expires_at=now()",
                       "fence_sha256='other'", "observed=observed-'pod_uid'", "observed=observed-'task_ref'",
                       "observed=observed-'role_image'", "observed=observed-'input_digest'", "observed=observed-'node_uid'"):
            with self.subTest(change=change),self.assertRaises(Rejected):
                verify_preparations(entries,self.sql(f"BEGIN; UPDATE {table} SET {change}; {query} ROLLBACK;").stdout)

    def test_native_backend_identity_keeps_database_numeric_and_system_exact(self):
        backend=json.loads(self.sql(POSTGRES_IDENTITY_SQL).stdout)
        self.assertEqual(set(backend),{'system','database'})
        self.assertIs(type(backend['system']),str)
        self.assertRegex(backend['system'],r'^[1-9][0-9]{0,19}$')
        self.assertIs(type(backend['database']),int)
        self.assertGreater(backend['database'],0)
        with Fence(self.command,reconcile=True) as fence:
            with fence.io_lock:
                fence.send(POSTGRES_IDENTITY_SQL)
                self.assertEqual(json.loads(fence.line()),backend)

    def test_reconciliation_rejects_existing_volume_grant_and_blocks_new_grants(self):
        self.sql("INSERT INTO control_plane.session_workspace_volume_attempts VALUES ('ACTIVE');")
        with self.assertRaises(Rejected):
            with Fence(self.command,reconcile=True):self.fail('active volume grant admitted')
        self.sql("UPDATE control_plane.session_workspace_volume_attempts SET grant_state='CLOSED';")
        with Fence(self.command,reconcile=True)as fence:
            blocked=self.sql("SET lock_timeout='100ms'; INSERT INTO control_plane.session_workspace_volume_attempts VALUES ('ACTIVE');",check=False)
            self.assertNotEqual(blocked.returncode,0);fence.ping()

    def test_retained_attempt_requires_exact_closed_owner_lineage_and_lease(self):
        ref='lea_'+'a'*24
        self.sql("INSERT INTO control_plane.runs VALUES ('FAILED',1);"
                 "INSERT INTO control_plane.run_nodes VALUES ('FAILED',2,1);"
                 "INSERT INTO control_plane.runtime_leases VALUES ('COMPLETED','"+ref+"',1,2);")
        query=retained_lease_sql([ref])
        require_closed_retained_leases([ref],self.sql(query).stdout)
        with Fence(self.command,reconcile=True) as fence:
            fence.verify_retained_leases([ref])
            with self.assertRaisesRegex(Rejected,'RETAINED_RUNTIME_OWNER_STATE_REQUIRED'):
                fence.verify_retained_leases(['lea_'+'b'*24])
        for changed,restored in (
            ("UPDATE control_plane.runs SET state='WAITING_HUMAN'","UPDATE control_plane.runs SET state='FAILED'"),
            ("UPDATE control_plane.run_nodes SET run_id=99","UPDATE control_plane.run_nodes SET run_id=1"),
            ("UPDATE control_plane.runtime_leases SET state='CLAIMED'","UPDATE control_plane.runtime_leases SET state='COMPLETED'"),
            ("INSERT INTO control_plane.session_workspace_volume_attempts VALUES ('ACTIVE')",
             "DELETE FROM control_plane.session_workspace_volume_attempts"),
        ):
            with self.subTest(changed=changed):
                self.sql(changed+';')
                with self.assertRaises(Rejected):
                    require_closed_retained_leases([ref],self.sql(query).stdout)
                self.sql(restored+';')

    def test_online_append_serializes_operators_without_blocking_active_runs(self):
        from provider_catalog_online import PublicationFence
        self.sql("INSERT INTO control_plane.runs VALUES ('RUNNING',1);")
        with PublicationFence(self.command) as fence:
            with self.assertRaises(Rejected):
                with Fence(self.command):self.fail('maintenance entered online publication')
            with self.assertRaises(Rejected):
                with PublicationFence(self.command):self.fail('second publisher entered')
            self.sql("SET lock_timeout='150ms'; INSERT INTO control_plane.runtime_leases VALUES ('CLAIMED');"
                     "INSERT INTO control_plane.runs VALUES ('QUEUED',2);"
                     "UPDATE control_plane.runs SET state='COMPLETED' WHERE id=1;")
            self.assertEqual(self.sql("SELECT state FROM control_plane.runs ORDER BY id;").stdout.splitlines(),
                             [b'COMPLETED',b'QUEUED'])
            fence.before_write()
        try:
            self.sql('UPDATE control_plane.installation_maintenance SET enabled=true;')
            with self.assertRaises(Rejected):
                with PublicationFence(self.command):self.fail('publication entered maintenance')
        finally:
            self.sql('UPDATE control_plane.installation_maintenance SET enabled=false;')

    def test_online_progress_uses_only_the_claimed_organization_and_current_witness(self):
        """Старый операторский план и чужое свидетельство не становятся целью автоматической записи."""
        import provider_catalog_online as online

        binding = {'backend': json.loads(self.sql(POSTGRES_IDENTITY_SQL).stdout)}
        ref = 'preg_' + 'r' * 24
        sha = 'a' * 64
        plan = dict(requestRef=ref, postgres=binding)
        request = dict(version=3)
        self.sql(f"""
          CREATE TABLE control_plane.owner_claim_contracts (organization_id int, stable_key text, state text);
          INSERT INTO control_plane.owner_claim_contracts VALUES (1,'installation-owner','CLAIMED');
          CREATE TABLE control_plane.model_provider_route_registrations (
            id int PRIMARY KEY, ref text, version bigint, organization_id int, decided_by int, state text,
            updated_at timestamptz, registration_sha256 text, plan_sha256 text, catalog_sha256 text,
            cluster_uid uuid, namespace_uid uuid);
          INSERT INTO control_plane.model_provider_route_registrations
            SELECT n, CASE WHEN n=1 THEN '{ref}' ELSE 'preg_' || repeat(n::text,24) END, 3,
              CASE WHEN n=3 THEN 2 ELSE 1 END, CASE WHEN n<>2 THEN 1 END,
              'APPLYING', now()-n*interval '1 hour', repeat('b',64), '{sha}', repeat('c',64),
              gen_random_uuid(), gen_random_uuid()
            FROM generate_series(1,3) n;
          CREATE TABLE control_plane.provider_route_reviews AS
            SELECT id AS request_id, registration_sha256, plan_sha256, catalog_sha256, cluster_uid, namespace_uid,
              now()+interval '1 hour' AS expires_at, 'CATALOG'::text AS step, ''::text AS problem
            FROM control_plane.model_provider_route_registrations;
        """)
        with patch.object(online.requests, 'postgres_binding', return_value=binding), \
             patch.object(online.requests, 'postgres_command', return_value=self.command):
            self.assertEqual(online.next_publication(None, binding), dict(ref=ref, sha=sha, expired=False))
            online.progress(None, plan, sha, request, 'VERIFYING', 'TLS_FAILED')
            with self.assertRaisesRegex(Rejected, 'STEP_DRIFT'):
                online.progress(None, plan, sha, dict(version=2), 'VERIFYING')
            self.sql("UPDATE control_plane.owner_claim_contracts SET state='REVOKED';")
            self.assertFalse(online.next_publication(None, binding))
            with self.assertRaisesRegex(Rejected, 'STEP_DRIFT'):
                online.progress(None, plan, sha, request, 'VERIFYING')
            self.sql("UPDATE control_plane.owner_claim_contracts SET state='CLAIMED';"
                     "UPDATE control_plane.provider_route_reviews SET namespace_uid=gen_random_uuid() WHERE request_id=1;")
            self.assertFalse(online.next_publication(None, binding))
            with self.assertRaisesRegex(Rejected, 'STEP_DRIFT'):
                online.progress(None, plan, sha, request, 'VERIFYING')
            rows = self.sql("SELECT step,problem FROM control_plane.provider_route_reviews ORDER BY request_id;")
            self.assertEqual(rows.stdout.splitlines(), [b'VERIFYING|TLS_FAILED', b'CATALOG|', b'CATALOG|'])

    def test_share_fence_blocks_insert_until_rollback_and_serializes_operators(self):
        with Fence(self.command)as fence:
            fence.ping()
            with self.assertRaises(Rejected):
                with Fence(self.command):self.fail('second maintenance writer entered')
            blocked=self.sql("SET lock_timeout='100ms'; INSERT INTO control_plane.runtime_leases VALUES ('CLAIMED');",check=False)
            self.assertNotEqual(blocked.returncode,0)
            self.assertEqual(self.sql('SELECT count(*) FROM control_plane.runtime_leases;').stdout.strip(),b'0')
            fence.ping()
        self.sql("INSERT INTO control_plane.runtime_leases VALUES ('CLAIMED');")
        self.assertEqual(self.sql('SELECT count(*) FROM control_plane.runtime_leases;').stdout.strip(),b'1')

    def test_only_terminal_execution_graph_admits_profile_change(self):
        for reconcile in (False, True):
            for table, states in (
                ('runs', ('WAITING_HUMAN', 'QUEUED', 'RUNNING', 'CANCELLING')),
                ('run_nodes', ('PLANNED', 'QUEUED', 'RUNNING', 'WAITING')),
                ('runtime_leases', ('CLAIMED',)),
            ):
                for state in (*states, 'UNKNOWN', None):
                    with self.subTest(reconcile=reconcile, table=table, state=state):
                        value = 'NULL' if state is None else f"'{state}'"
                        self.sql(f"TRUNCATE control_plane.{table}; INSERT INTO control_plane.{table}(state) VALUES ({value});")
                        with self.assertRaisesRegex(Rejected, 'ACTIVE_RUNTIME_REJECTED'):
                            with Fence(self.command, reconcile=reconcile):
                                self.fail('active fixture admitted')
                self.sql(f"TRUNCATE control_plane.{table};")
            self.sql("""INSERT INTO control_plane.runs(state) VALUES ('SUCCEEDED'), ('FAILED'), ('CANCELLED');
                INSERT INTO control_plane.run_nodes(state) VALUES ('SUCCEEDED'), ('FAILED'), ('CANCELLED'), ('SKIPPED');
                INSERT INTO control_plane.runtime_leases(state) VALUES ('COMPLETED'), ('CANCELLED'), ('EXPIRED');""")
            with Fence(self.command, reconcile=reconcile) as fence:
                fence.ping()

    def test_idle_session_is_renewed_and_hard_budget_does_not_start_new_write(self):
        with patch.object(Fence,'HEARTBEAT_SECONDS',.02),Fence(self.command)as fence:
            with fence.io_lock:fence.send("SET LOCAL idle_in_transaction_session_timeout='150ms';\n")
            time.sleep(.35)
            fence.ping()
            fence.before_write()
            with fence.io_lock:fence.deadline=time.monotonic()+.05
            with self.assertRaises(Rejected):fence.before_write()
            time.sleep(.1)
            with self.assertRaises(Rejected):fence.ping()

    def test_backend_loss_closes_gate_and_releases_table_locks(self):
        with Fence(self.command)as fence:
            self.sql('SELECT pg_terminate_backend('+str(fence.pid)+');')
            with self.assertRaises(Rejected):fence.ping()
        self.sql("INSERT INTO control_plane.runtime_leases VALUES ('CLAIMED');")


if __name__=='__main__':unittest.main()
