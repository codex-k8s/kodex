package mattermost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/mattermost/mattermost/server/public/model"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestNotificationDirectChannelRequiresExactMembers exercises the existing HTTP client and fails
// before a post when the bot, user, channel type or provider membership differs from the pins.
// TestNotificationDirectChannelRequiresExactMembers проверяет штатный HTTP-клиент и отказ
// перед отправкой при несовпадении личности, типа канала или состава участников с привязкой.
func TestNotificationDirectChannelRequiresExactMembers(t *testing.T) {
	botID, otherID := "bbbbbbbbbbbbbbbbbbbbbbbbbb", "oooooooooooooooooooooooooo"
	for _, tc := range []struct {
		name, actualBot, actualUser, memberID string
		channelType                           model.ChannelType
		wantWrites                            int
		allowed                               bool
	}{
		{name: "exact pair", actualBot: botID, actualUser: testUserID, memberID: testUserID, channelType: model.ChannelTypeDirect, wantWrites: 1, allowed: true},
		{name: "different bot", actualBot: otherID, actualUser: testUserID},
		{name: "different user", actualBot: botID, actualUser: otherID},
		{name: "group reply", actualBot: botID, actualUser: testUserID, channelType: model.ChannelTypeGroup, wantWrites: 1},
		{name: "different member", actualBot: botID, actualUser: testUserID, memberID: otherID, channelType: model.ChannelTypeDirect, wantWrites: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes int
			client := testAPI(roundTripFunc(func(request *http.Request) (*http.Response, error) {
				var value any
				status := http.StatusOK
				switch {
				case request.Method == http.MethodGet && request.URL.Path == "/api/v4/users/me":
					value = &model.User{Id: tc.actualBot, IsBot: true}
				case request.Method == http.MethodGet && request.URL.Path == "/api/v4/users/"+testUserID:
					value = &model.User{Id: tc.actualUser}
				case request.Method == http.MethodPost && request.URL.Path == "/api/v4/channels/direct":
					writes++
					var users []string
					if err := json.NewDecoder(request.Body).Decode(&users); err != nil || !slices.Equal(users, []string{botID, testUserID}) {
						t.Fatalf("direct channel request did not contain exactly the approved participants: %v", err)
					}
					status = http.StatusCreated
					value = &model.Channel{Id: testChannelID, Type: tc.channelType}
				case request.Method == http.MethodGet && request.URL.Path == "/api/v4/channels/"+testChannelID+"/members":
					if request.URL.Query().Get("per_page") != "3" {
						t.Fatal("members response was not bounded")
					}
					value = model.ChannelMembers{
						{ChannelId: testChannelID, UserId: tc.memberID},
						{ChannelId: testChannelID, UserId: botID},
					}
				default:
					t.Fatalf("unexpected method or route: %s %s", request.Method, request.URL.Path)
				}
				body, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				return testResponse(status, string(body)), nil
			}))
			ctx := t.Context()
			resolvedBot, err := readNotificationBot(ctx, client, botID)
			if err == nil {
				err = readNotificationRecipient(ctx, client, testUserID)
			}
			var channel *model.Channel
			if err == nil {
				channel, err = resolveNotificationDirectChannel(ctx, client, resolvedBot, testUserID)
			}
			if writes != tc.wantWrites || (err == nil) != tc.allowed || (channel != nil) != tc.allowed {
				t.Fatalf("channel identity result: writes=%d channel=%v error=%v", writes, channel, err)
			}
		})
	}
}

// TestNotificationSendsOnlyAfterFreshOwnerAdmission follows the existing SDK and credential projection
// through the channel or direct route, and verifies that replayed admission never publishes a second post.
// TestNotificationSendsOnlyAfterFreshOwnerAdmission проверяет штатный SDK и реквизиты для общего
// канала и лички; повтор квитанции допуска не публикует ещё одного сообщения.
func TestNotificationSendsOnlyAfterFreshOwnerAdmission(t *testing.T) {
	for _, audience := range []string{"project", "direct"} {
		t.Run(audience, func(t *testing.T) {
			const botID = "bbbbbbbbbbbbbbbbbbbbbbbbbb"
			const directID = "dddddddddddddddddddddddddd"
			adapter, _ := claimFixture(t, "mattermost.team.read", map[string]any{})
			claim := systemDeliveryFixture(t, adapter)
			claim.CapabilityKey, claim.SourceCapabilityKey, claim.ApprovalGateRef, claim.ApprovalGateVersion = integrationpackage.MattermostNotificationKey, "", "", 0
			claim.Lease = &cp.WorkLease{Ref: "lease_fixture", Fence: "fence_fixture", Generation: 2}
			pin := integrationpackage.MattermostNotificationSnapshot{SubscriptionRef: "mnt_fixture", SubscriptionVersion: 1,
				ScopeDigest: strings.Repeat("d", 64), EventType: "TEST", ProjectRef: "prj_fixture",
				PublicOrigin: "https://kodex.example.test", ExpiresAt: time.Now().UTC().Add(time.Hour)}
			channel, prepared := testChannelID, testChannelID
			if audience == "direct" {
				channel, prepared = directID, ""
				pin.RecipientUserID, pin.BindingTeamID, pin.BindingChannelID = testUserID, testTeamID, testChannelID
			}
			digest, err := integrationpackage.MattermostNotificationDigest(pin)
			if err != nil {
				t.Fatal(err)
			}
			claim.MattermostNotification = &cp.MattermostNotificationPin{SubscriptionRef: pin.SubscriptionRef, SubscriptionVersion: pin.SubscriptionVersion,
				ScopeDigest: pin.ScopeDigest, EventType: pin.EventType, ProjectRef: pin.ProjectRef, PublicOrigin: pin.PublicOrigin,
				RecipientUserId: pin.RecipientUserID, BindingTeamId: pin.BindingTeamID, BindingChannelId: pin.BindingChannelID,
				InputDigest: digest, ExpiresAt: timestamppb.New(pin.ExpiresAt)}
			posts, creates, begins := 0, 0, 0
			claim.CredentialDescriptor = configureProviderFixture(t, adapter, func(request *http.Request) (*http.Response, bool) {
				switch request.URL.Path {
				case "/api/v4/teams/" + testTeamID + "/channels/name/channel":
					return jsonResponse(t, 200, &model.Channel{Id: testChannelID, TeamId: testTeamID, Name: "channel", Type: model.ChannelTypeOpen}), true
				case "/api/v4/users/me":
					return jsonResponse(t, 200, &model.User{Id: botID, IsBot: true}), true
				case "/api/v4/users/" + testUserID:
					return jsonResponse(t, 200, &model.User{Id: testUserID}), true
				case "/api/v4/channels/direct":
					creates++
					if audience != "direct" || begins != 1 || request.Method != http.MethodPost {
						t.Fatal("direct channel creation escaped owner admission")
					}
					return jsonResponse(t, 201, &model.Channel{Id: directID, Type: model.ChannelTypeDirect}), true
				case "/api/v4/channels/" + directID + "/members":
					members := model.ChannelMembers{{ChannelId: directID, UserId: botID}, {ChannelId: directID, UserId: testUserID}}
					return jsonResponse(t, 200, members), true
				case "/api/v4/posts":
					posts++
					var post model.Post
					if begins != 1 || request.Method != http.MethodPost || json.NewDecoder(request.Body).Decode(&post) != nil ||
						post.ChannelId != channel || post.RootId != "" || len(post.FileIds) != 0 ||
						post.Message != "Test notification from Kodex.\n\n[Open in Kodex](https://kodex.example.test/projects/prj_fixture)" {
						t.Fatal("provider did not receive exactly the admitted closed template")
					}
					post.Id, post.UserId = testPostID, botID
					return jsonResponse(t, 201, &post), true
				default:
					return nil, false
				}
			})
			begin := func(_ context.Context, request *cp.BeginInteractionDeliveryRequest) (*cp.BeginInteractionDeliveryResponse, error) {
				begins++
				observed := request.GetMattermostNotification()
				if request.GetLeaseRef() != claim.GetLease().GetRef() || request.GetFence() != claim.GetLease().GetFence() ||
					request.GetGeneration() != claim.GetLease().GetGeneration() || request.GetInputDigest() != digest ||
					observed.GetBotUserId() != botID || observed.GetProjectChannelId() != testChannelID || observed.GetChannelId() != prepared {
					t.Fatal("Begin did not carry exact lease, snapshot, and observed destination")
				}
				return &cp.BeginInteractionDeliveryResponse{DeliveryRef: request.GetDeliveryRef(), InputDigest: digest,
					Allowed: begins == 1, AlreadyStarted: begins != 1}, nil
			}
			receipt, err := adapter.DeliverNotification(t.Context(), claim, begin)
			if err != nil || receipt.GetChannelId() != channel || receipt.GetBotUserId() != botID || receipt.GetPostId() != testPostID {
				t.Fatalf("first notification did not return exact receipt: %v", err)
			}
			if _, err := adapter.DeliverNotification(t.Context(), claim, begin); !errors.Is(err, ErrNotificationNotAdmitted) || posts != 1 ||
				(audience == "direct" && creates != 1) || (audience == "project" && creates != 0) {
				t.Fatalf("owner replay caused provider write: posts=%d direct creates=%d error=%v", posts, creates, err)
			}
		})
	}
}
