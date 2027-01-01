-- name: logical_work_catalog :one
WITH RECURSIVE scoped_runs AS MATERIALIZED (
    SELECT r.id, r.ref, r.project_id, COALESCE(p.ref, '') AS project_ref, r.organization_id,
           r.root_run_id, r.retry_of_run_id, r.session_id, r.workflow_version_id,
           r.initiated_by, r.target_type, r.target_ref, r.title, r.task, r.state, r.source, r.created_at
    FROM control_plane.runs r
    LEFT JOIN control_plane.projects p ON p.id = r.project_id AND p.organization_id = r.organization_id
    WHERE r.organization_id = @organization_id::uuid
      AND (r.project_id IS NULL OR p.lifecycle = 'ACTIVE')
      -- Переписка общей беседы доступна только в самой беседе.
      -- Личная досылка в первый ход раскрыла бы ответ всем участникам.
      AND NOT EXISTS (
          SELECT 1 FROM control_plane.chat_room_dispatches dispatch
          WHERE dispatch.organization_id = r.organization_id AND dispatch.run_id = r.root_run_id
      )
      AND (@project_ref::text = '' OR p.ref = @project_ref)
      AND (@authority_project_id::text = '' OR r.project_id = NULLIF(@authority_project_id, '')::uuid)
), physical_roots AS (
    SELECT * FROM scoped_runs WHERE id = root_run_id
), declared_predecessors AS (
    SELECT next.id AS id, previous.id AS previous_id
    FROM physical_roots next
    JOIN scoped_runs retried ON retried.id = next.retry_of_run_id
    JOIN physical_roots previous ON previous.id = retried.root_run_id
       AND previous.project_id IS NOT DISTINCT FROM next.project_id
       AND (previous.created_at, previous.id) < (next.created_at, next.id)

    UNION

    SELECT next.id, previous.id
    FROM physical_roots next
    JOIN control_plane.run_edges edge ON edge.organization_id = next.organization_id
       AND edge.root_run_id = next.id AND edge.type = 'CONTINUES'
    JOIN control_plane.run_nodes next_node ON next_node.id = edge.target_node_id
       AND next_node.organization_id = next.organization_id
       AND next_node.root_run_id = next.id AND next_node.run_id = next.id
       AND next_node.type = 'ROOT_PROCESS'
    JOIN control_plane.run_nodes prior_node ON prior_node.id = edge.source_node_id
       AND prior_node.organization_id = next.organization_id AND prior_node.type = 'ROOT_PROCESS'
    JOIN physical_roots previous ON previous.id = prior_node.run_id AND previous.id = prior_node.root_run_id
       AND previous.project_id IS NOT DISTINCT FROM next.project_id
       AND (previous.created_at, previous.id) < (next.created_at, next.id)
    WHERE next.retry_of_run_id IS NULL AND EXISTS (
        SELECT 1 FROM scoped_runs member
        WHERE member.root_run_id = previous.id AND member.session_id = next.session_id
          AND member.target_type = next.target_type AND member.target_ref = next.target_ref
          AND member.state IN ('SUCCEEDED', 'FAILED', 'CANCELLED')
    )
), ordered_session_turns AS (
    SELECT member.id AS run_id,
           lag(member.root_run_id) OVER (PARTITION BY turn.session_id ORDER BY turn.turn_number) AS previous_root_id
    FROM scoped_runs member
    JOIN control_plane.sessions session ON session.id = member.session_id
       AND session.organization_id = member.organization_id AND session.project_id IS NOT DISTINCT FROM member.project_id
       AND session.target_type = member.target_type AND session.target_ref = member.target_ref
    JOIN control_plane.session_turns turn ON turn.run_id = member.id AND turn.session_id = session.id
       AND turn.organization_id = member.organization_id
), implicit_predecessors AS MATERIALIZED (
    -- Сначала отбираем пары ходов. Иначе при общем плане PostgreSQL может
    -- проверять отсутствие явной связи для каждой пары физических корней.
    SELECT turn.run_id, turn.previous_root_id
    FROM ordered_session_turns turn
    WHERE turn.previous_root_id <> turn.run_id
      AND NOT EXISTS (SELECT 1 FROM declared_predecessors link WHERE link.id = turn.run_id)
), predecessors AS (
    SELECT id, previous_id FROM declared_predecessors

    UNION

    SELECT next.id, previous.id
    FROM physical_roots next
    JOIN implicit_predecessors turn ON turn.run_id = next.id
    JOIN physical_roots previous ON previous.id = turn.previous_root_id
       AND previous.project_id IS NOT DISTINCT FROM next.project_id
       AND (previous.created_at, previous.id) < (next.created_at, next.id)
    WHERE next.retry_of_run_id IS NULL
), lineage AS (
    SELECT root.id, root.id AS work_id
    FROM physical_roots root
    WHERE NOT EXISTS (SELECT 1 FROM predecessors link WHERE link.id = root.id)

    UNION ALL

    SELECT link.id, parent.work_id
    FROM lineage parent
    JOIN predecessors link ON link.previous_id = parent.id
    WHERE NOT EXISTS (
        SELECT 1 FROM predecessors other WHERE other.id = link.id AND other.previous_id <> link.previous_id
    )
), candidate_runs AS MATERIALIZED (
    -- При открытии чата ограничиваем набор его цепочкой до проверки каждого
    -- участника. Право видеть выбранный запуск и начало работы проверяем ниже.
    SELECT r.* FROM scoped_runs r
    WHERE @work_ref::text = '' OR r.root_run_id IN (
        SELECT member.id FROM lineage member
        JOIN lineage selected ON selected.work_id = member.work_id
        JOIN scoped_runs requested ON requested.root_run_id = selected.id
        WHERE requested.ref = @work_ref
    )
), visible_runs AS MATERIALIZED (
    SELECT r.* FROM candidate_runs r
    WHERE EXISTS (
        SELECT 1 FROM control_plane.catalog_access_targets target
        WHERE target.organization_id = r.organization_id AND target.kind = 'RUN' AND target.id = r.id
          AND control_plane.catalog_resource_visible(r.organization_id, @actor_id::uuid, 'run.view',
              target.kind, target.id, target.project_id, target.owner_id, target.related_ids, transaction_timestamp())
    )
), work_usage AS MATERIALIZED (
    SELECT link.work_id, max(execution.created_at) AS last_used_at,
           array_agg(execution.ref ORDER BY execution.created_at, execution.ref) AS execution_root_refs,
           (array_agg(execution.ref ORDER BY execution.created_at, execution.ref)
               FILTER (WHERE execution.state IN ('WAITING_HUMAN','RUNNING','CANCELLING','QUEUED')))[1] AS earliest_active_root_ref,
           (array_agg(execution.ref ORDER BY execution.created_at DESC, execution.ref DESC))[1] AS latest_run_ref,
           CASE
               WHEN bool_or(execution.state = 'WAITING_HUMAN') THEN 'WAITING_HUMAN'
               WHEN bool_or(execution.state = 'RUNNING') THEN 'RUNNING'
               WHEN bool_or(execution.state = 'CANCELLING') THEN 'CANCELLING'
               WHEN bool_or(execution.state = 'QUEUED') THEN 'QUEUED'
               ELSE (array_agg(execution.state ORDER BY execution.created_at DESC, execution.ref DESC))[1]
           END AS state
    FROM lineage link
    JOIN visible_runs execution ON execution.id = link.id
    GROUP BY link.work_id
), works AS (
    SELECT origin.id, origin.ref, origin.project_ref, origin.title, origin.task, origin.target_type,
           origin.target_ref, origin.source, initiator.display_name AS initiator_name,
           COALESCE(agent.name, workflow.name, origin.target_ref) AS target_name,
           COALESCE(workflow_version.version_number::bigint, agent.version, workflow.version, 1) AS target_version,
           usage.last_used_at, usage.latest_run_ref, usage.execution_root_refs, usage.earliest_active_root_ref, usage.state
    FROM work_usage usage
    JOIN visible_runs origin ON origin.id = usage.work_id
    JOIN control_plane.subjects initiator ON initiator.id = origin.initiated_by
    LEFT JOIN control_plane.agents agent ON agent.organization_id = origin.organization_id
       AND origin.target_type IN ('AGENT', 'SYSTEM_ASSISTANT') AND agent.ref = origin.target_ref
    LEFT JOIN control_plane.workflows workflow ON workflow.organization_id = origin.organization_id
       AND origin.target_type = 'WORKFLOW' AND workflow.ref = origin.target_ref
    LEFT JOIN control_plane.workflow_versions workflow_version ON workflow_version.id = origin.workflow_version_id
       AND workflow_version.organization_id = origin.organization_id AND workflow_version.workflow_id = workflow.id
    WHERE (NOT @mine_only::boolean OR origin.initiated_by = @actor_id::uuid)
      AND (@work_ref::text = '' OR EXISTS (
          SELECT 1 FROM visible_runs selected
          JOIN lineage link ON link.id = selected.root_run_id AND link.work_id = origin.id
          WHERE selected.ref = @work_ref
      ))
      AND (cardinality(@states::text[]) = 0 OR usage.state = ANY(@states::text[]))
), sessions AS (
    SELECT DISTINCT ON (link.work_id, session.ref)
           link.work_id, session.id AS session_id, session.ref AS session_ref, run.ref AS run_ref, run.title AS run_title,
           -- До DISTINCT ON берём начало по всем видимым ходам этой сессии.
           min(run.created_at) OVER (PARTITION BY link.work_id, session.ref) AS first_visible_at,
           COALESCE(actor.name, target_agent.name, run.title) AS title,
           COALESCE(actor.ref, target_agent.ref, '') AS agent_ref, run.state, run.created_at AS last_used_at,
           EXISTS (SELECT 1 FROM control_plane.work_message_pauses pause WHERE pause.session_id=session.id) AS paused
    FROM works
    JOIN lineage link ON link.work_id = works.id
    JOIN visible_runs execution ON execution.id = link.id
    JOIN visible_runs run ON run.root_run_id = execution.id
    JOIN control_plane.sessions session ON session.id = run.session_id
       AND session.organization_id = run.organization_id AND session.project_id IS NOT DISTINCT FROM run.project_id
    LEFT JOIN LATERAL (
        SELECT agent.ref, agent.name
        FROM control_plane.run_nodes node
        JOIN control_plane.session_turns turn ON turn.id = node.turn_id AND turn.session_id = session.id
           AND turn.organization_id = run.organization_id AND turn.run_id = run.id
        JOIN control_plane.agents agent ON agent.id = node.agent_id AND agent.organization_id = run.organization_id
        WHERE node.organization_id = run.organization_id AND node.root_run_id = run.root_run_id
          AND node.run_id = run.id AND node.type = 'AGENT_EXECUTION'
        ORDER BY node.created_at, node.ref
        LIMIT 1
    ) actor ON TRUE
    LEFT JOIN control_plane.agents target_agent ON target_agent.organization_id = run.organization_id
       AND session.target_type IN ('AGENT', 'SYSTEM_ASSISTANT') AND target_agent.ref = session.target_ref
    LEFT JOIN control_plane.workflow_versions pinned ON pinned.id = run.workflow_version_id
       AND pinned.organization_id = run.organization_id AND run.id = run.root_run_id AND session.target_type = 'WORKFLOW'
    WHERE actor.ref IS NOT NULL OR pinned.spec->>'ExecutionMode' IS DISTINCT FROM 'SERVER_DAG_V1'
    ORDER BY link.work_id, session.ref, run.created_at DESC, run.ref DESC
), matching AS (
    SELECT works.*
    FROM works
    WHERE @query::text = ''
       OR strpos(lower(works.title), lower(@query)) > 0
       OR strpos(lower(works.task), lower(@query)) > 0
       OR strpos(lower(works.initiator_name), lower(@query)) > 0
       OR strpos(lower(works.target_name), lower(@query)) > 0
       OR EXISTS (
           SELECT 1 FROM sessions
           WHERE sessions.work_id = works.id
             AND (strpos(lower(sessions.title), lower(@query)) > 0 OR strpos(lower(sessions.run_title), lower(@query)) > 0)
       )
), page AS (
    SELECT * FROM matching
    WHERE @cursor_at::timestamptz IS NULL
       OR (last_used_at, ref) < (@cursor_at::timestamptz, @cursor_ref::text)
    ORDER BY last_used_at DESC, ref DESC
    LIMIT @limit
), page_sessions AS (
    -- Сначала оставляем одну актуальную строку сессии, затем нумеруем в пределах работы.
    -- Порядок выдачи по последней активности остаётся независимым.
    SELECT s.*, row_number() OVER (
        PARTITION BY s.work_id, s.title COLLATE "C" ORDER BY s.first_visible_at, s.session_id
    )::integer AS title_ordinal
    FROM sessions s
    JOIN page ON page.id = s.work_id
), latest_messages AS MATERIALIZED (
    SELECT page.id AS work_id, session.ref AS session_ref, max(event.occurred_at) AS message_at
    FROM page
    JOIN lineage link ON link.work_id = page.id
    JOIN visible_runs execution ON execution.id = link.id
    JOIN control_plane.run_events event ON event.organization_id = execution.organization_id
       AND event.root_run_id = execution.id
       AND event.actor_kind IN ('AGENT', 'SYSTEM_ASSISTANT')
       -- ReportExecutionProgress записывает сообщения отдельными TURN_PROGRESS.
       -- До разбора JSON отсекаем вызовы инструментов и служебные события.
       AND event.type = 'TURN_PROGRESS'
       AND event.message_kind IN ('INTERMEDIATE_MESSAGE', 'FINAL_MESSAGE')
       AND event.safe_delta #>> '{Message,Phase}' IN ('COMMENTARY', 'FINAL')
       AND btrim(event.safe_delta #>> '{Message,Text}') <> ''
    JOIN visible_runs member ON member.root_run_id = execution.id
       AND member.ref = event.safe_delta #>> '{Execution,RunRef}'
    JOIN control_plane.sessions session ON session.id = member.session_id
       AND session.organization_id = member.organization_id AND session.project_id IS NOT DISTINCT FROM member.project_id
       AND session.ref = event.safe_delta #>> '{Execution,SessionRef}'
    GROUP BY page.id, session.ref
)
SELECT (SELECT count(*) FROM matching), COALESCE(
    jsonb_agg(jsonb_build_object(
        'rootRunRef', page.ref, 'latestRunRef', page.latest_run_ref, 'executionRootRefs', page.execution_root_refs,
        'earliestActiveRootRef', COALESCE(page.earliest_active_root_ref, ''),
        'projectRef', page.project_ref, 'title', page.title, 'state', page.state, 'source', page.source,
        'initiatorName', page.initiator_name, 'lastUsedAt', page.last_used_at,
        'target', jsonb_build_object('type', page.target_type, 'ref', page.target_ref,
                                     'name', page.target_name, 'version', page.target_version),
        'sessions', COALESCE((
            SELECT jsonb_agg(jsonb_build_object('sessionRef', session.session_ref, 'runRef', session.run_ref,
                'title', session.title, 'titleOrdinal', session.title_ordinal, 'agentRef', session.agent_ref, 'state', session.state,
                'lastUsedAt', session.last_used_at, 'lastMessageAt', message.message_at,
                'paused', session.paused) ORDER BY session.last_used_at DESC, session.session_ref DESC)
            FROM page_sessions session
            LEFT JOIN latest_messages message ON message.work_id = session.work_id AND message.session_ref = session.session_ref
            WHERE session.work_id = page.id
        ), '[]'::jsonb)
    ) ORDER BY page.last_used_at DESC, page.ref DESC),
    '[]'::jsonb
)
FROM page
