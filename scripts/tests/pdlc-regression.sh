#!/usr/bin/env bash
set -euo pipefail

# Оснастка #2260. Внешние системы и пользовательские DSN не используются.
# Выводим имена тестов и итоги, оставляя необработанные ответы в закрытой временной копии.
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.."
profile=${1:-all}
case "$profile" in
  adapters|owner|release|all) ;;
  *) printf 'Usage: %s [adapters|owner|release|all]\n' "$0" >&2; exit 2 ;;
esac
export GOWORK=off GOMAXPROCS=2
umask 077
log=$(mktemp "${TMPDIR:-/tmp}/kodex-pdlc.XXXXXXXX")
cleanup() {
  if (( $? == 0 )); then
    rm -f -- "$log"
  else
    printf 'Private diagnostic log retained at %s\n' "$log" >&2
  fi
}
trap cleanup EXIT
source_sha=$(git rev-parse HEAD)
printf 'PDLC source=%s profile=%s\n' "$source_sha" "$profile"
if [[ -n $(git status --porcelain) ]]; then
  printf 'Working tree has local changes. Diagnostic run only.\n' >&2
fi

# Отсутствие результата при неверном фильтре и любой пропуск считаются ошибкой.
check_result() {
  local required
  grep -E '^--- (PASS|FAIL|SKIP):' "$log" || true
  if grep -Eq '^[[:space:]]*--- (FAIL|SKIP):' "$log"; then
    printf 'PDLC run has failures or skipped tests\n' >&2
    return 1
  fi
  for required in "$@"; do
    if ! awk -v expected="$required" '$1=="---" && $2=="PASS:" && $3==expected {seen=1} END{exit !seen}' "$log"; then
      printf 'Missing test result: %s\n' "$required" >&2
      return 1
    fi
  done
}

run_checked() {
  if ! "$@" >"$log" 2>&1; then
    grep -E '^[[:space:]]*--- FAIL:|^FAIL[[:space:]]|^# github.com/codex-k8s/kodex/' "$log" >&2 || true
    printf 'PDLC command failed. Repeat the selected test directly for diagnostics.\n' >&2
    return 1
  fi
}

if [[ "$profile" == adapters || "$profile" == all ]]; then
  (
    cd services/external/integration-gateway
    run_checked go test -v -count=1 -p 2 -race -timeout=18m \
      -run '^Test(GitHub|GitLab|Sentry|Jira|Confluence|Atlassian|SharedGitHub|InvocationSelectedApprovalPolicyIsClosedBeforeEffects|ScopeDeniedBeforeCredentialRead)' ./internal/integration
    check_result TestGitHubPDLC TestGitHubPDLCUnprovenResult TestJiraDescriptionUpdate \
      TestJiraDescriptionUpdate/{success,denied,stale,lost,partial-page,wrong-from,wrong-to} \
      TestGitLabReadOnlyCreateRecovery/gitlab.{issue,merge_request}.create/scoped/{allow,reassigned_project} \
      TestSentryClosedConsumer TestSentryOrganizationMutationNeverReplays \
      TestAtlassianProviderContractsMatchDefinitions TestConfluencePersonalPageUpdatePermission
    run_checked go test -v -count=1 -p 2 -race -timeout=3m \
      -run '^Test(EveryAdvertisedOperation|SSHComposeTypedCatalog)$/^(jira[.]issue[.]read|confluence[.]page[.]read|gitlab[.]issue[.]read|ssh[.]compose[.].*)$' ./internal/integration
    check_result TestEveryAdvertisedOperation/{jira.issue.read,confluence.page.read,gitlab.issue.read} \
      TestSSHComposeTypedCatalog/ssh.compose.{inspect,deploy,status}
    run_checked go test -v -count=1 -p 2 -race -timeout=3m \
      -run '^TestSSHComposeReleaseRequiresCompletePinnedSource$' ./internal/integration
    check_result TestSSHComposeReleaseRequiresCompletePinnedSource/{valid,limit-256,overflow-257,mutable-image}
  )
fi

if [[ "$profile" == owner || "$profile" == all ]]; then
  owner_tests=(TestJiraDescriptionComponent TestIntegrationAutonomousGitHubInvocationComponent
    TestWorkflowLaunchComponent TestWorkflowReviewQAEvidenceComponent
    TestWorkflowPDLCFileBusinessRetryComponent TestWorkflowGateDecisionsComponent
    TestWorkflowEffectRejoinComponent TestWorkflowPDLCFileIntentOwnerComponent
    TestWorkflowPDLCFileResultOwnerComponent TestWorkflowMergeRequiresExactAcceptedSubject)
  owner_pattern=$(IFS='|'; printf '^(%s)$' "${owner_tests[*]}")
  run_checked scripts/tests/control-plane-postgres-test.sh "$owner_pattern"
  check_result "${owner_tests[@]}" TestWorkflowReviewQAEvidenceComponent/qa-issue-retention-unknown-expiry
fi

if [[ "$profile" == release || "$profile" == all ]]; then
  (
    cd services/external/integration-gateway
    run_checked go test -v -count=1 -p 2 -race -timeout=3m \
      -run '^Test(SSHComposeCompletion|SSHSourceReadsRequireFreshOwnerAdmission)$' ./internal/app
    check_result TestSSHComposeCompletion/{deploy-success,recover-wrong-generation,recover-success} \
      TestSSHSourceReadsRequireFreshOwnerAdmission/ssh.compose.{inspect,deploy}
  )
  run_checked scripts/tests/control-plane-postgres-test.sh '^TestSSHComposeWorkflowComponent$'
  check_result TestSSHComposeWorkflowComponent/{accepted-deployment,origin-first,origin-source-revoked,known-success-rejoin,unknown-readonly,source-acl-revoked}
fi
if [[ $(git rev-parse HEAD) != "$source_sha" || -n $(git status --porcelain) ]]; then
  printf 'Working tree changed or was dirty. Diagnostic run only.\n' >&2
fi
printf 'PDLC %s checks completed\n' "$profile"
