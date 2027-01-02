<script setup lang="ts">
import { computed } from "vue";
import ResultFileCard from "@/features/files/ResultFileCard.vue";
import { stageFile } from "./run-progress";
import type {
  Artifact,
  RunNode,
  WorkflowAttemptResult,
} from "@/shared/api/generated/openapi/types.gen";
import { useProblemMessage } from "@/shared/ui/problem-message";
const problemMessage = useProblemMessage();
const props = defineProps<{
  attempts: WorkflowAttemptResult[];
  sessions?: RunNode[];
  artifacts?: Artifact[];
  projectRef?: string;
}>();
const emit = defineEmits<{ activity: [node: RunNode] }>();
const attemptsWithLinks = computed(() =>
  props.attempts.map((attempt) => {
    const matches =
      props.sessions?.filter(
        (node) =>
          node.runRef === attempt.runRef && node.type === "AGENT_EXECUTION",
      ) ?? [];
    const session = matches.length === 1 ? matches[0] : undefined;
    const results = (
      attempt.accepted ? attempt.results : (attempt.evidence ?? [])
    ).map((result) => ({
      result,
      file: stageFile(result, props.artifacts ?? [], props.projectRef),
    }));
    const needsChanges =
      !attempt.accepted && attempt.reason === "CHANGES_REQUIRED";
    return { attempt, session, results, needsChanges };
  }),
);
</script>

<template>
  <section v-if="attempts.length" class="workflow-attempt-results">
    <h3>{{ $t("workflowResults.attempts") }}</h3>
    <article
      v-for="{ attempt, session, results, needsChanges } in attemptsWithLinks"
      :key="`${attempt.attempt}/${attempt.runRef}`"
    >
      <h4>{{ $t("runs.attempt", { attempt: attempt.attempt }) }}</h4>
      <button
        v-if="session"
        type="button"
        class="button"
        @click="emit('activity', session)"
      >
        {{ $t("runs.activity") }} · {{ session.displayName }}
      </button>
      <p
        v-if="attempt.effectiveState && attempt.effectiveState !== 'CURRENT'"
        class="field-error"
      >
        {{ $t(`workflowResults.freshness.${attempt.effectiveState}`) }}
      </p>
      <strong v-if="needsChanges" class="workflow-attempt-results__changes">
        {{ $t("workflowResults.changesRequired") }}
      </strong>
      <p v-else :class="{ 'field-error': !attempt.accepted }">
        {{
          $t(
            attempt.accepted
              ? attempt.effectiveState && attempt.effectiveState !== "CURRENT"
                ? "workflowResults.historicalAccepted"
                : "workflowResults.accepted"
              : "workflowResults.rejected",
          )
        }}
      </p>
      <p v-if="!attempt.accepted && attempt.evidence?.length">
        {{ $t("workflowResults.negativeEvidence") }}
      </p>
      <ul v-if="results.length">
        <li v-for="{ result, file } in results" :key="result.key">
          {{ $t(`workflowResults.kinds.${result.kind}`) }}
          <strong
            v-if="
              result.verdict === 'PASS' || result.verdict === 'CHANGES_REQUIRED'
            "
          >
            ·
            {{
              $t(
                result.verdict === "PASS"
                  ? "workflowResults.passed"
                  : "workflowResults.changesRequired",
              )
            }}
          </strong>
          <span v-if="result.repository">
            · {{ result.repository
            }}<template v-if="result.number">
              #{{ result.number }}</template
            ></span
          >
          <span v-if="result.kind === 'REPOSITORY_FILE'">
            · <code>{{ result.branch }}:{{ result.fileName }}</code>
          </span>
          <span v-if="result.kind === 'DEPLOYMENT'">
            ·
            {{
              $t(
                result.healthOk === true
                  ? "workflowResults.healthy"
                  : "workflowResults.healthUnverified",
              )
            }}</span
          >
          <div v-if="result.headSha">
            {{ $t("workflowResults.checkedRevision") }}
            <code>{{ result.headSha }}</code>
          </div>
          <div v-if="result.kind === 'DEPLOYMENT' && result.imageDigest">
            {{ $t("workflowResults.releaseVersion") }}
            <code>{{ result.imageDigest }}</code>
          </div>
          <ResultFileCard
            v-if="file"
            :artifact="file"
            :key="file.currentRevisionRef"
          />
          <details>
            <summary>{{ $t("common.advanced") }}</summary>
            <dl>
              <div>
                <dt>{{ $t("workflowResults.resultKey") }}</dt>
                <dd>{{ result.key }}</dd>
              </div>
              <div
                v-for="field in [
                  'digest',
                  'artifactRef',
                  'artifactRevision',
                  'receiptRef',
                  'headReceiptRef',
                  'contentReceiptRef',
                  'fileName',
                  'branch',
                  'headSha',
                  'targetRef',
                  'bundleSha256',
                  'imageDigest',
                ] as const"
                :key="field"
              >
                <template v-if="result[field]"
                  ><dt>{{ field }}</dt>
                  <dd>
                    <code>{{ result[field] }}</code>
                  </dd></template
                >
              </div>
            </dl>
          </details>
        </li>
      </ul>
      <details v-if="attempt.reason && !needsChanges">
        <summary>{{ $t("workflowResults.reason") }}</summary>
        {{
          !attempt.accepted && attempt.reason === "RESULT_INVALID"
            ? $t("workflowResults.responseFormat")
            : problemMessage(
                attempt.reason,
                "decisions.workflowRecovery.unknownReason",
                "decisions.workflowRecovery.reasons",
              )
        }}
      </details>
    </article>
  </section>
</template>

<style scoped>
.workflow-attempt-results {
  display: grid;
  gap: 8px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.workflow-attempt-results :is(h3, h4, p, ul) {
  margin-block: 0;
}
.workflow-attempt-results article {
  display: grid;
  min-width: 0;
  gap: 8px;
  border-top: 1px solid var(--border);
  padding-top: 8px;
}
.workflow-attempt-results article > button {
  justify-self: start;
  max-width: 100%;
  white-space: normal;
  height: auto;
  text-align: start;
}
.workflow-attempt-results__changes {
  display: block;
  color: var(--warning);
}
.workflow-attempt-results code {
  overflow-wrap: anywhere;
}
.workflow-attempt-results dd {
  margin-inline-start: 0;
}
</style>
