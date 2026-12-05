package httptransport

import (
	"strings"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// managedGitSourceView validates Git source metadata only for supported configuration kinds,
// including provider/location, state/failure consistency and complete accepted
// commit/content/revision/time pins. UI ownership must correspond to DETACHED; no source
// synchronization or write is performed.
// managedGitSourceView проверяет Git source metadata только поддерживаемых видов конфигурации,
// включая provider/location, согласованность state/failure и полные принятые
// commit/content/revision/time pins. UI владение соответствует DETACHED; синхронизация и запись
// источника не выполняются.
func managedGitSourceView(configuration *cp.ManagedConfigurationSet) (*generated.ManagedConfigurationGitSource, error) {
	value := configuration.GetGitSource()
	if value == nil {
		return nil, nil
	}
	if (configuration.GetKind() != cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_ROLE_IMAGE && configuration.GetKind() != cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_INTEGRATION_DEFINITION) ||
		!opaqueHTTPReference.MatchString(value.Ref) || !opaqueHTTPReference.MatchString(value.ConnectionRef) || !validManagedVersion(value.Version) || !validManagedVersion(value.Generation) ||
		!validGitSourceLocation(value.RepositoryRef, value.RefName, value.Path) || (value.ProviderKey != "github" && value.ProviderKey != "gitlab") {
		return nil, errManagedConfigurationShape
	}
	switch value.State {
	case cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_QUEUED,
		cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_CLAIMED,
		cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_READY,
		cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_SYNC_BLOCKED,
		cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_DETACHED,
		cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_PREVIEW_READY:
	default:
		return nil, errManagedConfigurationShape
	}
	detached := value.State == cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_DETACHED
	previewOnly := value.PreviewConfigurationVersion > 0
	if (configuration.ManagedBy == cp.ManagedConfigurationOwner_MANAGED_CONFIGURATION_OWNER_UI) != (detached || previewOnly) ||
		!detached && !previewOnly && (configuration.Source != value.Ref || configuration.SourceRevision != value.AcceptedCommitSha) ||
		value.PreviewConfigurationVersion < 0 ||
		previewOnly && (detached || value.State == cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_READY ||
			configuration.Kind != cp.ManagedConfigurationKind_MANAGED_CONFIGURATION_KIND_INTEGRATION_DEFINITION ||
			!validIntegrationGitCommit(value.RefName) || value.PreviewConfigurationVersion > configuration.Version) {
		return nil, errManagedConfigurationShape
	}
	result := &generated.ManagedConfigurationGitSource{Ref: value.Ref, Version: value.Version, Generation: value.Generation, ConnectionRef: value.ConnectionRef,
		ProviderKey: generated.ManagedConfigurationGitSourceProviderKey(value.ProviderKey), RepositoryRef: value.RepositoryRef, RefName: value.RefName, Path: value.Path,
		State: generated.ManagedConfigurationGitSourceState(strings.TrimPrefix(value.State.String(), "MANAGED_CONFIGURATION_SOURCE_STATE_"))}
	if previewOnly {
		result.PreviewConfigurationVersion = &value.PreviewConfigurationVersion
	}
	if value.State == cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_PREVIEW_READY {
		if !previewOnly {
			return nil, errManagedConfigurationShape
		}
		preview, err := integrationGitSourcePreviewView(value)
		if err != nil {
			return nil, err
		}
		result.Preview = preview
	} else if value.GetPreview() != nil {
		return nil, errManagedConfigurationShape
	}
	blocked := value.State == cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_SYNC_BLOCKED
	if blocked {
		if value.FailureCode < cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_UNAVAILABLE || value.FailureCode > cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_RESPONSE_INVALID {
			return nil, errManagedConfigurationShape
		}
		failure := generated.ManagedConfigurationGitSourceFailureCode(strings.TrimPrefix(value.FailureCode.String(), "MANAGED_CONFIGURATION_SOURCE_FAILURE_"))
		result.FailureCode = &failure
	} else if value.FailureCode != cp.ManagedConfigurationSourceFailure_MANAGED_CONFIGURATION_SOURCE_FAILURE_UNSPECIFIED {
		return nil, errManagedConfigurationShape
	}
	hasPin := value.AcceptedCommitSha != "" || value.AcceptedContentSha256 != "" || value.AcceptedRevisionRef != "" || value.SyncedAt != nil
	if hasPin {
		if previewOnly {
			return nil, errManagedConfigurationShape
		}
		commit := value.AcceptedCommitSha
		if (len(commit) != 40 && len(commit) != 64) || strings.Trim(commit, "0123456789abcdef") != "" || !validManagedDigest(value.AcceptedContentSha256) ||
			!opaqueHTTPReference.MatchString(value.AcceptedRevisionRef) || value.SyncedAt == nil || value.SyncedAt.CheckValid() != nil {
			return nil, errManagedConfigurationShape
		}
		result.AcceptedCommitSha = &value.AcceptedCommitSha
		result.AcceptedContentSha256 = &value.AcceptedContentSha256
		result.AcceptedRevisionRef = &value.AcceptedRevisionRef
		synced := value.SyncedAt.AsTime()
		result.SyncedAt = &synced
	} else if value.State == cp.ManagedConfigurationSourceState_MANAGED_CONFIGURATION_SOURCE_STATE_READY {
		return nil, errManagedConfigurationShape
	}
	return result, nil
}

// validIntegrationGitCommit accepts only the full lowercase SHA required by GitHub and GitLab preview work.
// validIntegrationGitCommit проверяет полный SHA в нижнем регистре для предпросмотра из GitHub и GitLab.
func validIntegrationGitCommit(value string) bool {
	return len(value) == 40 && strings.Trim(value, "0123456789abcdef") == ""
}

// integrationGitSourcePreviewView verifies the ready preview's committed source pin and maps only
// the typed safe projection. Manifest content and credential values have no DTO fields.
// integrationGitSourcePreviewView проверяет закреплённый источник готового предпросмотра и
// передаёт типизированную проекцию. В DTO нет полей для манифеста и значений реквизитов.
func integrationGitSourcePreviewView(source *cp.ManagedConfigurationGitSource) (*generated.IntegrationGitSourcePreview, error) {
	preview := source.GetPreview()
	if preview == nil || !opaqueHTTPReference.MatchString(preview.Ref) || !strings.HasPrefix(preview.Ref, "mcswork_") ||
		preview.CommitSha != source.RefName || !validManagedDigest(preview.RawContentSha256) || !validManagedDigest(preview.CanonicalContentSha256) ||
		preview.PackageKey == "" || preview.PackageVersion == "" || preview.CredentialKind == "" && preview.CredentialKey != "" {
		return nil, errManagedConfigurationShape
	}
	result := &generated.IntegrationGitSourcePreview{
		Ref: preview.Ref, CommitSha: preview.CommitSha, RawContentSha256: preview.RawContentSha256, CanonicalContentSha256: preview.CanonicalContentSha256,
		PackageKey: preview.PackageKey, PackageVersion: preview.PackageVersion,
		RequiredConfigurationFields: append([]string{}, preview.RequiredConfigurationFields...),
		Operations:                  make([]generated.IntegrationGitSourcePreviewOperation, 0, len(preview.Operations)),
	}
	if preview.CredentialKind != "" {
		result.CredentialKind = &preview.CredentialKind
	}
	if preview.CredentialKey != "" {
		result.CredentialKey = &preview.CredentialKey
	}
	for _, operation := range preview.Operations {
		if operation.GetKey() == "" || operation.GetRisk() == "" || operation.GetResourceScope() == "" {
			return nil, errManagedConfigurationShape
		}
		switch operation.ApprovalPolicy {
		case "NONE", "HUMAN_SCOPED", "HUMAN_EACH_EFFECT":
		default:
			return nil, errManagedConfigurationShape
		}
		result.Operations = append(result.Operations, generated.IntegrationGitSourcePreviewOperation{
			Key: operation.Key, Risk: operation.Risk, ResourceScope: operation.ResourceScope,
			ApprovalPolicy: generated.IntegrationGitSourcePreviewOperationApprovalPolicy(operation.ApprovalPolicy),
		})
	}
	return result, nil
}
