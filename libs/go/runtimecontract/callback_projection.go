package runtimecontract

import "encoding/json"

// ProjectionIdentity returns fresh public execution pins for each of the immutable runtime views.
// The pins describe an execution and never replace the owner's lease and grant checks.
// ProjectionIdentity возвращает свежий набор публичных привязок исполнения для неизменяемых представлений runtime.
// Эти привязки описывают исполнение и не заменяют проверки аренды и прав у владельца.
func (input RunnerInput) ProjectionIdentity() map[string]any {
	return map[string]any{
		"organization_ref": input.OrganizationRef, "project_ref": input.ProjectRef, "run_ref": input.RunRef, "node_ref": input.NodeRef,
		"session_ref": input.SessionRef, "turn_ref": input.TurnRef, "attempt": input.Attempt,
		"runtime_revision_ref": input.RuntimeRevisionRef, "runtime_revision_version": input.RuntimeRevisionVersion,
		"runtime_revision_digest": input.RuntimeRevisionDigest, "input_digest": input.InputDigest,
	}
}

// CallbackProjection renders the exact public callback document mounted by the controller.
// Only a broker-confirmed gateway key on a single turn permits the optional shutdown hint.
// It is excluded from callback authority and has no effect on existing execution digests.
// CallbackProjection формирует точный публичный документ callback, монтируемый контроллером.
// Только подтверждённый брокером ключ шлюза для одного хода допускает признак быстрого завершения.
// Признак не входит в полномочия callback и не меняет существующие дайджесты исполнения.
func (input RunnerInput) CallbackProjection(gatewayAPIKeyConfirmed bool) ([]byte, error) {
	document := map[string]any{
		"identity": input.ProjectionIdentity(), "binding_digest": input.ExecutionBindingDigest,
		"url": input.CallbackURL, "tls_server_name": input.CallbackTLS.ServerName,
	}
	if gatewayAPIKeyConfirmed && input.Mode == RunnerModeTurn {
		document["gateway_api_key_confirmed"] = true
	}
	return json.Marshal(document)
}
