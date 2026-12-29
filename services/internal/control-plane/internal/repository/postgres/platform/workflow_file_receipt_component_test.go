package platform

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// recordWorkflowFileReceipt stores an actual catalog-bound read in a shared workflow and returns a
// viewer-specific check for both history modes. Outbox readers must never receive the private receipt.
// recordWorkflowFileReceipt записывает чтение из закреплённого каталога общего процесса и возвращает
// проверку обоих режимов истории от имени читателя. Рассылка не должна содержать личную квитанцию.
func recordWorkflowFileReceipt(t *testing.T, ctx context.Context, r *Repository, service *platformservice.Service, run string, claim map[string]any, source entity.Artifact) func(value.Principal, int, bool) {
	t.Helper()
	execution := runtimeFilesTestContext(t, claim, runtimecontract.FilePurposeProject)
	found, err := service.SearchExecutionFiles(ctx, runtimeFilesTestPrincipal(t, ctx, r, "search"), execution, source.FileName, query.Page{Size: 1})
	if err != nil || len(found.Items) != 1 || found.Items[0].ArtifactRef != source.Ref {
		t.Fatalf("workflow knowledge fixture missing: %v", err)
	}
	f := found.Items[0]
	receipt := runtimecontract.FileReadPageReceipt{
		Version: 1, Kind: runtimecontract.FileReadPageReceiptKind, CatalogRef: execution.CatalogRef, CatalogDigest: execution.CatalogDigest,
		Purpose: f.Purpose, EntryRef: f.EntryRef, ArtifactRef: f.ArtifactRef, FileRevision: f.Revision, FileVersion: f.Version,
		SizeBytes: f.SizeBytes, NextOffsetBytes: f.SizeBytes, EOF: true, SourceDigest: f.Digest, ChunkDigest: f.Digest,
	}
	raw, err := json.Marshal(receipt)
	if err != nil || receipt.Validate() != nil {
		t.Fatal("invalid workflow receipt fixture")
	}
	worker := resolvedTestPrincipal(t, ctx, r, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.tool-call.record",
	}, "runtime-controller")
	recorded, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "workflow-read-file"}, Payload: command.RunToolCallInput{
			LeaseRef: execution.LeaseRef, Fence: execution.Fence, Generation: execution.Generation,
			CallRef: "tcl_readknowledge", Tool: runtimecontract.FileToolRead, GrantRef: execution.CatalogRef,
			SafeParameters: map[string]any{"purpose": f.Purpose, runtimecontract.UserActivityKey: map[string]any{
				"request":  runtimecontract.ActivityJSON(map[string]any{"purpose": f.Purpose}),
				"response": runtimecontract.ActivityJSON(map[string]any{"name": f.Name, "revision": f.Revision, "size_bytes": f.SizeBytes, "media_type": f.MediaType}),
			}}, State: "SUCCEEDED", Revision: 2, DurationMS: 1, SafeResult: string(raw),
		}})
	if err != nil || recorded.Event == nil {
		t.Fatalf("record workflow file read: %v", err)
	}
	search, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "workflow-file-search"}, Payload: command.RunToolCallInput{
			LeaseRef: execution.LeaseRef, Fence: execution.Fence, Generation: execution.Generation,
			CallRef: "tcl_searchknowledge", Tool: runtimecontract.FileToolSearch, GrantRef: execution.CatalogRef,
			SafeParameters: map[string]any{"purpose": f.Purpose, runtimecontract.UserActivityKey: map[string]any{
				"request":  runtimecontract.ActivityJSON(map[string]any{"query": f.Name, "purpose": f.Purpose}),
				"response": runtimecontract.ActivityJSON(map[string]any{"files": []map[string]any{{"name": f.Name, "revision": f.Revision, "size_bytes": f.SizeBytes, "media_type": f.MediaType}}, "total": 1}),
			}}, State: "SUCCEEDED", Revision: 2, DurationMS: 1, SafeResult: "search_files:completed",
		}})
	if err != nil || search.Event == nil {
		t.Fatalf("record workflow file search: %v", err)
	}
	var broadcast string
	if err := r.pool.QueryRow(ctx, `SELECT convert_from(o.payload, 'UTF8')::jsonb #>> '{data,toolCall}'
 FROM control_plane.outbox_events o JOIN control_plane.run_events e ON e.event_id=o.event_id WHERE e.ref=$1`, recorded.Event.Ref).Scan(&broadcast); err != nil {
		t.Fatal("missing tool notification", err)
	}
	if strings.Contains(broadcast, f.ArtifactRef) || strings.Contains(broadcast, f.Digest) || strings.Contains(broadcast, f.EntryRef) || strings.Contains(broadcast, f.Name) {
		t.Error("workflow outbox exposed read_file receipt")
	}
	return func(reader value.Principal, actor int, visible bool) {
		t.Helper()
		preview, err := service.PreviewRunFileRead(ctx, reader, run, recorded.Event.Ref)
		if visible {
			if err != nil || preview.FileName != f.Name || preview.Text != "safe" {
				t.Fatalf("authorized workflow page actor=%d: %v", actor, err)
			}
		} else if !errors.Is(err, errs.ErrNotFound) || preview != (entity.RunFileReadPreview{}) {
			t.Fatalf("withdrawn workflow page actor=%d: %v", actor, err)
		}
		for _, debug := range []bool{false, true} {
			events, _, _, err := service.ListRunEvents(ctx, reader, query.Filter{ResourceRef: run, Debug: debug, Limit: 200})
			if debug && actor < 2 {
				if !errors.Is(err, errs.ErrForbidden) || len(events) != 0 {
					t.Fatal("participant could read diagnostics")
				}
				continue
			}
			if err != nil {
				t.Fatalf("workflow history unavailable actor=%d debug=%t: %v", actor, debug, err)
			}
			matches := 0
			for _, event := range events {
				if event.Ref == search.Event.Ref {
					matches++
					if event.ToolCall == nil || event.ToolCall.Tool != runtimecontract.FileToolSearch {
						t.Fatal("missing workflow file search")
					}
					detail, ok := event.ToolCall.SafeParameters[runtimecontract.UserActivityKey]
					if ok != (actor == 3 && visible) || ok && !strings.Contains(string(asJSON(detail)), f.Name) {
						t.Errorf("wrong search details actor=%d debug=%t", actor, debug)
					}
					continue
				}
				if event.Ref != recorded.Event.Ref {
					continue
				}
				matches++
				if event.ToolCall == nil || event.ToolCall.Tool != runtimecontract.FileToolRead {
					t.Fatal("missing workflow tool activity")
				}
				call := event.ToolCall
				if _, ok := call.SafeParameters[runtimecontract.UserActivityKey]; ok != (actor == 3 && visible) {
					t.Errorf("wrong initiator detail projection actor=%d debug=%t", actor, debug)
				}
				if visible {
					grant := ""
					if debug {
						grant = execution.CatalogRef
					}
					if call.SafeResult != string(raw) || call.GrantRef != grant || call.SafeParameters["activityRestricted"] == true {
						t.Errorf("authorized reader lost receipt debug=%t", debug)
					}
				} else if call.SafeResult != "" || call.GrantRef != "" || call.SafeParameters["activityRestricted"] != true {
					t.Errorf("workflow receipt survived withdrawal debug=%t", debug)
				}
			}
			if matches != 2 {
				t.Fatalf("expected read and search events, got %d", matches)
			}
		}
	}
}
