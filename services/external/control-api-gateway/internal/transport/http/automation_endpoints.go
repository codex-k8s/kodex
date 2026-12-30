package httptransport

import (
	"net/http"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// ListAutomationRules binds the verified project to the dedicated GET /rules operation.
// ListAutomationRules связывает проверенный проект с отдельной операцией GET /rules.
func (server *Server) ListAutomationRules(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, params generated.ListAutomationRulesParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	response, err := server.control.Query.ListAutomationRules(r.Context(), &cp.ListAutomationRulesRequest{ProjectRef: projectRef, Page: page(params.PageSize, params.PageToken), Query: stringValue(params.Query), State: stringValue(params.State)})
	writeRPCResult(w, http.StatusOK, response, err, "", "rules")
}

// GetAutomationRule binds the verified project to the dedicated GET /rules/{rule} operation.
// GetAutomationRule связывает проверенный проект с отдельной операцией GET /rules/{rule}.
func (server *Server) GetAutomationRule(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, ruleRef generated.AutomationRuleRef) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	response, err := server.control.Query.GetAutomationRule(r.Context(), &cp.GetAutomationRuleRequest{ProjectRef: projectRef, RuleRef: ruleRef})
	writeRPCResult(w, http.StatusOK, response, err, "rule", "")
}

// ListAutomationRevisions binds the verified project to the dedicated GET /rules/{rule}/revisions operation.
// ListAutomationRevisions связывает проверенный проект с отдельной операцией GET /rules/{rule}/revisions.
func (server *Server) ListAutomationRevisions(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, ruleRef generated.AutomationRuleRef, params generated.ListAutomationRevisionsParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	response, err := server.control.Query.ListAutomationRevisions(r.Context(), &cp.ListAutomationRevisionsRequest{ProjectRef: projectRef, RuleRef: ruleRef, Page: page(params.PageSize, params.PageToken)})
	writeRPCResult(w, http.StatusOK, response, err, "", "revisions")
}

// ListAutomationEvents binds the verified project to the dedicated GET /events operation.
// ListAutomationEvents связывает проверенный проект с отдельной операцией GET /events.
func (server *Server) ListAutomationEvents(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, params generated.ListAutomationEventsParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	response, err := server.control.Query.ListAutomationEvents(r.Context(), &cp.ListAutomationEventsRequest{ProjectRef: projectRef, Page: page(params.PageSize, params.PageToken), RuleRef: stringValue(params.RuleRef), RunRef: stringValue(params.RunRef)})
	writeRPCResult(w, http.StatusOK, response, err, "", "events")
}

// ListAutomationReceivers binds the verified project to the dedicated GET /receivers operation.
// ListAutomationReceivers связывает проверенный проект с отдельной операцией GET /receivers.
func (server *Server) ListAutomationReceivers(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, params generated.ListAutomationReceiversParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	response, err := server.control.Query.ListAutomationReceivers(r.Context(), &cp.ListAutomationReceiversRequest{ProjectRef: projectRef, Page: page(params.PageSize, params.PageToken)})
	writeRPCResult(w, http.StatusOK, response, err, "", "receivers")
}

// PreviewAutomationRule binds the verified project to the dedicated POST /preview operation.
// PreviewAutomationRule связывает проверенный проект с отдельной операцией POST /preview.
func (server *Server) PreviewAutomationRule(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, params generated.PreviewAutomationRuleParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.PreviewAutomationRuleInput](w, r)
	if !ok {
		return
	}
	response, err := server.control.Query.PreviewAutomationRule(r.Context(), &cp.PreviewAutomationRuleRequest{ProjectRef: projectRef, Rule: automationDefinition(body.Rule), SampleJson: body.SampleJson})
	writeRPCResult(w, http.StatusOK, response, err, "", "")
}

// CreateAutomationRule binds the verified project to the dedicated POST /rules operation.
// CreateAutomationRule связывает проверенный проект с отдельной операцией POST /rules.
func (server *Server) CreateAutomationRule(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, params generated.CreateAutomationRuleParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.AutomationDefinition](w, r)
	if !ok {
		return
	}
	response, err := server.control.Command.CreateAutomationRule(r.Context(), &cp.CreateAutomationRuleRequest{ProjectRef: projectRef, Mutation: m, Rule: automationDefinition(body)})
	writeRPCResult(w, http.StatusCreated, response, err, "rule", "")
}

// SaveAutomationDraft binds the verified project to the dedicated PUT /rules/{rule}/draft operation.
// SaveAutomationDraft связывает проверенный проект с отдельной операцией PUT /rules/{rule}/draft.
func (server *Server) SaveAutomationDraft(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, ruleRef generated.AutomationRuleRef, params generated.SaveAutomationDraftParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.AutomationDefinition](w, r)
	if !ok {
		return
	}
	response, err := server.control.Command.SaveAutomationDraft(r.Context(), &cp.SaveAutomationDraftRequest{ProjectRef: projectRef, RuleRef: ruleRef, Mutation: m, Rule: automationDefinition(body)})
	writeRPCResult(w, http.StatusOK, response, err, "rule", "")
}

// PublishAutomationRule binds the verified project to the dedicated POST /rules/{rule}/publish operation.
// PublishAutomationRule связывает проверенный проект с отдельной операцией POST /rules/{rule}/publish.
func (server *Server) PublishAutomationRule(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, ruleRef generated.AutomationRuleRef, params generated.PublishAutomationRuleParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.PublishAutomationRule(r.Context(), &cp.PublishAutomationRuleRequest{ProjectRef: projectRef, RuleRef: ruleRef, Mutation: m})
	writeRPCResult(w, http.StatusOK, response, err, "rule", "")
}

// RotateAutomationKey binds the verified project to the dedicated POST /rules/{rule}/key operation.
// RotateAutomationKey связывает проверенный проект с отдельной операцией POST /rules/{rule}/key.
func (server *Server) RotateAutomationKey(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, ruleRef generated.AutomationRuleRef, params generated.RotateAutomationKeyParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.RotateAutomationKeyInput](w, r)
	if !ok {
		return
	}
	response, err := server.control.Command.RotateAutomationKey(r.Context(), &cp.RotateAutomationKeyRequest{ProjectRef: projectRef, RuleRef: ruleRef, Mutation: m, SigningKey: []byte(stringValue(body.SigningKey))})
	writeRPCResult(w, http.StatusOK, response, err, "rule", "")
}

// PauseAutomationRule binds the verified project to the dedicated POST /rules/{rule}/pause operation.
// PauseAutomationRule связывает проверенный проект с отдельной операцией POST /rules/{rule}/pause.
func (server *Server) PauseAutomationRule(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, ruleRef generated.AutomationRuleRef, params generated.PauseAutomationRuleParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.PauseAutomationRule(r.Context(), &cp.PauseAutomationRuleRequest{ProjectRef: projectRef, RuleRef: ruleRef, Mutation: m})
	writeRPCResult(w, http.StatusOK, response, err, "rule", "")
}

// ResumeAutomationRule binds the verified project to the dedicated POST /rules/{rule}/resume operation.
// ResumeAutomationRule связывает проверенный проект с отдельной операцией POST /rules/{rule}/resume.
func (server *Server) ResumeAutomationRule(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, ruleRef generated.AutomationRuleRef, params generated.ResumeAutomationRuleParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.ResumeAutomationRule(r.Context(), &cp.ResumeAutomationRuleRequest{ProjectRef: projectRef, RuleRef: ruleRef, Mutation: m})
	writeRPCResult(w, http.StatusOK, response, err, "rule", "")
}

// ArchiveAutomationRule binds the verified project to the dedicated POST /rules/{rule}/archive operation.
// ArchiveAutomationRule связывает проверенный проект с отдельной операцией POST /rules/{rule}/archive.
func (server *Server) ArchiveAutomationRule(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, ruleRef generated.AutomationRuleRef, params generated.ArchiveAutomationRuleParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.ArchiveAutomationRule(r.Context(), &cp.ArchiveAutomationRuleRequest{ProjectRef: projectRef, RuleRef: ruleRef, Mutation: m})
	writeRPCResult(w, http.StatusOK, response, err, "rule", "")
}

// RestoreAutomationRule binds the verified project to the dedicated POST /rules/{rule}/restore operation.
// RestoreAutomationRule связывает проверенный проект с отдельной операцией POST /rules/{rule}/restore.
func (server *Server) RestoreAutomationRule(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, ruleRef generated.AutomationRuleRef, params generated.RestoreAutomationRuleParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.RestoreAutomationRuleInput](w, r)
	if !ok {
		return
	}
	response, err := server.control.Command.RestoreAutomationRule(r.Context(), &cp.RestoreAutomationRuleRequest{ProjectRef: projectRef, RuleRef: ruleRef, Mutation: m, Name: body.Name})
	writeRPCResult(w, http.StatusOK, response, err, "rule", "")
}

// CreateAutomationReceiver binds the verified project to the dedicated POST /receivers operation.
// CreateAutomationReceiver связывает проверенный проект с отдельной операцией POST /receivers.
func (server *Server) CreateAutomationReceiver(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, params generated.CreateAutomationReceiverParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, "")
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.AutomationReceiverInput](w, r)
	if !ok {
		return
	}
	response, err := server.control.Command.CreateAutomationReceiver(r.Context(), &cp.CreateAutomationReceiverRequest{ProjectRef: projectRef, Mutation: m, Receiver: automationReceiver(body)})
	writeRPCResult(w, http.StatusCreated, response, err, "receiver", "")
}

// UpdateAutomationReceiver binds the verified project to the dedicated PUT /receivers/{receiver} operation.
// UpdateAutomationReceiver связывает проверенный проект с отдельной операцией PUT /receivers/{receiver}.
func (server *Server) UpdateAutomationReceiver(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, receiverRef generated.AutomationReceiverRef, params generated.UpdateAutomationReceiverParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.AutomationReceiverInput](w, r)
	if !ok {
		return
	}
	response, err := server.control.Command.UpdateAutomationReceiver(r.Context(), &cp.UpdateAutomationReceiverRequest{ProjectRef: projectRef, ReceiverRef: receiverRef, Mutation: m, Receiver: automationReceiver(body)})
	writeRPCResult(w, http.StatusOK, response, err, "receiver", "")
}

// SetAutomationReceiverEnabled binds the verified project to the dedicated POST /receivers/{receiver}/enabled operation.
// SetAutomationReceiverEnabled связывает проверенный проект с отдельной операцией POST /receivers/{receiver}/enabled.
func (server *Server) SetAutomationReceiverEnabled(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, receiverRef generated.AutomationReceiverRef, params generated.SetAutomationReceiverEnabledParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.SetAutomationReceiverEnabledInput](w, r)
	if !ok {
		return
	}
	response, err := server.control.Command.SetAutomationReceiverEnabled(r.Context(), &cp.SetAutomationReceiverEnabledRequest{ProjectRef: projectRef, ReceiverRef: receiverRef, Mutation: m, Enabled: body.Enabled})
	writeRPCResult(w, http.StatusOK, response, err, "receiver", "")
}

// TestAutomationReceiver binds the verified project to the dedicated POST /receivers/{receiver}/test operation.
// TestAutomationReceiver связывает проверенный проект с отдельной операцией POST /receivers/{receiver}/test.
func (server *Server) TestAutomationReceiver(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, receiverRef generated.AutomationReceiverRef, params generated.TestAutomationReceiverParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.TestAutomationReceiverInput](w, r)
	if !ok {
		return
	}
	response, err := server.control.Command.TestAutomationReceiver(r.Context(), &cp.TestAutomationReceiverRequest{ProjectRef: projectRef, ReceiverRef: receiverRef, Mutation: m, RuleRef: body.RuleRef, BranchKey: body.BranchKey, SampleJson: body.SampleJson})
	writeRPCResult(w, http.StatusOK, response, err, "event", "")
}

// RetryAutomationAction binds the verified project to the dedicated POST /actions/{action}/retry operation.
// RetryAutomationAction связывает проверенный проект с отдельной операцией POST /actions/{action}/retry.
func (server *Server) RetryAutomationAction(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, actionRef generated.AutomationActionRef, params generated.RetryAutomationActionParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.RetryAutomationAction(r.Context(), &cp.RetryAutomationActionRequest{ProjectRef: projectRef, ActionRef: actionRef, Mutation: m})
	writeRPCResult(w, http.StatusOK, response, err, "event", "")
}

// CancelAutomationEvent binds the verified project to the dedicated POST /events/{event}/cancel operation.
// CancelAutomationEvent связывает проверенный проект с отдельной операцией POST /events/{event}/cancel.
func (server *Server) CancelAutomationEvent(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, eventRef generated.AutomationEventRef, params generated.CancelAutomationEventParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.CancelAutomationEvent(r.Context(), &cp.CancelAutomationEventRequest{ProjectRef: projectRef, EventRef: eventRef, Mutation: m})
	writeRPCResult(w, http.StatusOK, response, err, "event", "")
}

// ReprocessAutomationEvent binds the verified project to the dedicated POST /events/{event}/reprocess operation.
// ReprocessAutomationEvent связывает проверенный проект с отдельной операцией POST /events/{event}/reprocess.
func (server *Server) ReprocessAutomationEvent(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, eventRef generated.AutomationEventRef, params generated.ReprocessAutomationEventParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.ReprocessAutomationEvent(r.Context(), &cp.ReprocessAutomationEventRequest{ProjectRef: projectRef, EventRef: eventRef, Mutation: m})
	writeRPCResult(w, http.StatusOK, response, err, "event", "")
}

// SaveScheduleDraft binds the verified project to the dedicated PUT /schedules/{schedule}/draft operation.
// SaveScheduleDraft связывает проверенный проект с отдельной операцией PUT /schedules/{schedule}/draft.
func (server *Server) SaveScheduleDraft(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, scheduleRef generated.ScheduleRef, params generated.SaveScheduleDraftParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.ScheduleInput](w, r)
	if !ok {
		return
	}
	response, err := server.control.Command.SaveScheduleDraft(r.Context(), &cp.SaveScheduleDraftRequest{ProjectRef: projectRef, ScheduleRef: scheduleRef, Mutation: m, Draft: automationCalendarDraft(body)})
	writeRPCResult(w, http.StatusOK, response, err, "schedule", "")
}

// PublishScheduleDraft binds the verified project to the dedicated POST /schedules/{schedule}/publish operation.
// PublishScheduleDraft связывает проверенный проект с отдельной операцией POST /schedules/{schedule}/publish.
func (server *Server) PublishScheduleDraft(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, scheduleRef generated.ScheduleRef, params generated.PublishScheduleDraftParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.PublishScheduleDraft(r.Context(), &cp.PublishScheduleDraftRequest{ProjectRef: projectRef, ScheduleRef: scheduleRef, Mutation: m})
	writeRPCResult(w, http.StatusOK, response, err, "schedule", "")
}

// RestoreSchedule binds the verified project to the dedicated POST /schedules/{schedule}/restore operation.
// RestoreSchedule связывает проверенный проект с отдельной операцией POST /schedules/{schedule}/restore.
func (server *Server) RestoreSchedule(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, scheduleRef generated.ScheduleRef, params generated.RestoreScheduleParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	m, ok := requireMutation(w, params.IdempotencyKey, params.IfMatch)
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.RestoreScheduleInput](w, r)
	if !ok {
		return
	}
	response, err := server.control.Command.RestoreSchedule(r.Context(), &cp.RestoreScheduleRequest{ProjectRef: projectRef, ScheduleRef: scheduleRef, Mutation: m, Name: body.Name})
	writeRPCResult(w, http.StatusOK, response, err, "schedule", "")
}
