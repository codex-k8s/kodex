package httptransport

import (
	"encoding/json"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestReleaseUpdatePublicProjection preserves optional absence and the typed administration release view through actual protobuf JSON projection.
// TestReleaseUpdatePublicProjection проверяет отсутствие необязательного поля и типизированное наблюдение о релизах через штатную проекцию protobuf JSON.
func TestReleaseUpdatePublicProjection(t *testing.T) {
	checkedAt := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	for _, report := range []*cp.ReleaseUpdateStatus{
		nil,
		{Status: "NOT_CHECKED"},
		{Status: "SAME_SCHEMA_CANDIDATE", Channel: "rc", CheckedAt: timestamppb.New(checkedAt), CurrentTag: "v1.0.0", CandidateTag: "v1.1.0-rc.2"},
	} {
		rpc, err := ProtoMap(&cp.GetAdministrationResponse{State: &cp.AdministrationState{
			Profile: "WEB_ONLY", CoreReady: true, ReleaseUpdate: report,
		}})
		if err != nil {
			t.Fatal("administration projection failed", err)
		}
		encoded, err := json.Marshal(rpc["state"])
		if err != nil {
			t.Fatal(err)
		}
		var public generated.AdministrationState
		if err := json.Unmarshal(encoded, &public); err != nil {
			t.Fatal("release projection does not fit the public schema", err)
		}
		if report == nil {
			if public.ReleaseUpdate != nil {
				t.Fatal("absent observation was projected for a restricted or older owner response")
			}
			continue
		}
		item := public.ReleaseUpdate
		if item == nil || string(item.Status) != report.Status {
			t.Fatal("public release status was lost")
		}
		if report.CheckedAt == nil {
			if item.CheckedAt != nil || item.Channel != nil || item.CurrentTag != nil || item.CandidateTag != nil {
				t.Fatal("an initial view materialized invented release data")
			}
		} else if item.CheckedAt == nil || !item.CheckedAt.Equal(checkedAt) || item.Channel == nil || string(*item.Channel) != report.Channel ||
			item.CurrentTag == nil || *item.CurrentTag != report.CurrentTag || item.CandidateTag == nil || *item.CandidateTag != report.CandidateTag {
			t.Fatal("release or comparison metadata was lost")
		}
	}
}
