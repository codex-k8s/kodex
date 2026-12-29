// Fixture — metadata-only ответ fake PostgreSQL; native proof отдельно исполняет настоящий SQL.
export function serverWorkflowProof() {
 return {readOnly:'on',database:'control_plane',gooseVersion:20261026001000,tables:2,runtimeRoles:2,runtimeLogins:1,
 tableOwners:true,runtimeRolesUnprivileged:true,runtimeRead:true,runtimeMutationDenied:true,runtimeColumnMutationDenied:true,
 runtimeGrantOptionDenied:true,publicPrivilegesRevoked:true,ownerWrite:true,authorizationFunction:true,contextsEmpty:true,
 bundleTableOwner:'control_plane_owner',bundleNoBodyColumns:true,bundleForeignKeys:13,bundleDeferredForeignKeys:13,bundleGuard:true,
 serverWorkflowProfile:'SERVER_DAG_V1',schemaOwner:true,columns:true,constraints:true,indexes:true,triggers:true,
 functionSources:true,functionMetadata:true,functionACL:true,visibilitySource:true,retentionSource:true,runtimeColumnAccess:true,purgeGraphGuard:true,
 workflowColumns:9,workflowConstraints:6,workflowGuards:6,workflowHelpers:4,purgeNodes:105,purgeEdges:284,purgeBaselineEdges:283,
 purgeNodeFingerprint:'f51a0de25bd942a250997775617eeaee',purgeBaselineEdgeFingerprint:'be6e23d9e894687a69a19e9b5777ab09',purgeEdgeFingerprint:'6bf6ad76d8c7ae66e07f75ecf719fdd6'};
}

// Metadata-only fake доказывает CLI lifecycle; реальный SQL проверяется отдельной disposable native suite.
export function legacyReworkProof() {
 return {...serverWorkflowProof(),gooseVersion:20261026001100,legacyReworkProfile:'LEGACY_OWNER_REWORK_V1',
  legacyPurgeSource:true,legacyColumns:true,legacyForeignKeys:true,legacyConstraint:true,legacyIndexes:true,legacyTriggers:true,legacyFunctions:true,legacyColumnAccess:true,
  purgeEdges:286,purgeEdgeFingerprint:'c'.repeat(32),serverPurgeEdges:284,serverPurgeFingerprint:'6bf6ad76d8c7ae66e07f75ecf719fdd6'};
}

// Отдельная012 fake проверяет CLI lifecycle; actual schema исполняется в disposable PG.
export function workflowExceptionSchemaProof(version) { return {...legacyReworkProof(),gooseVersion:version}; }
export function workflowExceptionContextProof() {
 return {...workflowExceptionSchemaProof(20261026001200),workflowExceptionContextProfile:'SERVER_EXCEPTION_CONTEXT_V1',
  workflowContextFunctions:true,workflowContextExactFunctions:true};
}

// Полный013 fake нужен для CLI; реальные source/ACL/graph проверяются отдельной PostgreSQL suite.
export function workflowUpstreamReworkProof() {
 return {...workflowExceptionContextProof(),gooseVersion:20261026001300,purgeEdges:287,
  workflowUpstreamReworkProfile:'OWNER_APPROVED_UPSTREAM_V1',upstreamFunctions:true,upstreamExactFunctions:true,
  upstreamColumns:true,upstreamForeignKey:true,upstreamConstraint:true,upstreamIndex:true,upstreamTriggers:true,upstreamColumnAccess:true};
}

// Metadata-only fixture проверяет orchestration; реальная SQL schema проверяется native клонами.
export function reviewQAEvidenceProof() {
 return {...workflowUpstreamReworkProof(),readOnly:'on',database:'control_plane',gooseVersion:20261026001400,reviewQAEvidenceProfile:'GITHUB_REVIEW_QA_V1',
  reviewQAEvidenceSchemaOwner:true,reviewQAEvidenceExactFunctions:true,reviewQAEvidenceFunctionCount:8,reviewQAEvidenceFunctionSources:true,reviewQAEvidenceFunctionMetadata:true,reviewQAEvidenceFunctionACL:true,reviewQAEvidenceRuntimeRolesUnprivileged:true,
  reviewQAEvidenceTriggers:true,reviewQAEvidencePurgeGuard:true,purgeNodes:105,purgeEdges:287,purgeNodeFingerprint:'f51a0de25bd942a250997775617eeaee',purgeEdgeFingerprint:'d'.repeat(32)};
}

// Combined fixture проверяет только orchestration; реальные metadata исполняются native PostgreSQL suite.
export function workspaceVolumeSSHProof() {
 return {profile:'WORKSPACE_VOLUME_SSH_V1',readOnly:'on',gooseVersion:20261027000100,
  workspaceCatalog:true,checkpointCatalog:true,volumeCatalog:true,workspacePurgeGuard:true,
  purgeNodes:109,purgeEdges:303,purgeNodeFingerprint:'a'.repeat(32),purgeEdgeFingerprint:'b'.repeat(32),
  sshComposeProfile:'SSH_COMPOSE_V1',sshColumns:true,sshConstraints:true,sshFunctions:true,sshTriggers:true,sshRuntimeColumns:true,
  predecessorProjection:reviewQAEvidenceProof()};
}
