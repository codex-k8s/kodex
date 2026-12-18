package runtimepolicywire

import (
	"slices"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// WorkspacePackagesFromProto copies installer settings for subsequent policy normalization.
// WorkspacePackagesFromProto копирует настройки установки для последующей нормализации политики.
func WorkspacePackagesFromProto(p *controlplanev1.RuntimeWorkspacePackages) *runtimecontract.RuntimeWorkspacePackages {
	if p == nil {
		return nil
	}
	return &runtimecontract.RuntimeWorkspacePackages{Mode: p.Mode, PythonIndexURL: p.PythonIndexUrl, NodeRegistryURL: p.NodeRegistryUrl, ArtifactDomains: slices.Clone(p.ArtifactDomains)}
}

// WorkspacePackagesToProto preserves absent configurations without assigning public defaults.
// WorkspacePackagesToProto сохраняет отсутствие настроек без выдачи публичных адресов.
func WorkspacePackagesToProto(p *runtimecontract.RuntimeWorkspacePackages) *controlplanev1.RuntimeWorkspacePackages {
	if p == nil {
		return nil
	}
	return &controlplanev1.RuntimeWorkspacePackages{Mode: p.Mode, PythonIndexUrl: p.PythonIndexURL, NodeRegistryUrl: p.NodeRegistryURL, ArtifactDomains: slices.Clone(p.ArtifactDomains)}
}
