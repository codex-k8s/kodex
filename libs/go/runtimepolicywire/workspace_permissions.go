package runtimepolicywire

import (
	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// WorkspacePermissionsFromProto distinguishes an absent policy from explicit denials and
// rejects incomplete sets, including a missing bit that would otherwise read as false.
// WorkspacePermissionsFromProto различает отсутствие политики и явные запреты, отклоняет
// неполный набор, включая пропущенное поле, которое иначе читалось бы как false.
func WorkspacePermissionsFromProto(p *controlplanev1.RuntimeWorkspacePermissions) (*runtimecontract.RuntimeWorkspacePermissions, bool) {
	if p == nil {
		return nil, true
	}
	if p.Read == nil || p.Create == nil || p.Update == nil || p.Remove == nil || p.PublishFiles == nil || p.PublishFolders == nil {
		return nil, false
	}
	return &runtimecontract.RuntimeWorkspacePermissions{Read: p.GetRead(), Create: p.GetCreate(), Update: p.GetUpdate(), Remove: p.GetRemove(), PublishFiles: p.GetPublishFiles(), PublishFolders: p.GetPublishFolders()}, true
}

// WorkspacePermissionsToProto copies every presence bit without sharing mutable policy fields.
// WorkspacePermissionsToProto копирует все поля с признаками присутствия без общих указателей.
func WorkspacePermissionsToProto(input *runtimecontract.RuntimeWorkspacePermissions) *controlplanev1.RuntimeWorkspacePermissions {
	if input == nil {
		return nil
	}
	p := *input
	return &controlplanev1.RuntimeWorkspacePermissions{Read: &p.Read, Create: &p.Create, Update: &p.Update, Remove: &p.Remove, PublishFiles: &p.PublishFiles, PublishFolders: &p.PublishFolders}
}
