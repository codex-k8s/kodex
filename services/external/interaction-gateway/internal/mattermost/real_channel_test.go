//go:build mattermost_real_peer

package mattermost

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/interaction-gateway/internal/usertext"
	"google.golang.org/protobuf/types/known/structpb"
)

// peerPost keeps only the coordinates and text required to verify one persisted post.
// peerPost хранит только координаты и текст для проверки сохранённого сообщения.
type peerPost struct {
	ID      string `json:"id"`
	User    string `json:"user_id"`
	Channel string `json:"channel_id"`
	Root    string `json:"root_id"`
	Message string `json:"message"`
}

// peerChannel uses the isolated server's bot and a separate human session. Credentials
// stay in the fixture transport and are never included in failures.
// peerChannel работает с ботом и отдельной сессией человека на изолированном сервере.
// Реквизиты остаются внутри тестового транспорта и не попадают в сообщения об ошибках.
type peerChannel struct {
	adapter                          *Adapter
	credential                       *cp.IntegrationCredentialRevision
	base, team, channel, bot, author string
	verified                         <-chan string
	post                             func(string, string) string
	read                             func(string) peerPost
}

// exercise checks each system capability independently. The provider handles real HTTPS
// and WSS traffic. The fixture supplies the approval and delivery pins owned by control-plane.
// exercise проверяет каждое системное разрешение отдельно. Сервер обслуживает настоящий
// трафик HTTPS и WSS. Координаты согласования и доставки владельца выдаёт оснастка.
func (peer peerChannel) exercise(t *testing.T) {
	t.Helper()
	adapter := peer.adapter
	text, err := usertext.New()
	if err != nil {
		t.Fatal("load message catalogs")
	}
	adapter.text, adapter.timeout = text, 4*time.Second
	raw, err := json.Marshal(adapter.definition)
	if err != nil {
		t.Fatal("serialize shipped definition")
	}
	source := &cp.InteractionSource{
		BaseUrl: peer.base, TeamName: "delivery-fixture", ChannelName: "notification-fixture",
		ConnectionRef: "connection_fixture", ConnectionVersion: 1,
		CredentialDescriptor: peer.credential, CredentialRevisionRef: peer.credential.Ref, CredentialRevision: peer.credential.Revision,
		DefinitionPackage: raw, DefinitionKey: "mattermost", DefinitionVersion: adapter.definition.Metadata.Version, DefinitionDigest: adapter.definition.Digest,
	}
	config, err := structpb.NewStruct(map[string]any{"base_url": source.BaseUrl, "team_name": source.TeamName, "channel_name": source.ChannelName})
	if err != nil {
		t.Fatal("build fixture configuration")
	}
	check := &cp.IntegrationConnectionTestClaim{PublicConfiguration: config, CredentialRevision: peer.credential, DefinitionKey: source.DefinitionKey, DefinitionPackage: raw, DefinitionDigest: source.DefinitionDigest, DefinitionVersion: source.DefinitionVersion}
	if status, err := adapter.TestConnection(t.Context(), check); err != nil || status != "i18n:INTEGRATION_TEST_SUCCEEDED" {
		t.Fatal("real connection test failed")
	}
	claim := func(key, message string) *cp.InteractionDeliveryClaim {
		return &cp.InteractionDeliveryClaim{
			BaseUrl: source.BaseUrl, TeamName: source.TeamName, ChannelName: source.ChannelName,
			ConnectionRef: source.ConnectionRef, ConnectionVersion: source.ConnectionVersion, CredentialDescriptor: peer.credential,
			DefinitionPackage: raw, DefinitionKey: source.DefinitionKey, DefinitionVersion: source.DefinitionVersion, DefinitionDigest: source.DefinitionDigest,
			CapabilityKey: key, SourceCapabilityKey: key, Locale: "en", MessageKey: message, DeliveryRef: "delivery_" + message, RunRef: "run_fixture",
		}
	}
	deliver := func(c *cp.InteractionDeliveryClaim, want string) string {
		t.Helper()
		out, err := adapter.Deliver(t.Context(), c)
		if err != nil || out.PostRef == "" || out.ChannelRef != peer.channel || out.TeamRef != peer.team {
			t.Fatalf("delivery rejected for %s", c.CapabilityKey)
		}
		post := peer.read(out.PostRef)
		if post.ID != out.PostRef || post.User != peer.bot || post.Channel != peer.channel || post.Root != c.ExternalRootPostRef || !strings.Contains(post.Message, want) {
			t.Fatalf("persisted post differs for %s", c.CapabilityKey)
		}
		return post.ID
	}
	gate := claim("mattermost.gate_decisions", "MATTERMOST_GATE_REQUEST")
	gate.GateRef, gate.GateVersion = "gate_fixture", 7
	gate.TemplateData, _ = structpb.NewStruct(map[string]any{"title": "Private title", "context": "Private result", "gateRef": "wrong_gate"})
	root := deliver(gate, "Reply in this thread")
	if message := peer.read(root).Message; !strings.Contains(message, gate.GateRef) || strings.Contains(message, "Private") || strings.Contains(message, "wrong_gate") {
		t.Fatal("gate post exposed the legacy payload or used an unverified reference")
	}
	received := peer.receive(t, source, root, "mattermost.inbound")
	ack := claim("mattermost.acknowledgements", "MATTERMOST_RUN_ACCEPTED")
	ack.SourceCapabilityKey, ack.AcceptanceReceiptRef = "mattermost.inbound", "receipt_fixture"
	ack.ExternalTeamRef, ack.ExternalChannelRef, ack.ExternalRootPostRef = peer.team, peer.channel, received.PostRef
	deliver(ack, "Task accepted.")
	t.Log("Inbound message verified over WSS, acknowledgement persisted in its thread")
	mirror := claim("mattermost.result_mirror", "MATTERMOST_RUN_RESULT")
	mirror.TemplateData, _ = structpb.NewStruct(map[string]any{"title": "Report", "result": "Synthetic result", "artifactCount": 17})
	if _, err := adapter.Deliver(t.Context(), mirror); err == nil || !ConfirmedNoEffect(err) {
		t.Fatal("unapproved result reached provider")
	}
	mirror.ApprovalGateRef, mirror.ApprovalGateVersion = "gate_mirror", 2
	mirrored := deliver(mirror, "Synthetic result")
	if strings.Contains(peer.read(mirrored).Message, "Files:") {
		t.Fatal("result mirror exposed the legacy file count")
	}
	t.Log("Result mirror required approval and persisted the expected message")
	source.EnabledCapabilities = nil
	source.ConnectionVersion++
	if err := adapter.Listen(t.Context(), source, func(context.Context, Message) error { return nil }); !errors.Is(err, errConfiguration) {
		t.Fatal("disabled source accepted")
	}
	peer.post("While disabled", "")
	source.ConnectionVersion++
	decision := peer.receive(t, source, root, "mattermost.gate_decisions")
	if decision.GateRef != gate.GateRef || decision.GateVersion != gate.GateVersion || decision.RunRef != gate.RunRef || decision.Decision != cp.OwnerGateDecision_OWNER_GATE_DECISION_APPROVE {
		t.Fatal("gate reply lost exact root correlation")
	}
	source.ConnectionVersion++
	peer.receive(t, source, root, "mattermost.inbound")
	t.Log("Isolated gate and inbound subscriptions resumed without stale messages")
}

// receive starts one listener generation, synchronizes through a verified non-gate
// command and requires only the selected event to reach the handler before cancel/join.
// receive запускает одно поколение слушателя, дожидается проверки команды вне ветки
// решения и до остановки допускает в обработчик только выбранное событие.
func (peer peerChannel) receive(t *testing.T, source *cp.InteractionSource, root, key string) Message {
	t.Helper()
	source.EnabledCapabilities = []string{key}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	got := make(chan Message, 8)
	done := make(chan struct{})
	var listenErr error
	go func() {
		defer close(done)
		listenErr = peer.adapter.Listen(ctx, source, func(ctx context.Context, m Message) error {
			select {
			case got <- m:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	defer func() {
		cancel()
		select {
		case <-done:
			if !errors.Is(listenErr, context.Canceled) || len(got) != 0 {
				t.Errorf("listener did not stop cleanly or emitted extra messages for %s", key)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("listener join deadline")
		}
	}()
	// Команда без корня вызывает чтение события, но не имеет права изменить решение.
	retry := time.NewTicker(250 * time.Millisecond)
	defer retry.Stop()
	probes := map[string]bool{peer.post("approve", ""): true}
	ready := false
	for !ready {
		select {
		case read := <-peer.verified:
			ready = probes[read]
		case <-retry.C:
			probes[peer.post("approve", "")] = true
		case <-done:
			t.Fatalf("listener stopped before first verified event for %s", key)
		case <-ctx.Done():
			t.Fatal("websocket readiness deadline")
		}
	}
	message, thread := "Run fixture", ""
	if key == "mattermost.inbound" {
		peer.post("approve", root)
	} else {
		peer.post(message, thread)
		message, thread = "одобрить", root
	}
	id := peer.post(message, thread)
	select {
	case m := <-got:
		if m.EventRef != id || m.PostRef != id || m.RootPostRef != thread || m.Text != message || m.TeamRef != peer.team || m.ChannelRef != peer.channel || m.UserDigest != digest(peer.author) {
			t.Fatalf("wrong listener or replayed message for %s", key)
		}
		return m
	case <-done:
		t.Fatalf("listener stopped before delivery for %s", key)
	case <-ctx.Done():
		t.Fatalf("no matching message for %s", key)
	}
	return Message{}
}
