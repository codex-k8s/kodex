package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// TestChatRoomProjection verifies that the HTTP payload distinguishes an empty launch grant
// from an absent field and carries revision pins on the exact message that owns them.
// TestChatRoomProjection проверяет, что HTTP отличает отсутствие права запуска от пропуска
// поля и передаёт закреплённые редакции только в той записи, к которой относятся вложения.
func TestChatRoomProjection(t *testing.T) {
	for _, refs := range [][]string{nil, {"agt_allowed"}} {
		reply := &controlplanev1.ChatRoomHistory{
			Room: &controlplanev1.ChatRoom{
				Ref: "room_test", ProjectRef: "prj_test", Version: 1, LaunchableAgentRefs: refs,
				Agents: []*controlplanev1.ChatRoomMember{{Ref: "agt_allowed", Name: "Analyst"}, {Ref: "agt_disabled", Name: "Assistant"}},
			},
			Items: []*controlplanev1.ChatRoomMessage{
				{Ref: "msg_file", Artifacts: []string{"art_document"}, ArtifactRevisionRefs: map[string]string{"art_document": "rev_original"}},
				{Ref: "msg_empty"},
			},
		}
		recorder := httptest.NewRecorder()
		writeSharedChat(recorder, reply, nil)
		if recorder.Code != http.StatusOK || recorder.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("room response must not be stored")
		}
		var history generated.ChatRoomHistory
		decoder := json.NewDecoder(recorder.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&history); err != nil {
			t.Fatal(err)
		}
		allowed := history.Room.LaunchableAgentRefs
		if len(history.Room.Agents) != 2 || allowed == nil || !slices.Equal(*allowed, refs) {
			t.Fatal("room launch eligibility must be explicit and separate from the roster")
		}
		if len(history.Items) != 2 || history.Items[0].ArtifactRevisionRefs == nil ||
			(*history.Items[0].ArtifactRevisionRefs)["art_document"] != "rev_original" ||
			history.Items[1].ArtifactRevisionRefs == nil || len(*history.Items[1].ArtifactRevisionRefs) != 0 {
			t.Fatal("message revisions were lost or exposed on an unrelated message")
		}
	}
}
