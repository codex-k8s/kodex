#!/bin/sh
set -eu
umask 077

admission_phase=${1:-}
CLAIM_RETRY_ATTEMPT_LIMIT=120
CLAIM_RETRY_DELAY_SECONDS=5
CLAIM_RETRY_DIAGNOSTIC_INTERVAL=12
CLAIM_RETRY_DIAGNOSTIC_MAX_BYTES=160
CLAIM_RETRY_DIAGNOSTIC_PREFIX='image admission bridge claim retry'
CLAIM_RETRY_STORAGE_FAILURE='claim retry diagnostic storage is unavailable'

fail() {
  echo "image admission failed: $1" >&2
  if [ "$admission_phase" = claim ] && [ -f /work/owner-claim.json ]; then
    # Claim identity уже имеет exact owner proof; сбой восстановления прежнего
    # evidence закрывает свежую lease, но не запускает scan без claim marker.
    record_owner_failure "$(classify_owner_failure "$1")" || true
    exit 1
  fi
  if [ "$admission_phase" = admit ]; then
    failure_code=$(classify_owner_failure "$1")
    if record_owner_failure "$failure_code"; then
      exit 0
    fi
  fi
  exit 1
}

classify_owner_failure() {
  case "$1" in
    'admission evidence entry exceeds bound') printf '%s\n' ADMISSION_EVIDENCE_ENTRY_EXCEEDS_BOUND ;;
    'admission evidence exceeds bound'|'logical admission evidence exceeds bound')
      printf '%s\n' ADMISSION_EVIDENCE_EXCEEDS_BOUND ;;
    *) printf '%s\n' ADMISSION_WORKER_FAILED ;;
  esac
}

read_owner_failure_code() {
  failure_path=/work/owner-failure-code
  [ -f "$failure_path" ] && [ ! -L "$failure_path" ] &&
    [ "$(stat -c '%u' "$failure_path")" = "$(id -u)" ] &&
    [ "$(stat -c '%a' "$failure_path")" = 600 ] || return 1
  failure_bytes=$(wc -c <"$failure_path" | tr -d ' ')
  [ "$failure_bytes" -gt 0 ] && [ "$failure_bytes" -le 64 ] || return 1
  failure_saved_code=$(cat "$failure_path")
  case "$failure_saved_code" in
    ADMISSION_EVIDENCE_ENTRY_EXCEEDS_BOUND|ADMISSION_EVIDENCE_EXCEEDS_BOUND|ADMISSION_WORKER_FAILED) ;;
    *) return 1 ;;
  esac
  [ "$failure_bytes" -eq $((${#failure_saved_code} + 1)) ] || return 1
  printf '%s\n' "$failure_saved_code" | cmp -s - "$failure_path" || return 1
  printf '%s\n' "$failure_saved_code"
}

persist_owner_failure_code() {
  case "$1" in
    ADMISSION_EVIDENCE_ENTRY_EXCEEDS_BOUND|ADMISSION_EVIDENCE_EXCEEDS_BOUND|ADMISSION_WORKER_FAILED) ;;
    *) return 1 ;;
  esac
  failure_path=/work/owner-failure-code
  if [ -e "$failure_path" ] || [ -L "$failure_path" ]; then
    read_owner_failure_code
    return $?
  fi
  failure_temporary="$failure_path.next.$$"
  (umask 077; set -C; printf '%s\n' "$1" >"$failure_temporary") || return 1
  # Первый intent публикуется атомарно и никогда не перезаписывает победителя.
  ln "$failure_temporary" "$failure_path" 2>/dev/null || true
  rm -f "$failure_temporary"
  read_owner_failure_code
}

record_owner_failure() {
  [ -f /work/owner-claim.json ] && [ ! -L /work/owner-claim.json ] || return 1
  failure_state_bytes=$(wc -c </work/owner-claim.json | tr -d ' ')
  [ "$failure_state_bytes" -gt 0 ] && [ "$failure_state_bytes" -le 1048576 ] || return 1
  failure_code=$(persist_owner_failure_code "$1") || return 1
  # Bridge проверяет immutable owner tuple и свежую authority; expired claim
  # закрывается отдельным fresh Expire RPC, а не повторным использованием grant.
  # Bridge печатает только закрытый gRPC code, без remote error или claim.
  # Сбой callback должен оставаться наблюдаемым, пока durable receipt не получен.
  IMAGE_OWNER_ADMISSION_FAILURE_CODE="$failure_code" image-admission-bridge fail || return 1
  [ ! -L /work/admission.failed ] &&
    { [ ! -e /work/admission.failed ] || [ -f /work/admission.failed ]; } || return 1
  write_marker admission.failed
}

wait_for_file() {
  file=$1
  remaining=120
  while [ ! -f "/work/$file" ] && [ "$remaining" -gt 0 ]; do
    sleep 10
    remaining=$((remaining - 1))
  done
  [ -f "/work/$file" ] || fail "predecessor evidence timeout"
}

write_marker() {
  printf '%s\n' "$ADMISSION_RUN_ID" >"/work/$1"
}

wait_for_marker() {
  wait_for_file "$1"
  [ "$(cat "/work/$1")" = "$ADMISSION_RUN_ID" ] || fail "stale predecessor evidence"
}

# Нормализуем полный новый документ до вычисления дайджеста и подписи.
# Durable evidence при восстановлении остаётся побайтно неизменным.
compact_evidence_json() {
  compaction_input=$1
  if ! jq -eScs '
    if length == 1 and (.[0] | type) == "object" then .[0]
    else error("evidence must be a single JSON object") end
  ' "$compaction_input" >"$compaction_input.compact" 2>/dev/null; then
    rm -f "$compaction_input.compact"
    fail "evidence JSON compaction failed"
  fi
  mv "$compaction_input.compact" "$compaction_input" || fail "evidence JSON compaction failed"
}

# Проекция только подтверждённого durable evidence после успешной записи владельца.
emit_admission_diagnostic() {
  image-vulnerability-report-validator report </work/evidence.readback/vulnerability-report.json ||
    return 1
  jq -cen --arg run "$ADMISSION_RUN_ID" \
    --slurpfile claim /work/owner-claim.json \
    --slurpfile receipt /work/evidence.readback/admission.receipt.json \
    --slurpfile report /work/evidence.readback/vulnerability-report.json '
    $receipt[0] as $r | $report[0] as $v | $claim[0] as $c |
    if $c.artifactId == $r.artifactId and $c.manifestDigest == $r.imageDigest and
       $c.admissionAttemptRef == $r.admissionAttemptRef and
       $c.admissionAttempt == $r.admissionAttempt and
       $v.artifactRef == $r.artifactId and $v.reportSHA256 == $r.vulnerabilityEvidenceSHA256
       then . else error("diagnostic identity is invalid") end |
    {event:"IMAGE_ADMISSION_DIAGNOSTIC",version:2,admissionRunId:$run,
      artifactRef:$r.artifactId,imageDigest:$r.imageDigest,verdict:$r.verdict,
      vulnerabilityEvidenceSha256:$r.vulnerabilityEvidenceSHA256,
      recipeRef:$c.recipeId,recipeGeneration:$c.recipeGeneration,buildRef:$c.buildId,
      admissionAttemptRef:$c.admissionAttemptRef,admissionAttempt:$c.admissionAttempt,
      matchCount:$v.matchCount,uniqueAdvisoryCount:$v.uniqueAdvisoryCount,
      blockingMatchCount:$v.blockingMatchCount,
      unresolvedNoFixMatchCount:$v.unresolvedNoFixMatchCount,
      suppressedMatchCount:$v.suppressedMatchCount,
      reason:(if $r.riskAcceptanceSHA256 != "" then "RISK_ACCEPTED"
              elif $r.verdict == "ACCEPTED" then "ACCEPTED" else "VULNERABILITY" end)}'
}

require_policy() {
  echo "$POLICY_REVISION" | grep -Eq '^[1-9][0-9]*$' || fail "invalid policy revision"
  echo "$POLICY_SHA256" | grep -Eq '^[a-f0-9]{64}$' || fail "invalid policy digest"
  echo "$ADMISSION_RUN_ID" | grep -Eq '^v[0-9]{14}-[a-f0-9]{40}$' || fail "invalid admission run ID"
  echo "$ADMISSION_TOOLS_IMAGE" | grep -Eq '^[a-z0-9][a-z0-9./:_-]*@sha256:[a-f0-9]{64}$' ||
    fail "admission tools image is not immutable"
  echo "$ADMISSION_IMAGE" | grep -Eq '^[a-z0-9][a-z0-9./:_-]*@sha256:[a-f0-9]{64}$' ||
    fail "admission image is not immutable"
  echo "$PROMOTION_REPOSITORY" | grep -Eq '^[a-z0-9][a-z0-9.:-]*/[a-z0-9][a-z0-9./_-]*$' ||
    fail "promotion repository is invalid"
  [ "$EVIDENCE_REPOSITORY" = "kodex-image-registry-evidence.kodex-system.svc.cluster.local:5007/evidence/role-image-admission" ] ||
    fail "evidence repository is invalid"
  [ "$PROMOTION_EVIDENCE_REPOSITORY" = "kodex-image-registry-promotion.kodex-system.svc.cluster.local:5003/kodex/evidence" ] ||
    fail "promotion evidence repository is invalid"
  echo "$PROMOTED_PULL_REPOSITORY" | grep -Eq '^[a-z0-9][a-z0-9.:-]*/[a-z0-9][a-z0-9./_-]*$' ||
    fail "promoted pull repository is invalid"
  [ "${PROMOTION_REPOSITORY#*/}" = "${PROMOTED_PULL_REPOSITORY#*/}" ] ||
    fail "promotion and pull repository paths differ"
  [ "$EXPECTED_BUILDER_ID" = "spiffe://kodex.local/ns/kodex-system/sa/role-image-builder" ] ||
    fail "untrusted builder identity"
  [ "$EXPECTED_BUILD_TYPE" = "https://github.com/moby/buildkit/blob/master/docs/attestations/slsa-definitions.md" ] ||
    fail "untrusted build type"
  echo "$ROLE_RUNTIME_CONTRACT_REVISION" | grep -Eq '^[1-9][0-9]*$' || fail "invalid runtime contract revision"
  echo "$ROLE_RUNTIME_CONTRACT_SHA256" | grep -Eq '^[a-f0-9]{64}$' || fail "invalid runtime contract digest"
  echo "$TRUSTED_ROLE_BASE_REPOSITORY" | grep -Eq '^[a-z0-9][a-z0-9.:-]*/[a-z0-9][a-z0-9./_-]*$' ||
    fail "trusted role base repository is invalid"
  echo "$TRUSTED_ROLE_BASE_DIGEST" | grep -Eq '^sha256:[a-f0-9]{64}$' || fail "trusted role base digest is invalid"
  for tool in base64 cmp cosign dd grype id image-admission-bridge image-tool-inventory-validator image-vulnerability-report-validator jq ln regctl sha256sum stat syft tr wc; do
    command -v "$tool" >/dev/null || fail "admission image is incomplete"
  done
}

prepare_offline_signing_config() {
  signing_config=/work/cosign-signing-config.json
  umask 077
  cosign signing-config create \
    --no-default-fulcio \
    --no-default-rekor \
    --no-default-oidc \
    --no-default-tsa \
    --out "$signing_config" >/dev/null || fail "offline signing configuration failed"
  jq -e '
    (. | keys | sort) == ["mediaType","rekorTlogConfig","tsaConfig"] and
    .mediaType == "application/vnd.dev.sigstore.signingconfig.v0.2+json" and
    .rekorTlogConfig == {} and .tsaConfig == {}
  ' "$signing_config" >/dev/null || fail "offline signing configuration is invalid"
}

verify_runtime_config() {
  config_file=$1
  jq -e '
    .User == "10001:10001" and
    .Entrypoint == ["/usr/local/bin/kodex-init", "entrypoint", "/usr/local/bin/kodex-agent-runner"] and
    .Cmd == ["runtime-session"]
  ' "$config_file" >/dev/null || fail "role runtime ABI mismatch"
}

load_owner_claim() {
  wait_for_file owner-claim.json
  jq -e --argjson policy "$POLICY_REVISION" --arg policy_sha "$POLICY_SHA256" '
    . as $claim |
    (.organizationRef | test("^org_[A-Za-z0-9_-]{8,88}$")) and
    ((.scopeKind == "ORGANIZATION" and .projectRef == "") or
      (.scopeKind == "PROJECT" and (.projectRef | test("^prj_[A-Za-z0-9_-]{8,88}$")))) and
    (.artifactId | type == "string" and length > 0) and
    (.version | type == "number" and . > 0) and
    (.fence | type == "number" and . > 0) and
    (.claimToken | type == "string" and length > 0) and
    (.recipeId | type == "string" and length > 0) and
    (.recipeVersion | type == "number" and . > 0) and
    (.recipeGeneration | type == "number" and . > 0) and
    (.specSHA256 | test("^[a-f0-9]{64}$")) and
    (.buildId | type == "string" and length > 0) and
    (.buildVersion | type == "number" and . > 0) and
    (.buildAttempt | type == "number" and . > 0) and
    (.admissionAttemptRef | test("^imgadm_[A-Za-z0-9_-]{8,88}$")) and
    (.admissionAttempt | type == "number" and . > 0 and floor == .) and
    ((.riskAcceptanceJSON == "" and .riskAcceptanceSHA256 == "" and
      .sourceAdmissionReceiptSHA256 == "" and .sourceEvidenceManifestDigest == "" and
      .sourceAdmissionRevision == 0) or
      ((.riskAcceptanceJSON | type == "string" and length > 0) and
       (.riskAcceptanceSHA256 | test("^[a-f0-9]{64}$")) and
       (.sourceAdmissionReceiptSHA256 | test("^[a-f0-9]{64}$")) and
       (.sourceEvidenceManifestDigest | test("^sha256:[a-f0-9]{64}$")) and
       (.sourceAdmissionRevision | type == "number" and . > 0 and floor == .))) and
    (.stagingReference | test("^[a-z0-9][a-z0-9.:-]*/[a-z0-9][a-z0-9./_-]*@sha256:[a-f0-9]{64}$")) and
    (.manifestDigest | test("^sha256:[a-f0-9]{64}$")) and
    (.immutableBuildSHA256 | test("^[a-f0-9]{64}$")) and
    (.provenanceSHA256 | test("^[a-f0-9]{64}$")) and
    (.baseImageDigest | test("^sha256:[a-f0-9]{64}$")) and
    (.sourceSHA256 | test("^[a-f0-9]{64}$")) and
    (.contextSHA256 | test("^[a-f0-9]{64}$")) and
    (.builderSHA256 | test("^[a-f0-9]{64}$")) and
    (.frontendSHA256 | test("^[a-f0-9]{64}$")) and
    (.toolchainSHA256 | test("^[a-f0-9]{64}$")) and
    (.roleRuntimeContractRevision | type == "number" and . > 0) and
    (.roleRuntimeContractSHA256 | test("^[a-f0-9]{64}$")) and
    (.platforms | type == "array" and length > 0 and length <= 8 and
      all(.[]; test("^linux/(amd64|arm64)(/[A-Za-z0-9][A-Za-z0-9._+~-]{0,127})?$")) and
      (unique | length) == length) and
    .policyRevision == $policy and .policySHA256 == $policy_sha and
    ($claim.stagingReference | endswith("@" + $claim.manifestDigest))
  ' /work/owner-claim.json >/dev/null || fail "owner admission claim is invalid"
  owner_scope_kind=$(jq -er .scopeKind /work/owner-claim.json)
  owner_organization_ref=$(jq -er .organizationRef /work/owner-claim.json)
  owner_project_ref=$(jq -r .projectRef /work/owner-claim.json)
  artifact_id=$(jq -er .artifactId /work/owner-claim.json)
  source_ref=$(jq -er .stagingReference /work/owner-claim.json)
  owner_scope_kind=$(jq -er .scopeKind /work/owner-claim.json)
  owner_organization_ref=$(jq -er .organizationRef /work/owner-claim.json)
  owner_project_ref=$(jq -r .projectRef /work/owner-claim.json)
  image_digest=$(jq -er .manifestDigest /work/owner-claim.json)
  admission_attempt_ref=$(jq -er .admissionAttemptRef /work/owner-claim.json)
  risk_acceptance_sha256=$(jq -r .riskAcceptanceSHA256 /work/owner-claim.json)
  source_admission_revision=$(jq -r .sourceAdmissionRevision /work/owner-claim.json)
  source_admission_receipt_sha256=$(jq -r .sourceAdmissionReceiptSHA256 /work/owner-claim.json)
  source_evidence_manifest_digest=$(jq -r .sourceEvidenceManifestDigest /work/owner-claim.json)
  spec_sha256=$(jq -er .specSHA256 /work/owner-claim.json)
  immutable_build_sha256=$(jq -er .immutableBuildSHA256 /work/owner-claim.json)
  expected_provenance_sha256=$(jq -er .provenanceSHA256 /work/owner-claim.json)
  base_image_digest=$(jq -er .baseImageDigest /work/owner-claim.json)
  source_sha256=$(jq -er .sourceSHA256 /work/owner-claim.json)
  context_sha256=$(jq -er .contextSHA256 /work/owner-claim.json)
  builder_sha256=$(jq -er .builderSHA256 /work/owner-claim.json)
  frontend_sha256=$(jq -er .frontendSHA256 /work/owner-claim.json)
  toolchain_sha256=$(jq -er .toolchainSHA256 /work/owner-claim.json)
  runtime_contract_revision=$(jq -er .roleRuntimeContractRevision /work/owner-claim.json)
  runtime_contract_sha256=$(jq -er .roleRuntimeContractSHA256 /work/owner-claim.json)
  [ "$runtime_contract_revision" = "$ROLE_RUNTIME_CONTRACT_REVISION" ] || fail "runtime contract revision mismatch"
  [ "$runtime_contract_sha256" = "$ROLE_RUNTIME_CONTRACT_SHA256" ] || fail "runtime contract digest mismatch"
  [ "$base_image_digest" = "$TRUSTED_ROLE_BASE_DIGEST" ] || fail "trusted role base digest mismatch"
  jq -r '.platforms[]' /work/owner-claim.json | sort -u >/work/expected-platforms
  staging_write_host=${source_ref%%/*}
  [ "$staging_write_host" = "kodex-image-registry-push.kodex-system.svc.cluster.local:5001" ] ||
    fail "unexpected staging write host"
  source_ref="kodex-image-registry-staging-read.kodex-system.svc.cluster.local:5004/${source_ref#*/}"
  subject_name=${source_ref%@*}
  staging_host=${source_ref%%/*}
}


create_vulnerability_projection() {
  projection_directory=$1
  base64 <"$projection_directory/vulnerability.json" | tr -d '\n' \
    >"$projection_directory/vulnerability-source.base64"
  jq -cn --slurpfile claim /work/owner-claim.json \
    --rawfile report "$projection_directory/vulnerability-source.base64" \
    --arg sbom "$(sha256sum "$projection_directory/sbom.json" | awk '{print $1}')" '
    $claim[0] as $c |
    {binding:{schema:"kodex.dev/image-vulnerability-report/v1",
      artifactRef:$c.artifactId,imageDigest:$c.manifestDigest,
      reportSHA256:"",sbomSHA256:$sbom,scopeKind:$c.scopeKind,
      organizationRef:$c.organizationRef,projectRef:$c.projectRef,
      recipeRef:$c.recipeId,recipeVersion:$c.recipeVersion,
      recipeGeneration:$c.recipeGeneration,buildRef:$c.buildId,
      buildVersion:$c.buildVersion,buildAttempt:$c.buildAttempt,
      policyRevision:$c.policyRevision,policySHA256:$c.policySHA256},reportBytesBase64:$report}' \
    >"$projection_directory/vulnerability-projection.input.json" ||
    fail "vulnerability projection input is invalid"
  image-vulnerability-report-validator project \
    <"$projection_directory/vulnerability-projection.input.json" \
    >"$projection_directory/vulnerability-report.next.json" ||
    fail "vulnerability report projection is invalid"
  rm -f "$projection_directory/vulnerability-projection.input.json"
  rm -f "$projection_directory/vulnerability-source.base64"
}

verify_vulnerability_report_for_claim() {
  projection_directory=$1
  image-vulnerability-report-validator report <"$projection_directory/vulnerability-report.json" ||
    fail "vulnerability report projection is invalid"
  create_vulnerability_projection "$projection_directory"
  cmp -s "$projection_directory/vulnerability-report.next.json" \
    "$projection_directory/vulnerability-report.json" ||
    fail "vulnerability report differs from original source or claim"
  rm -f "$projection_directory/vulnerability-report.next.json"
}

prepare_risk_acceptance() {
  jq -jr .riskAcceptanceJSON /work/owner-claim.json >/work/risk-acceptance.json ||
    fail "risk acceptance recovery failed"
  if [ "$risk_acceptance_sha256" = "" ]; then
    [ ! -s /work/risk-acceptance.json ] || fail "unexpected risk acceptance"
    return 0
  fi
  image-vulnerability-report-validator risk </work/risk-acceptance.json ||
    fail "risk acceptance binding is invalid"
  [ "$(sha256sum /work/risk-acceptance.json | awk '{print $1}')" = "$risk_acceptance_sha256" ] ||
    fail "risk acceptance digest mismatch"
  jq -e --arg receipt "$source_admission_receipt_sha256" \
    --arg manifest "$source_evidence_manifest_digest" --argjson revision "$source_admission_revision" '
    .sourceAdmissionReceiptSHA256 == $receipt and
    .sourceEvidenceManifestDigest == $manifest and .sourceAdmissionRevision == $revision
  ' /work/risk-acceptance.json >/dev/null || fail "risk acceptance source binding mismatch"
}

verify_risk_report_binding() {
  projection_directory=$1
  prepare_risk_acceptance
  [ "$risk_acceptance_sha256" != "" ] || return 0
  jq -cn --slurpfile report "$projection_directory/vulnerability-report.json" \
    --slurpfile risk /work/risk-acceptance.json \
    '{report:$report[0],riskAcceptance:$risk[0]}' >/work/risk-report.input.json ||
    fail "risk report verification input is invalid"
  image-vulnerability-report-validator risk-report </work/risk-report.input.json ||
    fail "risk acceptance does not match complete report"
  rm -f /work/risk-report.input.json
}

recover_risk_source() {
  prepare_risk_acceptance
  [ "$risk_acceptance_sha256" != "" ] || return 0
  evidence_host=${EVIDENCE_REPOSITORY%%/*}
  evidence_reference="${EVIDENCE_REPOSITORY}@${source_evidence_manifest_digest}"
  login_registry "$evidence_host" /identity/evidence.username /identity/evidence.password
  regctl manifest get "$evidence_reference" --format raw-body >/work/risk-source.manifest.json ||
    fail "risk source manifest recovery failed"
  verify_evidence_manifest /work/risk-source.manifest.json "$source_evidence_manifest_digest" \
    "$artifact_id" "$image_digest" "$POLICY_REVISION" "$POLICY_SHA256"
  restore_evidence_entries "$evidence_reference" /work/risk-source.manifest.json /work/risk-source
  verify_recovered_evidence /work/risk-source /work/risk-source.manifest.json \
    "$source_evidence_manifest_digest" "$artifact_id" "$image_digest" \
    "$source_admission_receipt_sha256" "$POLICY_REVISION" "$POLICY_SHA256" REJECTED
  verify_vulnerability_report_for_claim /work/risk-source
  verify_risk_report_binding /work/risk-source
  # Переносим только фактические байты прежнего отчёта и SBOM, не пересканируем.
  for recovered in sbom vulnerability vulnerability-report; do
    cp "/work/risk-source/$recovered.json" "/work/$recovered.json" ||
      fail "risk source evidence copy failed"
  done
}

verify_current_report_verdict() {
  verify_vulnerability_report_for_claim /work
  verify_risk_report_binding /work
  expected_verdict=REJECTED
  if [ "$risk_acceptance_sha256" != "" ] ||
    jq -e '.blockingMatchCount == 0' /work/vulnerability-report.json >/dev/null; then
    expected_verdict=ACCEPTED
  fi
  [ "$(cat /work/verdict)" = "$expected_verdict" ] || fail "scan verdict does not match report"
  [ "$(sha256sum /work/sbom.json | awk '{print $1}')" = "$(cat /work/sbom.sha256)" ] &&
    [ "$(sha256sum /work/vulnerability.json | awk '{print $1}')" = "$(cat /work/vulnerability.sha256)" ] &&
    [ "$(sha256sum /work/vulnerability-report.json | awk '{print $1}')" = "$(cat /work/vulnerability-report.sha256)" ] ||
    fail "scan source hashes changed"
}

form_admission_receipt() {
  verdict=$(cat /work/verdict)
  signature_identity=not-applicable-rejected
  if [ "$verdict" = ACCEPTED ]; then
    signature_identity=$(sha256sum /identity/cosign.pub | awk '{print $1}')
  fi
  jq -cn --slurpfile claim /work/owner-claim.json --arg image "$image_digest" \
    --arg policy "$POLICY_REVISION" --arg policy_sha "$POLICY_SHA256" \
    --arg signature "$signature_identity" --arg verdict "$verdict" \
    --arg projection "$(cat /work/vulnerability-report.sha256)" --arg risk "$risk_acceptance_sha256" '
    $claim[0] as $c |
    {version:"v2",imageDigest:$image,policyRevision:$policy,policySHA256:$policy_sha,
      signatureIdentity:$signature,verdict:$verdict,verification:"cosign-key-v1",
      admissionAttemptRef:$c.admissionAttemptRef,admissionAttempt:$c.admissionAttempt,fence:$c.fence,
      vulnerabilityReportProjectionSHA256:$projection,riskAcceptanceSHA256:$risk}' \
    >/work/signature.binding.json
  sha256sum /work/signature.binding.json | awk '{print $1}' >/work/signature.sha256
  jq -cn --slurpfile claim /work/owner-claim.json --arg artifact "$artifact_id" \
    --arg image "$image_digest" --arg spec "$spec_sha256" --arg immutable "$immutable_build_sha256" \
    --arg provenance "$(cat /work/provenance.sha256)" --arg sbom "$(cat /work/sbom.sha256)" \
    --arg vulnerability "$(cat /work/vulnerability.sha256)" \
    --arg policy "$POLICY_REVISION" --arg policy_sha "$POLICY_SHA256" --arg verdict "$verdict" \
    --arg signature "$signature_identity" --arg signature_sha "$(cat /work/signature.sha256)" \
    --arg inventory "$(cat /work/tool-inventory.sha256)" \
    --arg projection "$(cat /work/vulnerability-report.sha256)" --arg risk "$risk_acceptance_sha256" '
    $claim[0] as $c |
    {version:"v3",artifactId:$artifact,imageDigest:$image,specSHA256:$spec,
      immutableBuildSHA256:$immutable,provenanceSHA256:$provenance,sbomSHA256:$sbom,
      vulnerabilityEvidenceSHA256:$vulnerability,policyRevision:$policy,policySHA256:$policy_sha,
      verdict:$verdict,signatureIdentity:$signature,signatureSHA256:$signature_sha,
      toolInventorySHA256:$inventory,admissionAttemptRef:$c.admissionAttemptRef,
      admissionAttempt:$c.admissionAttempt,fence:$c.fence,
      vulnerabilityReportProjectionSHA256:$projection,riskAcceptanceSHA256:$risk}' \
    >/work/admission.receipt.json
  sha256sum /work/admission.receipt.json | awk '{print $1}' >/work/admission.receipt.sha256
}

load_promotion_claim() {
  wait_for_file owner-promotion.json
  jq -e '
    . as $claim |
    (.organizationRef | test("^org_[A-Za-z0-9_-]{8,88}$")) and
    ((.scopeKind == "ORGANIZATION" and .projectRef == "") or
      (.scopeKind == "PROJECT" and (.projectRef | test("^prj_[A-Za-z0-9_-]{8,88}$")))) and
    (.artifactId | type == "string" and length > 0) and
    (.version | type == "number" and . > 0) and
    ((.claim | type == "string" and length > 0) or
      ((.claim // "") == "" and (.authorizationToken | type == "string" and length > 0))) and
    (.fence | type == "number" and . > 0) and
    (.expiresAt | type == "string" and length > 0) and
    (.stagingReference | test("^[a-z0-9][a-z0-9.:-]*/[a-z0-9][a-z0-9./_-]*@sha256:[a-f0-9]{64}$")) and
    (.manifestDigest | test("^sha256:[a-f0-9]{64}$")) and
    (.admissionRevision | type == "number" and . > 0) and
    (.admissionReceiptSHA256 | test("^[a-f0-9]{64}$")) and
    (.admissionReceiptOCIManifestDigest | test("^sha256:[a-f0-9]{64}$")) and
    ($claim.stagingReference | endswith("@" + $claim.manifestDigest))
  ' /work/owner-promotion.json >/dev/null || fail "owner promotion claim is invalid"
  owner_scope_kind=$(jq -er .scopeKind /work/owner-promotion.json)
  owner_organization_ref=$(jq -er .organizationRef /work/owner-promotion.json)
  owner_project_ref=$(jq -r .projectRef /work/owner-promotion.json)
  artifact_id=$(jq -er .artifactId /work/owner-promotion.json)
  source_ref=$(jq -er .stagingReference /work/owner-promotion.json)
  image_digest=$(jq -er .manifestDigest /work/owner-promotion.json)
  promotion_receipt=$(jq -er .admissionReceiptSHA256 /work/owner-promotion.json)
  staging_receipt_manifest_digest=$(jq -er .admissionReceiptOCIManifestDigest /work/owner-promotion.json)
  staging_write_host=${source_ref%%/*}
  [ "$staging_write_host" = "kodex-image-registry-push.kodex-system.svc.cluster.local:5001" ] ||
    fail "unexpected staging write host"
  source_ref="kodex-image-registry-staging-read.kodex-system.svc.cluster.local:5004/${source_ref#*/}"
  subject_name=${source_ref%@*}
  staging_host=${source_ref%%/*}
}

classify_claim_retry_error() {
  error_file=$1
  if grep -Eiq 'x509|tls|certificate|handshake' "$error_file"; then
    printf '%s\n' transport-trust
  # Bridge выдаёт только закрытый prefix+code, а не raw RPC message. Прежний
  # формат остаётся совместимым; remote details не попадают в итоговую диагностику.
  elif grep -Eiq '^image admission bridge failed: (Unauthenticated|PermissionDenied)$|code = (Unauthenticated|PermissionDenied)' "$error_file"; then
    printf '%s\n' authorization
  elif grep -Eiq '^image admission bridge failed: NotFound$|code = NotFound|no (image )?(admission|promotion) (work|claim)' "$error_file"; then
    printf '%s\n' no-work
  elif grep -Eiq '^image admission bridge failed: (Unavailable|DeadlineExceeded|ResourceExhausted)$|code = (Unavailable|DeadlineExceeded|ResourceExhausted)|context deadline exceeded|connection refused|no such host|transport is closing' "$error_file"; then
    printf '%s\n' dependency-unavailable
  elif grep -Eiq '^image admission bridge failed: (Aborted|FailedPrecondition|AlreadyExists)$|code = (Aborted|FailedPrecondition|AlreadyExists)|conflict|stale|fence' "$error_file"; then
    printf '%s\n' owner-state-conflict
  elif grep -Eiq 'required image owner environment is invalid|image owner path is invalid|bounded image owner state' "$error_file"; then
    printf '%s\n' local-configuration
  else
    printf '%s\n' unclassified
  fi
}

emit_claim_retry_diagnostic() {
  operation=$1
  attempt=$2
  classification=$3
  diagnostic=$(printf '%s: operation=%s attempt=%s/%s class=%s' \
    "$CLAIM_RETRY_DIAGNOSTIC_PREFIX" "$operation" "$attempt" \
    "$CLAIM_RETRY_ATTEMPT_LIMIT" "$classification")
  printf '%.*s\n' "$CLAIM_RETRY_DIAGNOSTIC_MAX_BYTES" "$diagnostic" >&2
}

claim_owner_work() {
  operation=$1
  unavailable_reason=$2
  attempt=1
  claim_retry_error_file="/tmp/image-admission-bridge-${operation}.$$.stderr"
  rm -f -- "$claim_retry_error_file"
  (umask 077 && : >"$claim_retry_error_file") || fail "$CLAIM_RETRY_STORAGE_FAILURE"
  trap 'rm -f -- "$claim_retry_error_file"' EXIT HUP INT TERM
  while [ "$attempt" -le "$CLAIM_RETRY_ATTEMPT_LIMIT" ]; do
    : >"$claim_retry_error_file" || fail "$CLAIM_RETRY_STORAGE_FAILURE"
    claim_succeeded=false
    case "$operation" in
      claim)
        image-admission-bridge claim 2>"$claim_retry_error_file" && claim_succeeded=true
        ;;
      claim-promotion)
        image-admission-bridge claim-promotion 2>"$claim_retry_error_file" && claim_succeeded=true
        ;;
      *) fail "claim retry operation is invalid" ;;
    esac
    if [ "$claim_succeeded" = true ]; then
      rm -f -- "$claim_retry_error_file"
      trap - EXIT HUP INT TERM
      return 0
    fi
    classification=$(classify_claim_retry_error "$claim_retry_error_file")
    # Отсутствие owner work является штатным пустым polling cycle. Долгое
    # ожидание не изменит это состояние, но блокирует quiesce и следующий
    # независимый release на весь Job deadline.
    if [ "$classification" = no-work ]; then
      emit_claim_retry_diagnostic "$operation" "$attempt" "$classification"
      fail "$unavailable_reason"
    fi
    if [ "$attempt" -eq 1 ] || [ "$attempt" -eq "$CLAIM_RETRY_ATTEMPT_LIMIT" ] ||
      [ $((attempt % CLAIM_RETRY_DIAGNOSTIC_INTERVAL)) -eq 0 ]; then
      emit_claim_retry_diagnostic "$operation" "$attempt" "$classification"
    fi
    attempt=$((attempt + 1))
    sleep "$CLAIM_RETRY_DELAY_SECONDS"
  done
  rm -f -- "$claim_retry_error_file"
  trap - EXIT HUP INT TERM
  fail "$unavailable_reason"
}

claim_promotion() {
  claim_owner_work claim-promotion "owner promotion work is unavailable"
}

claim_admission() {
  claim_owner_work claim "owner admission work is unavailable"
}

evidence_entries() {
  cat <<'EOF'
image-digest.subject|application/vnd.kodex.image-digest.v1+text
image-digest.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
provenance.json|application/vnd.kodex.provenance-binding.v2+json
provenance.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
native-provenance.json|application/vnd.kodex.native-provenance.v1+json
native-provenance.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
tool-inventory.json|application/vnd.kodex.image-tool-inventory-binding.v1+json
tool-inventory.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
sbom.json.part-0|application/vnd.kodex.sbom-byte-part.v1+octet-stream
sbom.json.part-1|application/vnd.kodex.sbom-byte-part.v1+octet-stream
sbom.json.part-2|application/vnd.kodex.sbom-byte-part.v1+octet-stream
sbom.json.part-3|application/vnd.kodex.sbom-byte-part.v1+octet-stream
sbom.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
vulnerability.json.part-0|application/vnd.kodex.vulnerability-byte-part.v1+octet-stream
vulnerability.json.part-1|application/vnd.kodex.vulnerability-byte-part.v1+octet-stream
vulnerability.json.part-2|application/vnd.kodex.vulnerability-byte-part.v1+octet-stream
vulnerability.json.part-3|application/vnd.kodex.vulnerability-byte-part.v1+octet-stream
vulnerability.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
vulnerability-report.json|application/vnd.kodex.image-vulnerability-report.v1+json
vulnerability-report.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
risk-acceptance.json|application/vnd.kodex.image-risk-acceptance.v1+json
risk-acceptance.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
signature.binding.json|application/vnd.kodex.signature-binding.v2+json
admission.receipt.json|application/vnd.kodex.admission-receipt.v3+json
admission.receipt.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
cosign.pub|application/vnd.dev.cosign.public-key.v1+pem
EOF
}

# Четыре фиксированные части сохраняют подписанные логические байты полностью.
# Последняя непустая часть может быть короче; пустые части только завершают ряд.
prepare_evidence_chunks() {
  chunk_directory=$1
  for chunk_name in sbom vulnerability; do
    chunk_source="$chunk_directory/$chunk_name.json"
    [ -f "$chunk_source" ] || fail "logical admission evidence is missing"
    chunk_bytes=$(wc -c <"$chunk_source" | tr -d ' ')
    [ "$chunk_bytes" -gt 0 ] && [ "$chunk_bytes" -le 67108864 ] ||
      fail "logical admission evidence exceeds bound"
    for chunk_index in 0 1 2 3; do
      dd if="$chunk_source" of="$chunk_source.part-$chunk_index" \
        bs=16777216 skip="$chunk_index" count=1 2>/dev/null ||
        fail "admission evidence chunk creation failed"
    done
  done
}

reconstruct_evidence_chunks() {
  chunk_directory=$1
  for chunk_name in sbom vulnerability; do
    chunk_next="$chunk_directory/$chunk_name.json.next"
    chunk_last_size=16777216
    chunk_total=0
    : >"$chunk_next"
    for chunk_index in 0 1 2 3; do
      chunk_path="$chunk_directory/$chunk_name.json.part-$chunk_index"
      [ -f "$chunk_path" ] || fail "admission evidence chunk is missing"
      chunk_bytes=$(wc -c <"$chunk_path" | tr -d ' ')
      if [ "$chunk_bytes" -gt 16777216 ] ||
        { [ "$chunk_bytes" -ne 0 ] && [ "$chunk_last_size" -ne 16777216 ]; }; then
        fail "admission evidence chunk sequence is invalid"
      fi
      chunk_total=$((chunk_total + chunk_bytes))
      chunk_last_size=$chunk_bytes
      cat "$chunk_path" >>"$chunk_next" || fail "admission evidence chunk reconstruction failed"
    done
    [ "$chunk_total" -gt 0 ] || fail "logical admission evidence is empty"
    if [ -f "$chunk_directory/$chunk_name.json" ]; then
      cmp -s "$chunk_next" "$chunk_directory/$chunk_name.json" ||
        fail "logical admission evidence differs from chunks"
    fi
    mv "$chunk_next" "$chunk_directory/$chunk_name.json" ||
      fail "admission evidence chunk reconstruction failed"
  done
}

verify_complete_vulnerability_evidence() {
  report_directory=$1
  report_receipt=$2
  image-vulnerability-report-validator report <"$report_directory/vulnerability-report.json" ||
    fail "durable complete vulnerability report is invalid"
  jq -e --slurpfile receipt "$report_receipt" --arg scope "$owner_scope_kind" \
    --arg organization "$owner_organization_ref" --arg project "$owner_project_ref" '
    $receipt[0] as $r |
    .artifactRef == $r.artifactId and .imageDigest == $r.imageDigest and
    .reportSHA256 == $r.vulnerabilityEvidenceSHA256 and .sbomSHA256 == $r.sbomSHA256 and
    (.policyRevision | tostring) == $r.policyRevision and .policySHA256 == $r.policySHA256 and
    .scopeKind == $scope and .organizationRef == $organization and .projectRef == $project
  ' "$report_directory/vulnerability-report.json" >/dev/null ||
    fail "durable complete vulnerability report binding mismatch"
  base64 <"$report_directory/vulnerability.json" | tr -d '\n' \
    >"$report_directory/.source.base64"
  jq -cn --slurpfile binding "$report_directory/vulnerability-report.json" \
    --rawfile encoded "$report_directory/.source.base64" \
    '{binding:$binding[0],reportBytesBase64:$encoded}' >"$report_directory/.projection.input.json"
  image-vulnerability-report-validator project <"$report_directory/.projection.input.json" \
    >"$report_directory/.projection.readback.json" ||
    fail "durable vulnerability source validation failed"
  cmp -s "$report_directory/.projection.readback.json" "$report_directory/vulnerability-report.json" ||
    fail "durable vulnerability report differs from complete source"
  rm -f "$report_directory/.source.base64" "$report_directory/.projection.input.json" \
    "$report_directory/.projection.readback.json"
  report_risk_sha=$(jq -r .riskAcceptanceSHA256 "$report_receipt")
  if [ "$report_risk_sha" != "" ]; then
    image-vulnerability-report-validator risk <"$report_directory/risk-acceptance.json" ||
      fail "durable risk acceptance is invalid"
    [ "$(sha256sum "$report_directory/risk-acceptance.json" | awk '{print $1}')" = "$report_risk_sha" ] ||
      fail "durable risk acceptance hash mismatch"
    jq -cn --slurpfile report "$report_directory/vulnerability-report.json" \
      --slurpfile risk "$report_directory/risk-acceptance.json" \
      '{report:$report[0],riskAcceptance:$risk[0]}' >"$report_directory/.risk-report.input.json"
    image-vulnerability-report-validator risk-report <"$report_directory/.risk-report.input.json" ||
      fail "durable risk acceptance report mismatch"
    rm -f "$report_directory/.risk-report.input.json"
  else
    [ ! -s "$report_directory/risk-acceptance.json" ] &&
      [ ! -s "$report_directory/risk-acceptance.sigstore.json" ] ||
      fail "unexpected durable risk acceptance"
  fi
  jq -e --slurpfile receipt "$report_receipt" '
    $receipt[0] as $r |
    ($r.verdict == "ACCEPTED" and
      (.blockingMatchCount == 0 or $r.riskAcceptanceSHA256 != "")) or
    ($r.verdict == "REJECTED" and .blockingMatchCount > 0 and $r.riskAcceptanceSHA256 == "")
  ' "$report_directory/vulnerability-report.json" >/dev/null ||
    fail "durable verdict does not match vulnerability report or risk"
}

verify_evidence_manifest() {
  evidence_manifest=$1
  expected_manifest_digest=$2
  expected_artifact=$3
  expected_image=$4
  expected_policy_revision=$5
  expected_policy_sha256=$6
  expected_entries=$(evidence_entries | jq -Rn \
    '[inputs | split("|") | {key:.[0],value:.[1]}] | from_entries')
  expected_order=$(evidence_entries | jq -Rn '[inputs | split("|")[0]]')
  [ "sha256:$(sha256sum "$evidence_manifest" | awk '{print $1}')" = "$expected_manifest_digest" ] ||
    fail "admission evidence OCI manifest digest mismatch"
  jq -e --arg artifact "$expected_artifact" --arg image "$expected_image" \
    --arg policy "$expected_policy_revision" --arg policy_sha "$expected_policy_sha256" \
    --argjson expected "$expected_entries" --argjson order "$expected_order" '
    def canonical_parts($prefix):
      [.layers[] | select(.annotations["org.opencontainers.image.title"] | startswith($prefix)) | .size] as $sizes |
      ($sizes | length) == 4 and $sizes[0] > 0 and
      all(range(1;4); . as $index |
        $sizes[$index] == 0 or $sizes[$index - 1] == 16777216);
    (. | keys | sort) == (["annotations","artifactType","config","layers","mediaType","schemaVersion"] | sort) and
    .schemaVersion == 2 and .mediaType == "application/vnd.oci.image.manifest.v1+json" and
    .artifactType == "application/vnd.kodex.image-admission-evidence.v5" and
    .config == {mediaType:"application/vnd.kodex.image-admission-evidence.config.v5+json",
      digest:"sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a",size:2} and
    (.annotations | keys | sort) == (["kodex.dev/artifact-id","kodex.dev/evidence-schema",
      "kodex.dev/image-digest","kodex.dev/policy-revision","kodex.dev/policy-sha256"] | sort) and
    .annotations["kodex.dev/evidence-schema"] == "kodex.dev/image-admission-evidence/v5" and
    .annotations["kodex.dev/artifact-id"] == $artifact and
    .annotations["kodex.dev/image-digest"] == $image and
    .annotations["kodex.dev/policy-revision"] == $policy and
    .annotations["kodex.dev/policy-sha256"] == $policy_sha and
    (.layers | type == "array" and length == ($expected | length)) and
    [.layers[].annotations["org.opencontainers.image.title"]] == $order and
    ([.layers[].annotations["org.opencontainers.image.title"]] | sort) == ($expected | keys | sort) and
    ([.layers[].annotations["org.opencontainers.image.title"]] | unique | length) == ($expected | length) and
    all(.layers[];
      (. | keys | sort) == (["annotations","digest","mediaType","size"] | sort) and
      (.annotations | keys) == ["org.opencontainers.image.title"] and
      .mediaType == $expected[.annotations["org.opencontainers.image.title"]] and
      (.digest | test("^sha256:[a-f0-9]{64}$")) and
      (.size | type == "number" and . >= 0 and . <= 16777216)) and
    ([.layers[].size] | add) <= 67108864 and
    canonical_parts("sbom.json.part-") and canonical_parts("vulnerability.json.part-")
  ' "$evidence_manifest" >/dev/null || fail "admission evidence OCI manifest binding mismatch"
}

verify_evidence_files() {
  evidence_directory=$1
  evidence_manifest=$2
  evidence_entries | while IFS='|' read -r evidence_name evidence_media_type; do
    evidence_path="$evidence_directory/$evidence_name"
    [ -f "$evidence_path" ] || fail "admission evidence entry is missing"
    expected_digest=$(jq -er --arg name "$evidence_name" '.layers[] |
      select(.annotations["org.opencontainers.image.title"] == $name) | .digest' "$evidence_manifest")
    expected_size=$(jq -er --arg name "$evidence_name" '.layers[] |
      select(.annotations["org.opencontainers.image.title"] == $name) | .size' "$evidence_manifest")
    [ "sha256:$(sha256sum "$evidence_path" | awk '{print $1}')" = "$expected_digest" ] &&
      [ "$(wc -c <"$evidence_path" | tr -d ' ')" = "$expected_size" ] ||
      fail "admission evidence entry descriptor mismatch"
  done
}

restore_evidence_entries() {
  evidence_reference=$1
  evidence_manifest=$2
  evidence_directory=$3
  mkdir -p "$evidence_directory"
  evidence_entries | while IFS='|' read -r evidence_name evidence_media_type; do
    temporary="$evidence_directory/$evidence_name.next"
    regctl artifact get "$evidence_reference" --file "$evidence_name" >"$temporary" 2>/dev/null ||
      fail "admission evidence entry recovery failed"
    mv "$temporary" "$evidence_directory/$evidence_name"
  done
  verify_evidence_files "$evidence_directory" "$evidence_manifest"
  reconstruct_evidence_chunks "$evidence_directory"
}

verify_recovered_evidence() {
  evidence_directory=$1
  evidence_manifest=$2
  expected_manifest_digest=$3
  expected_artifact=$4
  expected_image=$5
  expected_receipt=$6
  expected_policy_revision=$7
  expected_policy_sha256=$8
  required_verdict=$9
  verify_evidence_manifest "$evidence_manifest" "$expected_manifest_digest" "$expected_artifact" "$expected_image" \
    "$expected_policy_revision" "$expected_policy_sha256"
  verify_evidence_files "$evidence_directory" "$evidence_manifest"
  reconstruct_evidence_chunks "$evidence_directory"
  receipt="$evidence_directory/admission.receipt.json"
  signature_binding="$evidence_directory/signature.binding.json"
  [ "$(sha256sum "$receipt" | awk '{print $1}')" = "$expected_receipt" ] ||
    fail "durable admission receipt payload mismatch"
  verdict=$(jq -er '.verdict' "$receipt")
  [ "$required_verdict" = ACCEPTED ] || [ "$required_verdict" = REJECTED ] ||
    fail "required admission verdict is invalid"
  [ "$verdict" = "$required_verdict" ] ||
    fail "durable admission verdict mismatch"
  signature_identity=$(jq -er '.signatureIdentity' "$receipt")
  jq -e --arg artifact "$expected_artifact" --arg image "$expected_image" \
    --arg policy "$expected_policy_revision" --arg policy_sha "$expected_policy_sha256" '
    (. | keys | sort) == (["artifactId","imageDigest","immutableBuildSHA256","policyRevision","policySHA256",
      "provenanceSHA256","sbomSHA256","signatureIdentity","signatureSHA256","specSHA256",
      "version","verdict","vulnerabilityEvidenceSHA256","toolInventorySHA256",
      "admissionAttemptRef","admissionAttempt","fence","vulnerabilityReportProjectionSHA256",
      "riskAcceptanceSHA256"] | sort) and
    .version == "v3" and .artifactId == $artifact and .imageDigest == $image and
    .policyRevision == $policy and .policySHA256 == $policy_sha and
    (.specSHA256 | test("^[a-f0-9]{64}$")) and (.immutableBuildSHA256 | test("^[a-f0-9]{64}$")) and
    (.provenanceSHA256 | test("^[a-f0-9]{64}$")) and (.sbomSHA256 | test("^[a-f0-9]{64}$")) and
    (.vulnerabilityEvidenceSHA256 | test("^[a-f0-9]{64}$")) and
    (.toolInventorySHA256 | test("^[a-f0-9]{64}$")) and
    (.vulnerabilityReportProjectionSHA256 | test("^[a-f0-9]{64}$")) and
    (.riskAcceptanceSHA256 == "" or (.riskAcceptanceSHA256 | test("^[a-f0-9]{64}$"))) and
    (.admissionAttemptRef | test("^imgadm_[A-Za-z0-9_-]{8,88}$")) and
    (.admissionAttempt | type == "number" and . > 0 and . <= 9007199254740991 and floor == .) and
    (.fence | type == "number" and . > 0 and . <= 9007199254740991 and floor == .) and
    (.signatureSHA256 | test("^[a-f0-9]{64}$")) and (.verdict == "ACCEPTED" or .verdict == "REJECTED")
  ' "$receipt" >/dev/null || fail "durable admission receipt binding mismatch"
  jq -e --arg image "$expected_image" --arg policy "$expected_policy_revision" \
    --arg policy_sha "$expected_policy_sha256" --arg verdict "$verdict" --arg identity "$signature_identity" \
    --slurpfile receipt "$receipt" '
    $receipt[0] as $r |
    (. | keys | sort) == (["imageDigest","policyRevision","policySHA256","signatureIdentity","verdict",
      "verification","version","admissionAttemptRef","admissionAttempt","fence",
      "vulnerabilityReportProjectionSHA256","riskAcceptanceSHA256"] | sort) and
    .version == "v2" and .imageDigest == $image and .policyRevision == $policy and
    .policySHA256 == $policy_sha and .signatureIdentity == $identity and .verdict == $verdict and
    .admissionAttemptRef == $r.admissionAttemptRef and .admissionAttempt == $r.admissionAttempt and
    .fence == $r.fence and .vulnerabilityReportProjectionSHA256 == $r.vulnerabilityReportProjectionSHA256 and
    .riskAcceptanceSHA256 == $r.riskAcceptanceSHA256 and
    .verification == "cosign-key-v1"
  ' "$signature_binding" >/dev/null || fail "durable signature binding mismatch"
  [ "$(sha256sum "$signature_binding" | awk '{print $1}')" = "$(jq -er .signatureSHA256 "$receipt")" ] &&
    [ "$(sha256sum "$evidence_directory/provenance.json" | awk '{print $1}')" = "$(jq -er .provenanceSHA256 "$receipt")" ] &&
    [ "$(sha256sum "$evidence_directory/sbom.json" | awk '{print $1}')" = "$(jq -er .sbomSHA256 "$receipt")" ] &&
    [ "$(sha256sum "$evidence_directory/tool-inventory.json" | awk '{print $1}')" = "$(jq -er .toolInventorySHA256 "$receipt")" ] &&
    [ "$(sha256sum "$evidence_directory/vulnerability.json" | awk '{print $1}')" = "$(jq -er .vulnerabilityEvidenceSHA256 "$receipt")" ] &&
    [ "$(sha256sum "$evidence_directory/vulnerability-report.json" | awk '{print $1}')" = "$(jq -er .vulnerabilityReportProjectionSHA256 "$receipt")" ] ||
    fail "durable admission evidence hash mismatch"
  image-tool-inventory-validator inventory <"$evidence_directory/tool-inventory.json" ||
    fail "durable tool inventory is invalid"
  jq -e --arg image "$expected_image" --arg provenance "$(jq -er .provenanceSHA256 "$receipt")" \
    --arg spec "$(jq -er .specSHA256 "$receipt")" --arg immutable "$(jq -er .immutableBuildSHA256 "$receipt")" '
    .imageDigest == $image and .provenanceSHA256 == $provenance and
    all(.platforms[]; .manifest.specSHA256 == $spec and .manifest.immutableBuildSHA256 == $immutable)
  ' "$evidence_directory/tool-inventory.json" >/dev/null || fail "durable tool inventory binding mismatch"
  jq -e --arg image "$expected_image" --argjson policy "$expected_policy_revision" \
    --arg policy_sha "$expected_policy_sha256" --arg scope "$owner_scope_kind" \
    --arg organization "$owner_organization_ref" --arg project "$owner_project_ref" '
    .scopeKind == $scope and .organizationRef == $organization and .projectRef == $project and
    .schema == "kodex.dev/image-provenance-binding/v2" and .manifestDigest == $image and
    .policyRevision == $policy and .policySHA256 == $policy_sha
  ' "$evidence_directory/provenance.json" >/dev/null || fail "durable provenance binding mismatch"
  jq -e 'type == "array" and length > 0' "$evidence_directory/native-provenance.json" >/dev/null ||
    fail "durable native provenance is invalid"
  jq -e 'type == "object"' "$evidence_directory/sbom.json" >/dev/null || fail "durable SBOM is invalid"
  jq -e 'type == "object"' "$evidence_directory/vulnerability.json" >/dev/null ||
    fail "durable vulnerability evidence is invalid"
  verify_complete_vulnerability_evidence "$evidence_directory" "$receipt"
  expected_subject="$evidence_directory/.expected-image-digest.$$"
  printf '%s\n' "$expected_image" >"$expected_subject"
  cmp -s "$expected_subject" "$evidence_directory/image-digest.subject" ||
    fail "durable image digest subject mismatch"
  rm -f "$expected_subject"
  if [ "$verdict" = ACCEPTED ]; then
    echo "$signature_identity" | grep -Eq '^[a-f0-9]{64}$' || fail "durable signature identity is invalid"
    [ "$(sha256sum "$evidence_directory/cosign.pub" | awk '{print $1}')" = "$signature_identity" ] ||
      fail "durable signature identity mismatch"
    for signed_name in image-digest provenance native-provenance tool-inventory sbom vulnerability \
      vulnerability-report admission.receipt; do
      signed_file="$evidence_directory/$signed_name.json"
      [ "$signed_name" = image-digest ] && signed_file="$evidence_directory/image-digest.subject"
      cosign verify-blob --insecure-ignore-tlog --key "$evidence_directory/cosign.pub" \
        --bundle "$evidence_directory/$signed_name.sigstore.json" "$signed_file" >/dev/null 2>&1 ||
        fail "durable evidence signature verification failed"
    done
    if [ -s "$evidence_directory/risk-acceptance.json" ]; then
      cosign verify-blob --insecure-ignore-tlog --key "$evidence_directory/cosign.pub" \
        --bundle "$evidence_directory/risk-acceptance.sigstore.json" \
        "$evidence_directory/risk-acceptance.json" >/dev/null 2>&1 ||
        fail "durable risk acceptance signature verification failed"
    else
      [ ! -s "$evidence_directory/risk-acceptance.sigstore.json" ] ||
        fail "unexpected risk acceptance signature"
    fi
  else
    [ "$signature_identity" = not-applicable-rejected ] || fail "rejected evidence signature identity mismatch"
    for signature_bundle in "$evidence_directory"/*.sigstore.json; do
      [ ! -s "$signature_bundle" ] || fail "rejected evidence contains a signature bundle"
    done
  fi
}

publish_or_verify_evidence() {
  evidence_tag=$1
  evidence_manifest=$2
  evidence_type=application/vnd.kodex.image-admission-evidence.v5
  config_type=application/vnd.kodex.image-admission-evidence.config.v5+json
  printf '{}' >/work/evidence.config.json
  if ! regctl manifest get "$evidence_tag" --format raw-body >"$evidence_manifest" 2>/dev/null; then
    set -- --artifact-type "$evidence_type" --config-type "$config_type" \
      --config-file /work/evidence.config.json --file-title --strip-dirs \
      --annotation "kodex.dev/evidence-schema=kodex.dev/image-admission-evidence/v5" \
      --annotation "kodex.dev/artifact-id=$artifact_id" \
      --annotation "kodex.dev/image-digest=$image_digest" \
      --annotation "kodex.dev/policy-revision=$POLICY_REVISION" \
      --annotation "kodex.dev/policy-sha256=$POLICY_SHA256"
    while IFS='|' read -r evidence_name evidence_media_type; do
      set -- "$@" --file-media-type "$evidence_media_type" --file "/work/$evidence_name"
    done <<EOF
$(evidence_entries)
EOF
    regctl artifact put "$@" "$evidence_tag" >/dev/null
  fi
  regctl manifest get "$evidence_tag" --format raw-body >"$evidence_manifest"
  evidence_manifest_digest="sha256:$(sha256sum "$evidence_manifest" | awk '{print $1}')"
  verify_evidence_manifest "$evidence_manifest" "$evidence_manifest_digest" "$artifact_id" "$image_digest" \
    "$POLICY_REVISION" "$POLICY_SHA256"
  restore_evidence_entries "$evidence_tag" "$evidence_manifest" /work/evidence.readback
  evidence_entries | while IFS='|' read -r evidence_name evidence_media_type; do
    cmp -s "/work/$evidence_name" "/work/evidence.readback/$evidence_name" ||
      fail "immutable admission evidence tag already points to another payload"
  done
}

login_registry() {
  umask 077
  host=$1
  username_file=$2
  password_file=$3
  docker_directory=/tmp/docker
  trap 'rm -rf -- /tmp/docker' EXIT
  mkdir -p "$docker_directory/certs.d/$host"
  cp /identity/ca.pem "$docker_directory/certs.d/$host/ca.crt"
  cp /identity/registry-client.crt "$docker_directory/certs.d/$host/client.cert"
  cp /identity/registry-client.key "$docker_directory/certs.d/$host/client.key"
  [ -f "$docker_directory/config.json" ] || printf '{}\n' >"$docker_directory/config.json"
  jq --arg host "$host" --rawfile user "$username_file" --rawfile pass "$password_file" '
    .auths[$host] = {auth: ((($user|gsub("[\r\n]";"")) + ":" +
      ($pass|gsub("[\r\n]";""))) | @base64)}
  ' "$docker_directory/config.json" >"$docker_directory/config.next.json"
  mv "$docker_directory/config.next.json" "$docker_directory/config.json"
  export DOCKER_CONFIG=$docker_directory
  export REGCTL_CONFIG="$docker_directory/regctl.json"
  [ -f "$REGCTL_CONFIG" ] || printf '{"version":1,"hosts":{}}\n' >"$REGCTL_CONFIG"
  jq --arg host "$host" --rawfile ca /identity/ca.pem \
    --rawfile cert /identity/registry-client.crt --rawfile key /identity/registry-client.key \
    --rawfile user "$username_file" --rawfile pass "$password_file" '
      .hosts[$host] = {tls:"enabled",regcert:$ca,clientCert:$cert,clientKey:$key,
        user:($user|gsub("[\r\n]";"")),pass:($pass|gsub("[\r\n]";""))}
    ' "$REGCTL_CONFIG" >"$docker_directory/regctl.next.json"
  mv "$docker_directory/regctl.next.json" "$REGCTL_CONFIG"
}

write_syft_registry_config() {
  host=$1
  username_file=$2
  password_file=$3
  jq -n --arg authority "$host" --rawfile username "$username_file" \
    --rawfile password "$password_file" '
      {
        "check-for-app-update": false,
        parallelism: 1,
        registry: {
          "ca-cert": "/identity/ca.pem",
          auth: [{
            authority: $authority,
            username: ($username | rtrimstr("\n") | rtrimstr("\r")),
            password: ($password | rtrimstr("\n") | rtrimstr("\r")),
            "tls-cert": "/identity/registry-client.crt",
            "tls-key": "/identity/registry-client.key"
          }]
        }
      }
    ' >/tmp/syft.json || fail "Syft registry configuration failed"
  chmod 0600 /tmp/syft.json
}

# Приложение использует те же изолированные задания, что и образы ролей.
# Отдельные поля, пути OCI и квитанции исключают смешение двух профилей.
application_claim() {
  jq -e '.profile == "APPLICATION"' "$1" >/dev/null 2>&1
}

application_hash() {
  sha256sum "$1" | awk '{print $1}'
}

load_application() {
  app_state=$1
  jq -e --arg run "$ADMISSION_RUN_ID" --argjson policy "$POLICY_REVISION" --arg hash "$POLICY_SHA256" '
    .work.receipt as $r |
    .profile == "APPLICATION" and .runId == $run and
    .work.attempt.workload_instance == $run and .work.attempt.lease.expires_at.seconds > now and
    .work.policy_revision == $policy and .work.policy_sha256 == $hash and
    $r.platform == "linux/amd64" and
    ($r.release_ref | test("^inv_[A-Za-z0-9_-]{8,88}$")) and
    ($r.manifest_digest | test("^sha256:[0-9a-f]{64}$")) and
    ($r.input_sha256 | test("^[0-9a-f]{64}$")) and
    (.work.builder_image | test("@sha256:[0-9a-f]{64}$")) and
    .work.attempt.release_ref == $r.release_ref and .work.attempt.input_sha256 == $r.input_sha256 and
    .work.staging_reference == ("kodex-image-registry-push.kodex-system.svc.cluster.local:5001/staging/applications@" + $r.manifest_digest)
  ' "$app_state" >/dev/null || fail "application claim rejected"
  image_digest=$(jq -er .work.receipt.manifest_digest "$app_state")
  app_input=$(jq -er .work.receipt.input_sha256 "$app_state")
  app_release=$(jq -er .work.receipt.release_ref "$app_state")
  staging_host=kodex-image-registry-staging-read.kodex-system.svc.cluster.local:5004
  subject_name="$staging_host/staging/applications"
  source_ref="$subject_name@$image_digest"
  app_evidence="${EVIDENCE_REPOSITORY%%/*}/evidence/application-admission"
}

verify_application_image() {
  regctl manifest get "$source_ref" --format raw-body >/work/application.index
  [ "sha256:$(application_hash /work/application.index)" = "$image_digest" ] || fail "application index mismatch"
  jq -e '
    .schemaVersion == 2 and .mediaType == "application/vnd.oci.image.index.v1+json" and
    (.manifests|length)==2 and
    ([.manifests[]|select(.platform.os=="linux" and .platform.architecture=="amd64" and (.platform.variant//"")=="")]|length)==1 and
    ([.manifests[]|select(.platform.os=="unknown" and .platform.architecture=="unknown")]|length)==1 and
    all(.manifests[]; .mediaType=="application/vnd.oci.image.manifest.v1+json" and (.digest|test("^sha256:[0-9a-f]{64}$")))
  ' /work/application.index >/dev/null || fail "application platform rejected"
  platform_digest=$(jq -er '.manifests[]|select(.platform.os=="linux")|.digest' /work/application.index)
  platform_ref="$subject_name@$platform_digest"
  regctl manifest get "$platform_ref" --format raw-body >/work/application.platform
  [ "sha256:$(application_hash /work/application.platform)" = "$platform_digest" ] &&
    jq -e '(.layers|length)==1 and .layers[0].mediaType=="application/vnd.oci.image.layer.v1.tar+gzip" and
      .layers[0].size>0 and .layers[0].size<=49938420 and .config.size<=131072' /work/application.platform >/dev/null ||
    fail "application layer rejected"
  regctl image inspect "$platform_ref" --format '{{json .Config}}' >/work/application.config
  jq -e --slurpfile state "$app_state" '
    $state[0].work as $w | .Cmd==["/app/server"] and (.Entrypoint // [])==[] and
    .WorkingDir=="/" and (.Volumes // {})=={} and
    .Labels["kodex.dev/application-input"]==$w.receipt.input_sha256 and
    .Labels["kodex.dev/application-source"]==$w.receipt.source_sha256 and
    .Labels["kodex.dev/application-recipe"]==$w.receipt.recipe_sha256 and
    .Labels["kodex.dev/policy-sha256"]==$w.policy_sha256
  ' /work/application.config >/dev/null || fail "application build labels mismatch"
  attestation=$(jq -er --arg image "$platform_digest" '.manifests[]|select(.platform.os=="unknown" and
    .annotations["vnd.docker.reference.digest"]==$image)|.digest' /work/application.index)
  regctl manifest get "$subject_name@$attestation" --format raw-body >/work/application.attestation
  [ "sha256:$(application_hash /work/application.attestation)" = "$attestation" ] || fail "application attestation mismatch"
  layer=$(jq -er 'select((.layers|length)==1 and .layers[0].mediaType=="application/vnd.in-toto+json" and .layers[0].size<=1048576)|
    .layers[0].digest|select(test("^sha256:[0-9a-f]{64}$"))' /work/application.attestation)
  regctl blob get "$source_ref" "$layer" >/work/application.provenance.json
  [ "sha256:$(application_hash /work/application.provenance.json)" = "$layer" ] || fail "application provenance changed"
  builder=$(jq -er .work.builder_image "$app_state")
  jq -e --arg image "${platform_digest#sha256:}" --arg base "${builder##*@sha256:}" --arg id "$EXPECTED_BUILDER_ID" --arg build "$EXPECTED_BUILD_TYPE" '
    (._type=="https://in-toto.io/Statement/v0.1" or ._type=="https://in-toto.io/Statement/v1") and
    .predicateType=="https://slsa.dev/provenance/v1" and (.subject|length)==1 and
    .subject[0].digest=={sha256:$image} and .predicate.runDetails.builder.id==$id and
    .predicate.buildDefinition.buildType==$build and
    (.predicate.buildDefinition.resolvedDependencies|length)==1 and
    .predicate.buildDefinition.resolvedDependencies[0].digest=={sha256:$base}
  ' /work/application.provenance.json >/dev/null || fail "application SLSA verification failed"
  jq -jr --arg id "$EXPECTED_BUILDER_ID" --arg build "$EXPECTED_BUILD_TYPE" '
    .work.receipt | [.input_sha256,.source_sha256,.recipe_sha256,.manifest_digest,$id,$build]|join("\n")
  ' "$app_state" >/work/application.binding
  [ "$(application_hash /work/application.binding)" = "$(jq -er .work.receipt.provenance_sha256 "$app_state")" ] ||
    fail "application provenance binding changed"
}

application_verdict() {
  jq -e --argjson revision "$POLICY_REVISION" --arg policy "$POLICY_SHA256" '
    .kodexPolicy.policyRevision==$revision and .kodexPolicy.policySHA256==$policy and
    (.kodexPolicy.blockingMatchCount|type=="number" and .>=0)
  ' /work/vulnerability.json >/dev/null || fail "application vulnerability policy mismatch"
  if jq -e '.kodexPolicy.blockingMatchCount==0' /work/vulnerability.json >/dev/null; then
    app_verdict=SUCCEEDED
  else
    app_verdict=REJECTED
  fi
}

application_statement() {
  application_verdict
  jq -jc --arg verdict "$app_verdict" --arg signer "$(application_hash /identity/cosign.pub)" \
    --arg sbom "$(application_hash /work/sbom.json)" --arg vulnerability "$(application_hash /work/vulnerability.json)" '
    .work as $w | $w.receipt as $r |
    {releaseRef:$r.release_ref,inputSha256:$r.input_sha256,manifestDigest:$r.manifest_digest,platform:$r.platform,
     provenanceSha256:$r.provenance_sha256,sbomSha256:$sbom,vulnerabilitySha256:$vulnerability,
     policyRevision:$w.policy_revision,policySha256:$w.policy_sha256,signatureIdentity:$signer,verdict:$verdict}
  ' "$app_state" >"$1"
}

application_verify_signature() {
  application_statement /work/application.expected
  cmp -s /work/application.expected /work/application.json || fail "application signed bytes mismatch"
  cosign verify-blob --insecure-ignore-tlog --key /identity/cosign.pub \
    --bundle /work/application.sigstore.json /work/application.json >/dev/null ||
    fail "application signature verification failed"
}

application_evidence() {
  app_ref=$1
  app_file=/work/application.evidence.json
  app_files="application.json application.sigstore.json sbom.json vulnerability.json application.provenance.json"
  if [ "$admission_phase" = admit ]; then
    set -- --artifact-type application/vnd.kodex.application-admission.v1 --file-title --strip-dirs
    for part in $app_files; do
      [ "$(wc -c <"/work/$part")" -le 16777216 ] || fail "application evidence exceeds bound"
      set -- "$@" --file-media-type application/json --file "/work/$part"
    done
    if ! regctl manifest get "$app_ref" --format raw-body >"$app_file" 2>/dev/null; then
      regctl artifact put "$@" "$app_ref" >/dev/null || fail "application evidence export failed"
    fi
  fi
  regctl manifest get "$app_ref" --format raw-body >"$app_file"
  app_manifest="sha256:$(application_hash "$app_file")"
  if [ "$admission_phase" = promote ]; then
    [ "$app_manifest" = "${app_ref##*@}" ] || fail "application evidence digest mismatch"
  fi
  jq -e '(.layers|length)==5 and all(.layers[]; .size>0 and .size<=16777216 and
    .mediaType=="application/json" and (.digest|test("^sha256:[a-f0-9]{64}$")))' "$app_file" >/dev/null ||
    fail "application evidence manifest invalid"
  for part in $app_files; do
    blob=$(jq -er --arg part "$part" '.layers[]|select(.annotations["org.opencontainers.image.title"]==$part)|.digest' "$app_file")
    regctl blob get "$app_evidence@$app_manifest" "$blob" >"/work/$part.readback"
    [ "sha256:$(application_hash "/work/$part.readback")" = "$blob" ] || fail "application evidence readback mismatch"
    if [ "$admission_phase" = admit ]; then
      cmp -s "/work/$part" "/work/$part.readback" || fail "application evidence changed"
    else
      mv "/work/$part.readback" "/work/$part"
    fi
  done
}

admit_application() {
  image-admission-bridge application-renew
  load_application /work/owner-claim.json
  application_verify_signature
  login_registry "${app_evidence%%/*}" /identity/evidence.username /identity/evidence.password
  application_evidence "$app_evidence:application-$app_release"
  image-admission-bridge application-record
  write_marker admission.complete
}

promote_application() {
  load_application /work/owner-promotion.json
  login_registry "${app_evidence%%/*}" /identity/evidence.username /identity/evidence.password
  evidence_digest=$(jq -er '.work.receipt.admission_manifest_digest|select(test("^sha256:[a-f0-9]{64}$"))' "$app_state")
  application_evidence "$app_evidence@$evidence_digest"
  application_verify_signature
  [ "$app_verdict" = SUCCEEDED ] && [ "$(application_hash /work/application.json)" = "$(jq -er .work.receipt.admission_sha256 "$app_state")" ] &&
    [ "$(application_hash /work/application.sigstore.json)" = "$(jq -er .work.receipt.signature_sha256 "$app_state")" ] ||
    fail "application release rejected"
  login_registry "$staging_host" /identity/staging.username /identity/staging.password
  verify_application_image
  promotion_host=${PROMOTION_REPOSITORY%%/*}
  destination="$promotion_host/kodex/applications"
  destination_tag="$destination:application-$app_input"
  login_registry "$promotion_host" /identity/promotion.username /identity/promotion.password
  image-admission-bridge application-authorize
  if current_digest=$(regctl image digest "$destination_tag" 2>/dev/null); then
    [ "$current_digest" = "$image_digest" ] || fail "immutable application tag changed"
  else
    regctl image copy "$source_ref" "$destination_tag"
  fi
  regctl manifest get "$destination@$image_digest" --format raw-body >/work/promotion.image-manifest.json
  [ "sha256:$(application_hash /work/promotion.image-manifest.json)" = "$image_digest" ] || fail "application promotion readback mismatch"
  image-admission-bridge application-promoted
}

verify_image_and_provenance() {
  regctl manifest get "$source_ref" --format raw-body >/work/image-index.json
  jq -e '.manifests | type == "array" and length >= 2' /work/image-index.json >/dev/null ||
    fail "staging image is not an attested OCI index"
  jq -r '.manifests[] | select(.platform.os != "unknown" and .platform.architecture != "unknown") |
    .platform.os + "/" + .platform.architecture +
      (if (.platform.variant // "") == "" then "" else "/" + .platform.variant end)' \
    /work/image-index.json | sort -u >/work/actual-platforms
  cmp -s /work/expected-platforms /work/actual-platforms || fail "image platform set mismatch"
  jq -r '.manifests[] | select(.platform.os != "unknown" and .platform.architecture != "unknown") |
    .digest' \
    /work/image-index.json >/work/platform-manifests
  : >/work/native-provenance.jsonl
  : >/work/tool-inventory.jsonl
  while IFS= read -r platform_digest; do
    echo "$platform_digest" | grep -Eq '^sha256:[a-f0-9]{64}$' || fail "platform manifest digest is invalid"
    platform_ref="${subject_name}@${platform_digest}"
    regctl image inspect "$platform_ref" --format '{{json .Config.Labels}}' >/work/labels.json
    regctl image inspect "$platform_ref" --format '{{json .Config}}' >/work/image-config.json
    jq -e --arg spec "$spec_sha256" --arg immutable "$immutable_build_sha256" \
      --arg source "$source_sha256" --arg context "$context_sha256" --arg base "$base_image_digest" \
      --arg builder "$builder_sha256" --arg frontend "$frontend_sha256" --arg toolchain "$toolchain_sha256" \
      --arg policy "$POLICY_REVISION" --arg policy_sha "$POLICY_SHA256" --arg runtime "$runtime_contract_sha256" '
      ."kodex.dev/spec-sha256" == $spec and
      ."kodex.dev/immutable-build-sha256" == $immutable and
      ."kodex.dev/source-sha256" == $source and
      ."kodex.dev/context-sha256" == $context and
      ."kodex.dev/base-image-digest" == $base and
      ."kodex.dev/builder-sha256" == $builder and
      ."kodex.dev/frontend-sha256" == $frontend and
      ."kodex.dev/toolchain-sha256" == $toolchain and
      ."kodex.dev/policy-revision" == $policy and
      ."kodex.dev/policy-sha256" == $policy_sha and
      ."kodex.dev/runtime-contract-sha256" == $runtime
    ' /work/labels.json >/dev/null || fail "build labels mismatch"
    verify_runtime_config /work/image-config.json
    [ "$(jq --arg image "$platform_digest" '[.manifests[] |
      select(.platform.os == "unknown" and .platform.architecture == "unknown") |
      select(.annotations["vnd.docker.reference.digest"] == $image)] | length' /work/image-index.json)" = 1 ] ||
      fail "native provenance manifest cardinality mismatch"
    attestation_digest=$(jq -er --arg image "$platform_digest" '.manifests[] |
      select(.platform.os == "unknown" and .platform.architecture == "unknown") |
      select(.annotations["vnd.docker.reference.digest"] == $image) | .digest' /work/image-index.json)
    regctl manifest get "${subject_name}@${attestation_digest}" --format raw-body >/work/provenance-manifest.json
    [ "$(jq '[.layers[] | select(.mediaType == "application/vnd.in-toto+json")] | length' \
      /work/provenance-manifest.json)" = 1 ] || fail "native provenance layer cardinality mismatch"
    provenance_layer=$(jq -er '.layers[] | select(.mediaType == "application/vnd.in-toto+json") | .digest' \
      /work/provenance-manifest.json)
    regctl blob get "$source_ref" "$provenance_layer" >/work/provenance.statement.json
    jq -e --arg image "${platform_digest#sha256:}" --arg base "${base_image_digest#sha256:}" \
      --arg frontend "$frontend_sha256" --arg builder_id "$EXPECTED_BUILDER_ID" \
      --arg build_type "$EXPECTED_BUILD_TYPE" -f /opt/kodex/provenance-policy.jq \
      /work/provenance.statement.json >/dev/null || fail "native provenance binding mismatch"
    jq -c . /work/provenance.statement.json >>/work/native-provenance.jsonl
    # Читается ровно server-owned final path из exact platform manifest, не tag.
    regctl image get-file "$platform_ref" /usr/share/kodex/tool-inventory.json 2>/dev/null |
      image-tool-inventory-validator capture-manifest >/work/tool-manifest.json || fail "image tool manifest is invalid"
    platform_name=$(jq -er --arg digest "$platform_digest" '.manifests[] | select(.digest == $digest) |
      .platform.os + "/" + .platform.architecture' /work/image-index.json)
    jq -e --arg spec "$spec_sha256" --arg immutable "$immutable_build_sha256" \
      --arg runtime "$runtime_contract_sha256" --arg platform "$platform_name" '
      .specSHA256 == $spec and .immutableBuildSHA256 == $immutable and
      .runtimeContractSHA256 == $runtime and .platform == $platform
    ' /work/tool-manifest.json >/dev/null || fail "image tool manifest binding mismatch"
    jq -e --slurpfile claim /work/owner-claim.json '
      . as $manifest | ($claim[0].declaredTools | type == "array" and length <= 128) and
      all($claim[0].declaredTools[]; . as $tool |
        any($manifest.tools[]; (.path | split("/") | last) == $tool.name and .version == $tool.version and
          .sha256 == $tool.sha256 and .status == "VERIFIED"))
    ' /work/tool-manifest.json >/dev/null || fail "declared image tool probe failed"
    tool_manifest_sha256=$(sha256sum /work/tool-manifest.json | awk '{print $1}')
    jq -cn --arg digest "$platform_digest" --arg manifest_sha "$tool_manifest_sha256" \
      --slurpfile manifest /work/tool-manifest.json \
      '{platformDigest:$digest,manifestSHA256:$manifest_sha,manifest:$manifest[0]}' >>/work/tool-inventory.jsonl
  done </work/platform-manifests
  jq -sSjc . /work/native-provenance.jsonl >/work/native-provenance.json
  jq -Sjc -n --arg build_type "$EXPECTED_BUILD_TYPE" --arg builder_id "$EXPECTED_BUILDER_ID" \
    --arg immutable "$immutable_build_sha256" --arg manifest "$image_digest" \
    --argjson policy "$POLICY_REVISION" --arg policy_sha "$POLICY_SHA256" \
    --arg schema "kodex.dev/image-provenance-binding/v2" --arg spec "$spec_sha256" \
    --arg scope "$owner_scope_kind" --arg organization "$owner_organization_ref" --arg project "$owner_project_ref" \
    '{scopeKind:$scope,organizationRef:$organization,projectRef:$project,
      buildType:$build_type,builderId:$builder_id,immutableBuildSHA256:$immutable,
      manifestDigest:$manifest,policyRevision:$policy,policySHA256:$policy_sha,
      schema:$schema,specSHA256:$spec}' >/work/provenance.binding.json
  cp /work/provenance.binding.json /work/provenance.json
  sha256sum /work/provenance.binding.json | awk '{print $1}' >/work/provenance.sha256
  [ "$(cat /work/provenance.sha256)" = "$expected_provenance_sha256" ] || fail "owner provenance digest mismatch"
  jq -sc --arg image "$image_digest" --arg provenance "$expected_provenance_sha256" \
    '{schema:"kodex.dev/image-tool-inventory-binding/v1",imageDigest:$image,provenanceSHA256:$provenance,platforms:.}' \
    /work/tool-inventory.jsonl >/work/tool-inventory.json
  image-tool-inventory-validator inventory </work/tool-inventory.json || fail "image tool inventory is invalid"
  sha256sum /work/tool-inventory.json | awk '{print $1}' >/work/tool-inventory.sha256
}

if [ "${1:-}" = validate-runtime-config ]; then
  [ "$#" -eq 2 ] && [ -r "$2" ] || fail "runtime config fixture is invalid"
  verify_runtime_config "$2"
  exit 0
fi

if [ "${1:-}" = validate-evidence-recovery ]; then
  [ "$#" -eq 14 ] || fail "evidence recovery fixture is invalid"
  owner_scope_kind=${12}
  owner_organization_ref=${13}
  owner_project_ref=${14}
  artifact_id=$2
  image_digest=$3
  promotion_receipt=$4
  evidence_reference=$5
  evidence_manifest=$6
  expected_manifest_digest=$7
  expected_policy_revision=$8
  expected_policy_sha256=$9
  required_verdict=${10}
  evidence_directory=${11}
  verify_evidence_manifest "$evidence_manifest" "$expected_manifest_digest" "$artifact_id" "$image_digest" \
    "$expected_policy_revision" "$expected_policy_sha256"
  restore_evidence_entries "$evidence_reference" "$evidence_manifest" "$evidence_directory"
  verify_recovered_evidence "$evidence_directory" "$evidence_manifest" "$expected_manifest_digest" \
    "$artifact_id" "$image_digest" "$promotion_receipt" "$expected_policy_revision" \
    "$expected_policy_sha256" "$required_verdict"
  exit 0
fi

if [ "${1:-}" = validate-evidence ]; then
  [ "$#" -eq 13 ] || fail "evidence fixture is invalid"
  owner_scope_kind=${11}
  owner_organization_ref=${12}
  owner_project_ref=${13}
  artifact_id=$2
  image_digest=$3
  promotion_receipt=$4
  evidence_directory=$5
  evidence_manifest=$6
  expected_manifest_digest=$7
  expected_policy_revision=$8
  expected_policy_sha256=$9
  required_verdict=${10}
  verify_recovered_evidence "$evidence_directory" "$evidence_manifest" "$expected_manifest_digest" \
    "$artifact_id" "$image_digest" "$promotion_receipt" "$expected_policy_revision" \
    "$expected_policy_sha256" "$required_verdict"
  exit 0
fi

require_policy

[ "$#" -eq 1 ] || { [ "$#" -eq 2 ] && [ "$admission_phase" = admit ]; } ||
  fail "invalid admission phase arguments"

case "${1:-}" in
  claim)
    claim_admission
    if application_claim /work/owner-claim.json; then
      load_application /work/owner-claim.json
      write_marker claim.complete
      exit 0
    fi
    load_owner_claim
    recover_risk_source
    write_marker claim.complete
    ;;
  scan)
    wait_for_marker claim.complete
    if application_claim /work/owner-claim.json; then
      load_application /work/owner-claim.json
      risk_acceptance_sha256=
    else
      load_owner_claim
    fi
    login_registry "$staging_host" /identity/username /identity/password
    [ "$(regctl image digest "$source_ref")" = "$image_digest" ] || fail "staging digest mismatch"
    printf '%s\n' 'Image admission verification started' >&2
    if application_claim /work/owner-claim.json; then
      verify_application_image
    else
      verify_image_and_provenance
    fi
    printf '%s\n' 'Image admission verification completed' >&2
    if [ "$risk_acceptance_sha256" = "" ]; then
    write_syft_registry_config "$staging_host" /identity/username /identity/password
    printf '%s\n' 'Image admission SBOM scan started' >&2
    /bin/sh /opt/kodex/scan-memory-budget.sh /opt/kodex/scan-go-memory-limit-mib \
      /sys/fs/cgroup/memory.max syft --config /tmp/syft.json --from registry "$source_ref" \
      -o spdx-json=/work/sbom.json || fail "SBOM generation failed"
    compact_evidence_json /work/sbom.json
    printf '%s\n' 'Image admission vulnerability scan started' >&2
    GRYPE_CHECK_FOR_APP_UPDATE=false \
      /bin/sh /opt/kodex/scan-memory-budget.sh /opt/kodex/scan-go-memory-limit-mib \
      /sys/fs/cgroup/memory.max grype sbom:/work/sbom.json -o json >/work/vulnerability.raw.json ||
      fail "vulnerability scan failed"
    jq -e '.matches | type == "array"' /work/vulnerability.raw.json >/dev/null ||
      fail "vulnerability scan failed"
    jq --argjson policy_revision "$POLICY_REVISION" --arg policy_sha256 "$POLICY_SHA256" \
      -f /opt/kodex/vulnerability-policy.jq \
      /work/vulnerability.raw.json >/work/vulnerability.json ||
      fail "vulnerability policy evaluation failed"
    compact_evidence_json /work/vulnerability.json
    if application_claim /work/owner-claim.json; then
      application_verdict
      write_marker scan.complete
      exit 0
    fi
    create_vulnerability_projection /work
    mv /work/vulnerability-report.next.json /work/vulnerability-report.json
    fi
    verify_vulnerability_report_for_claim /work
    verify_risk_report_binding /work
    if [ "$risk_acceptance_sha256" != "" ] ||
      jq -e '.blockingMatchCount == 0' /work/vulnerability-report.json >/dev/null; then
      printf '%s\n' ACCEPTED >/work/verdict
    else
      printf '%s\n' REJECTED >/work/verdict
    fi
    sha256sum /work/sbom.json | awk '{print $1}' >/work/sbom.sha256
    sha256sum /work/vulnerability.json | awk '{print $1}' >/work/vulnerability.sha256
    printf '%s' "$(sha256sum /work/vulnerability-report.json | awk '{print $1}')" \
      >/work/vulnerability-report.sha256
    write_marker scan.complete
    ;;
  sign)
    wait_for_marker scan.complete
    if application_claim /work/owner-claim.json; then
      load_application /work/owner-claim.json
      login_registry "$staging_host" /identity/username /identity/password
      verify_application_image
      application_statement /work/application.json
      prepare_offline_signing_config
      COSIGN_PASSWORD=$(cat /identity/cosign.password) cosign sign-blob --yes --key /identity/cosign.key \
        --signing-config /work/cosign-signing-config.json \
        --bundle /work/application.sigstore.json /work/application.json >/dev/null
      write_marker signature.complete
      exit 0
    fi
    load_owner_claim
    verify_current_report_verdict
    printf '%s\n' "$image_digest" >/work/image-digest.subject
    cp /identity/cosign.pub /work/cosign.pub
    if [ "$(cat /work/verdict)" = ACCEPTED ]; then
      login_registry "$staging_host" /identity/username /identity/password
      verify_image_and_provenance
      COSIGN_PASSWORD=$(cat /identity/cosign.password)
      export COSIGN_PASSWORD
      prepare_offline_signing_config
      printf '%s\n' "$image_digest" >/work/image-digest.subject
      cosign sign-blob --yes --key /identity/cosign.key \
        --signing-config /work/cosign-signing-config.json \
        --bundle /work/image-digest.sigstore.json /work/image-digest.subject >/dev/null
      for evidence in provenance native-provenance tool-inventory sbom vulnerability vulnerability-report; do
        cosign sign-blob --yes --key /identity/cosign.key \
          --signing-config /work/cosign-signing-config.json \
          --bundle "/work/$evidence.sigstore.json" "/work/$evidence.json" >/dev/null
      done
      if [ "$risk_acceptance_sha256" != "" ]; then
        cosign sign-blob --yes --key /identity/cosign.key \
          --signing-config /work/cosign-signing-config.json \
          --bundle /work/risk-acceptance.sigstore.json /work/risk-acceptance.json >/dev/null
      fi
    fi
    form_admission_receipt
    if [ "$(cat /work/verdict)" = ACCEPTED ]; then
      cosign sign-blob --yes --key /identity/cosign.key \
        --signing-config /work/cosign-signing-config.json \
        --bundle /work/admission.receipt.sigstore.json /work/admission.receipt.json >/dev/null
    fi
    for signature in image-digest provenance native-provenance tool-inventory sbom vulnerability \
      vulnerability-report risk-acceptance admission.receipt; do
      [ -f "/work/$signature.sigstore.json" ] || : >"/work/$signature.sigstore.json"
    done
    write_marker signature.complete
    ;;
  admit)
    if [ "$#" -eq 2 ]; then
      case "$2" in
        SCAN_PREDECESSOR_FAILED|SIGN_PREDECESSOR_FAILED|ADMIT_PREDECESSOR_FAILED) ;;
        *) fail "invalid failed admission predecessor" ;;
      esac
      wait_for_marker claim.complete
      # Любой технический отказ закрывает attempt специализированным Fail RPC.
      # Неполный scan/sign не создаёт выдуманного REJECTED evidence.
      record_owner_failure ADMISSION_WORKER_FAILED || exit 1
      exit 0
    else
      wait_for_marker signature.complete
      if application_claim /work/owner-claim.json; then
        admit_application
        exit 0
      fi
      load_owner_claim
    fi
    verdict=$(cat /work/verdict)
    signature_identity=not-applicable-rejected
    if [ "$verdict" = ACCEPTED ]; then
      login_registry "$staging_host" /identity/username /identity/password
      cosign verify-blob --insecure-ignore-tlog --key /identity/cosign.pub \
        --bundle /work/image-digest.sigstore.json /work/image-digest.subject \
        >/work/signature-verification.json
      for evidence in provenance native-provenance tool-inventory sbom vulnerability vulnerability-report admission.receipt; do
        cosign verify-blob --insecure-ignore-tlog --key /identity/cosign.pub \
          --bundle "/work/$evidence.sigstore.json" "/work/$evidence.json" \
          >"/work/$evidence-verification.json"
      done
      if [ "$risk_acceptance_sha256" != "" ]; then
        cosign verify-blob --insecure-ignore-tlog --key /identity/cosign.pub \
          --bundle /work/risk-acceptance.sigstore.json /work/risk-acceptance.json \
          >/dev/null || fail "risk acceptance signature verification failed"
      fi
      signature_identity=$(sha256sum /identity/cosign.pub | awk '{print $1}')
    fi
    # Подписанный receipt уже создан signer identity; admit его не переписывает.
    verify_current_report_verdict
    [ "$(sha256sum /work/admission.receipt.json | awk '{print $1}')" = "$(cat /work/admission.receipt.sha256)" ] ||
      fail "signed admission receipt changed"
    jq -e --slurpfile claim /work/owner-claim.json --arg signature "$signature_identity" \
      --arg projection "$(cat /work/vulnerability-report.sha256)" --arg risk "$risk_acceptance_sha256" '
      $claim[0] as $c |
      .version == "v3" and .artifactId == $c.artifactId and .imageDigest == $c.manifestDigest and
      .admissionAttemptRef == $c.admissionAttemptRef and .admissionAttempt == $c.admissionAttempt and
      .fence == $c.fence and .signatureIdentity == $signature and
      .vulnerabilityReportProjectionSHA256 == $projection and .riskAcceptanceSHA256 == $risk
    ' /work/admission.receipt.json >/dev/null || fail "signed admission receipt claim mismatch"
    prepare_evidence_chunks /work
    evidence_total=0
    while IFS='|' read -r evidence_file evidence_media_type; do
      evidence_size=$(wc -c <"/work/$evidence_file" | tr -d ' ')
      [ "$evidence_size" -le 16777216 ] || fail "admission evidence entry exceeds bound"
      evidence_total=$((evidence_total + evidence_size))
      [ "$evidence_total" -le 67108864 ] || fail "admission evidence exceeds bound"
    done <<EOF
$(evidence_entries)
EOF
    evidence_host=${EVIDENCE_REPOSITORY%%/*}
    evidence_tag="${EVIDENCE_REPOSITORY}:attempt-${admission_attempt_ref}"
    login_registry "$evidence_host" /identity/evidence.username /identity/evidence.password
    publish_or_verify_evidence "$evidence_tag" /work/admission.evidence-manifest.json
    evidence_manifest_digest="sha256:$(sha256sum /work/admission.evidence-manifest.json | awk '{print $1}')"
    verify_recovered_evidence /work/evidence.readback /work/admission.evidence-manifest.json \
      "$evidence_manifest_digest" "$artifact_id" "$image_digest" \
      "$(cat /work/admission.receipt.sha256)" "$POLICY_REVISION" "$POLICY_SHA256" "$verdict"
    printf '%s\n' "$evidence_manifest_digest" >/work/admission.receipt-manifest.digest
    IMAGE_OWNER_SBOM_SHA256_FILE=/work/sbom.sha256 \
    IMAGE_OWNER_VULNERABILITY_SHA256_FILE=/work/vulnerability.sha256 \
    IMAGE_OWNER_VULNERABILITY_REPORT_JSON_FILE=/work/vulnerability-report.json \
    IMAGE_OWNER_VULNERABILITY_REPORT_PROJECTION_SHA256_FILE=/work/vulnerability-report.sha256 \
    IMAGE_OWNER_SIGNATURE_SHA256_FILE=/work/signature.sha256 \
    IMAGE_OWNER_ADMISSION_RECEIPT_SHA256_FILE=/work/admission.receipt.sha256 \
    IMAGE_OWNER_ADMISSION_RECEIPT_OCI_MANIFEST_DIGEST_FILE=/work/admission.receipt-manifest.digest \
    IMAGE_OWNER_TOOL_INVENTORY_FILE=/work/tool-inventory.json \
    IMAGE_OWNER_SIGNATURE_IDENTITY="$signature_identity" IMAGE_OWNER_VERDICT="$verdict" \
      image-admission-bridge record
    write_marker admission.complete
    emit_admission_diagnostic 2>/dev/null || printf '%s\n' '{"event":"IMAGE_ADMISSION_DIAGNOSTIC_UNAVAILABLE"}'
    ;;
  promote)
    claim_promotion
    if application_claim /work/owner-promotion.json; then
      promote_application
      exit 0
    fi
    load_promotion_claim
    promotion_host=${PROMOTION_REPOSITORY%%/*}
    destination_tag="${PROMOTION_REPOSITORY}:artifact-${artifact_id}"
    promoted_evidence_tag="${PROMOTION_EVIDENCE_REPOSITORY}:receipt-${promotion_receipt}"
    promotion_reference="${PROMOTION_REPOSITORY}@${image_digest}"
    promoted_reference="${PROMOTED_PULL_REPOSITORY}@${image_digest}"
    evidence_host=${EVIDENCE_REPOSITORY%%/*}
    evidence_reference="${EVIDENCE_REPOSITORY}@${staging_receipt_manifest_digest}"
    login_registry "$evidence_host" /identity/evidence.username /identity/evidence.password
    regctl manifest get "$evidence_reference" --format raw-body >/work/admission.evidence-manifest.json
    verify_evidence_manifest /work/admission.evidence-manifest.json "$staging_receipt_manifest_digest" \
      "$artifact_id" "$image_digest" "$POLICY_REVISION" "$POLICY_SHA256"
    restore_evidence_entries "$evidence_reference" /work/admission.evidence-manifest.json /work/evidence
    verify_recovered_evidence /work/evidence /work/admission.evidence-manifest.json \
      "$staging_receipt_manifest_digest" "$artifact_id" "$image_digest" "$promotion_receipt" \
      "$POLICY_REVISION" "$POLICY_SHA256" ACCEPTED
    login_registry "$staging_host" /identity/staging.username /identity/staging.password
    # Owner проверяет expiry/revocation/fence до первой pull-visible копии.
    image-admission-bridge authorize-promotion
    load_promotion_claim
    jq -e '(.authorizationToken | type == "string" and length > 0) and
      (.authorizationExpiresAt | type == "string" and length > 0) and (.claim == "")' \
      /work/owner-promotion.json >/dev/null || fail "owner promotion authorization is invalid"
    login_registry "$promotion_host" /identity/promotion.username /identity/promotion.password
    if current_digest=$(regctl image digest "$destination_tag" 2>/dev/null); then
      [ "$current_digest" = "$image_digest" ] || fail "immutable promotion tag already points to another digest"
    else
      regctl image copy "$source_ref" "$destination_tag"
    fi
    [ "$(regctl image digest "$promotion_reference")" = "$image_digest" ] || fail "promotion readback mismatch"
    regctl manifest get "$promotion_reference" --format raw-body >/work/promotion.image-manifest.json
    if promoted_evidence_digest=$(regctl image digest "$promoted_evidence_tag" 2>/dev/null); then
      [ "$promoted_evidence_digest" = "$staging_receipt_manifest_digest" ] ||
        fail "immutable promoted evidence tag already points to another manifest"
    else
      regctl image copy "$evidence_reference" "$promoted_evidence_tag"
    fi
    regctl manifest get "${PROMOTION_EVIDENCE_REPOSITORY}@${staging_receipt_manifest_digest}" \
      --format raw-body >/work/promoted.admission.evidence-manifest.json
    image_manifest_sha256=$(sha256sum /work/promotion.image-manifest.json | awk '{print $1}')
    promoted_evidence_manifest_digest="sha256:$(sha256sum /work/promoted.admission.evidence-manifest.json | awk '{print $1}')"
    [ "$promoted_evidence_manifest_digest" = "$staging_receipt_manifest_digest" ] ||
      fail "promoted admission evidence manifest digest mismatch"
    jq -Sjc -n --arg image "$image_digest" --arg image_manifest "$image_manifest_sha256" \
      --arg receipt "$promotion_receipt" --arg staging_receipt_manifest "$staging_receipt_manifest_digest" \
      --arg promoted_evidence_manifest "$promoted_evidence_manifest_digest" \
      '{imageManifestDigest:$image,imageManifestSHA256:$image_manifest,
        admissionReceiptSHA256:$receipt,stagingAdmissionReceiptManifestDigest:$staging_receipt_manifest,
        promotedAdmissionEvidenceManifestDigest:$promoted_evidence_manifest}' \
      >/work/promotion.readback.json
    sha256sum /work/promotion.readback.json | awk '{print $1}' >/work/promotion.readback.sha256
    IMAGE_OWNER_PROMOTED_REFERENCE="$promoted_reference" \
    IMAGE_OWNER_PROMOTION_READBACK_SHA256_FILE=/work/promotion.readback.sha256 \
      image-admission-bridge complete
    printf 'promoted image digest: %s\n' "$image_digest"
    ;;
  *) fail "unknown admission phase" ;;
esac
