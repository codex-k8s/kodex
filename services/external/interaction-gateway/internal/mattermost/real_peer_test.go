//go:build mattermost_real_peer

package mattermost

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/credentialfs"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/external/interaction-gateway/internal/usertext"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestLocalMattermostPeer verifies provider-side TLS, real delivery readback and separate
// inbound and gate subscriptions against a disposable server with synthetic owner admission.
// TestLocalMattermostPeer проверяет TLS, чтение реальных доставок и раздельные подписки
// на сообщения и решения у одноразового сервера с тестовым допуском владельца.
func TestLocalMattermostPeer(t *testing.T) {
	RunLocalMattermostPeer(t, nil)
}

// RunLocalMattermostPeer creates an ephemeral channel and exercises either the adapter scenarios
// or a stored delivery. The optional callback sees only the adapter and public correlations.
// RunLocalMattermostPeer создаёт одноразовый канал для проверки адаптера или сохранённого
// задания. Обработчик получает только адаптер и координаты без содержимого реквизитов.
func RunLocalMattermostPeer(t *testing.T, queue func(*Adapter, map[string]string)) {
	t.Setenv("SSL_CERT_FILE", "/fixture/server.crt")
	const hostname = "mattermost.fixture.test"
	const base = "https://" + hostname + ":8443"
	cert, err := os.ReadFile("/fixture/server.crt")
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(cert) {
		t.Fatal("load fixture CA")
	}
	newClient := func(version uint16) *http.Client {
		return &http.Client{
			Timeout: 4 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{
				RootCAs: roots, MinVersion: version, MaxVersion: version,
			}},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	client := newClient(tls.VersionTLS13)
	defer client.CloseIdleConnections()
	health, err := client.Get(base + "/api/v4/system/ping")
	for until := time.Now().Add(65 * time.Second); (err != nil || health == nil || health.StatusCode != http.StatusOK) && time.Now().Before(until); {
		if health != nil {
			health.Body.Close()
		}
		time.Sleep(time.Second)
		health, err = client.Get(base + "/api/v4/system/ping")
	}
	if err != nil || health == nil || health.StatusCode != http.StatusOK {
		t.Fatal("Mattermost TLS readiness failed")
	}
	version := strings.Split(health.Header.Get("X-Version-Id"), ".")
	if len(version) < 3 || strings.Join(version[:3], ".") != "11.11.0" || health.TLS == nil || health.TLS.Version != tls.VersionTLS13 {
		health.Body.Close()
		t.Fatal("fixture peer version or TLS 1.3 readback differs")
	}
	health.Body.Close()
	t.Log("Mattermost 11.11.0 readiness over TLS 1.3 verified")
	call := func(method, path string, body any, auth string, status int, out any) http.Header {
		var reader io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal("encode provider fixture request")
			}
			reader = strings.NewReader(string(raw))
		}
		req, err := http.NewRequestWithContext(t.Context(), method, base+"/api/v4"+path, reader)
		if err != nil {
			t.Fatal("prepare provider fixture request")
		}
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		response, err := client.Do(req)
		if err != nil {
			t.Fatalf("fixture transport failed: %s %s", method, path)
		}
		defer response.Body.Close()
		if response.StatusCode != status && !(status == http.StatusCreated && response.StatusCode == http.StatusOK) {
			t.Fatalf("fixture provider returned HTTP %d for %s /%s", response.StatusCode, method, strings.Split(path, "/")[1])
		}
		if out != nil && json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(out) != nil {
			t.Fatalf("fixture response decoding failed for %s", strings.Split(path, "/")[1])
		}
		return response.Header
	}
	password := func() string {
		var randomness [24]byte
		if _, err := rand.Read(randomness[:]); err != nil {
			t.Fatal("fixture randomness")
		}
		return "LocalQa@1" + hex.EncodeToString(randomness[:])
	}
	// oid decodes only the identifiers needed to set up the test team and channel.
	// The bot response identifies its account through user_id.
	// oid извлекает только идентификаторы для подготовки тестовой команды и канала.
	// В ответе о создании бота его учётную запись определяет поле user_id.
	type oid struct {
		ID     string `json:"id"`
		UserID string `json:"user_id"`
	}
	adminPassword := password()
	var admin, recipient, team, bot, channel oid
	call("POST", "/users", map[string]string{"email": "admin@example.test", "username": "fixture-admin", "password": adminPassword}, "", 201, &admin)
	adminToken := call("POST", "/users/login", map[string]string{"login_id": "fixture-admin", "password": adminPassword}, "", 200, nil).Get("Token")
	if adminToken == "" {
		t.Fatal("administrator session unavailable")
	}
	call("POST", "/users", map[string]string{"email": "member@example.test", "username": "fixture-member", "password": password()}, adminToken, 201, &recipient)
	call("POST", "/teams", map[string]string{"name": "delivery-fixture", "display_name": "Delivery Fixture", "type": "O"}, adminToken, 201, &team)
	call("POST", "/bots", map[string]string{"username": "fixture-notifier", "display_name": "Fixture Notifier"}, adminToken, 201, &bot)
	for _, user := range []string{bot.UserID, recipient.ID} {
		call("POST", "/teams/"+team.ID+"/members", map[string]string{"team_id": team.ID, "user_id": user}, adminToken, 201, nil)
	}
	call("POST", "/channels", map[string]string{"name": "notification-fixture", "display_name": "Notification Fixture", "team_id": team.ID, "type": "P"}, adminToken, 201, &channel)
	call("POST", "/channels/"+channel.ID+"/members", map[string]string{"user_id": bot.UserID}, adminToken, 201, nil)
	var access struct {
		Token string `json:"token"`
	}
	call("POST", "/users/"+bot.UserID+"/tokens", map[string]string{"description": "fixture-only"}, adminToken, 201, &access)
	if access.Token == "" {
		t.Fatal("bot credential unavailable")
	}
	adapter, _ := claimFixture(t, "mattermost.team.read", map[string]any{})
	t.Run("adapter_rejects_tls12_only", func(t *testing.T) { exerciseTLS12OnlyPeer(t, adapter) })
	credentialPath := t.TempDir()
	if os.WriteFile(filepath.Join(credentialPath, "peer-token"), []byte(access.Token), 0400) != nil {
		t.Fatal("fixture credential file")
	}
	adapter.credentials, err = credentialfs.New(credentialPath)
	if err != nil {
		t.Fatal("fixture credential store")
	}
	tokenDigest := sha256.Sum256([]byte(access.Token))
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "CONNECT" || req.Host != hostname+":443" {
			w.WriteHeader(403)
			return
		}
		peer, err := net.DialTimeout("tcp", hostname+":8443", 3*time.Second)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer peer.Close()
		downstream, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer downstream.Close()
		if _, err := io.WriteString(downstream, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
			return
		}
		go func() { _, _ = io.Copy(peer, downstream); _ = peer.Close() }()
		_, _ = io.Copy(downstream, peer)
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal("fixture proxy URL")
	}
	adapter.proxy = proxyURL
	verified := make(chan string, 64)
	var providerWrites, tls13Writes atomic.Int64
	var loseCreatedResponse atomic.Bool
	adapter.newTransport = func(endpoint *url.URL) http.RoundTripper {
		transport := adapter.defaultTransport(endpoint).(*http.Transport)
		transport.Proxy = http.ProxyURL(proxyURL)
		transport.TLSClientConfig.RootCAs = roots
		return roundTripFunc(func(request *http.Request) (*http.Response, error) {
			write := request.Method == http.MethodPost && (request.URL.Path == "/api/v4/posts" || request.URL.Path == "/api/v4/channels/direct")
			if write {
				providerWrites.Add(1)
			}
			response, err := transport.RoundTrip(request)
			if request.Method == http.MethodGet && strings.HasPrefix(request.URL.Path, "/api/v4/posts/") && err == nil && response.StatusCode == http.StatusOK {
				select {
				case verified <- strings.TrimPrefix(request.URL.Path, "/api/v4/posts/"):
				default:
					response.Body.Close()
					return nil, errUnavailable
				}
			}
			if write && err == nil && response.TLS != nil && response.TLS.Version == tls.VersionTLS13 {
				tls13Writes.Add(1)
				// Скрываем только первый ответ о созданном посте. Сам запрос и
				// запись в Mattermost проходят по штатному защищённому пути.
				if request.URL.Path == "/api/v4/posts" && response.StatusCode == http.StatusCreated && loseCreatedResponse.CompareAndSwap(true, false) {
					response.Body.Close()
					return nil, io.ErrUnexpectedEOF
				}
			}
			return response, err
		})
	}
	credential := &cp.IntegrationCredentialRevision{Ref: "credential-fixture", Revision: 1, SecretRef: credentialSecretPrefix + "peer-token", SecretUid: "00000000-0000-4000-8000-000000000001", SecretResourceVersion: "1", ContentSha256: hex.EncodeToString(tokenDigest[:])}
	if queue != nil {
		adapter.text, err = usertext.New()
		if err != nil {
			t.Fatal("load message catalogs")
		}
		adapter.timeout = 4 * time.Second
		var root oid
		call("POST", "/posts", map[string]string{"channel_id": channel.ID, "message": "Prepare report"}, adminToken, 201, &root)
		loseCreatedResponse.Store(true)
		queue(adapter, map[string]string{"team": team.ID, "channel": channel.ID, "root": root.ID, "author": digest(admin.ID), "credential": credential.ContentSha256})
		var thread struct {
			Posts map[string]peerPost `json:"posts"`
		}
		call("GET", "/posts/"+root.ID+"/thread", nil, access.Token, http.StatusOK, &thread)
		if loseCreatedResponse.Load() || providerWrites.Load() != 1 || tls13Writes.Load() != 1 || len(thread.Posts) != 2 {
			t.Fatal("expected one persisted TLS acknowledgement after HTTP 201 loss")
		}
		if thread.Posts[root.ID].User != admin.ID || thread.Posts[root.ID].Channel != channel.ID {
			t.Fatal("original task missing from thread")
		}
		for id, post := range thread.Posts {
			if id != root.ID && (id == "" || post.ID != id || post.User != bot.UserID || post.Channel != channel.ID || post.Root != root.ID ||
				post.Message != adapter.text.Localize("en", "MATTERMOST_RUN_ACCEPTED", nil) && post.Message != adapter.text.Localize("ru", "MATTERMOST_RUN_ACCEPTED", nil)) {
				t.Fatal("persisted acknowledgement differs from the accepted task")
			}
		}
		t.Log("One inherited acknowledgement persisted in its original thread after lost HTTP 201 and replay")
		return
	}
	for _, audience := range []string{"project", "direct"} {
		t.Run(audience, func(t *testing.T) {
			claim := systemDeliveryFixture(t, adapter)
			claim.BaseUrl, claim.TeamName, claim.ChannelName = "https://"+hostname, "delivery-fixture", "notification-fixture"
			claim.CapabilityKey, claim.SourceCapabilityKey, claim.ApprovalGateRef, claim.ApprovalGateVersion = integrationpackage.MattermostNotificationKey, "", "", 0
			claim.Lease = &cp.WorkLease{Ref: "lease_fixture", Fence: "fence_fixture", Generation: 1}
			claim.CredentialDescriptor = credential
			snap := integrationpackage.MattermostNotificationSnapshot{SubscriptionRef: "mns_fixture", SubscriptionVersion: 1, ScopeDigest: strings.Repeat("c", 64), EventType: "TEST", ProjectRef: "prj_fixture", PublicOrigin: "https://control.example.test", ExpiresAt: time.Now().UTC().Add(time.Hour)}
			if audience == "direct" {
				snap.RecipientUserID, snap.BindingTeamID, snap.BindingChannelID = recipient.ID, team.ID, channel.ID
			}
			digest, err := integrationpackage.MattermostNotificationDigest(snap)
			if err != nil {
				t.Fatal("initial fixture pin")
			}
			claim.MattermostNotification = &cp.MattermostNotificationPin{SubscriptionRef: snap.SubscriptionRef, SubscriptionVersion: 1, ScopeDigest: snap.ScopeDigest, EventType: "TEST", ProjectRef: snap.ProjectRef, PublicOrigin: snap.PublicOrigin, RecipientUserId: snap.RecipientUserID, BindingTeamId: snap.BindingTeamID, BindingChannelId: snap.BindingChannelID, InputDigest: digest, ExpiresAt: timestamppb.New(snap.ExpiresAt)}
			calls := 0
			writesBefore, tls13Before := providerWrites.Load(), tls13Writes.Load()
			begin := func(_ context.Context, input *cp.BeginInteractionDeliveryRequest) (*cp.BeginInteractionDeliveryResponse, error) {
				calls++
				observed := input.GetMattermostNotification()
				if input.GetInputDigest() != digest || observed.GetBotUserId() != bot.UserID || observed.GetTeamId() != team.ID || observed.GetProjectChannelId() != channel.ID || input.GetLeaseRef() != claim.Lease.Ref ||
					input.GetFence() != claim.Lease.Fence || input.GetGeneration() != claim.Lease.Generation ||
					input.GetDeliveryRef() != claim.DeliveryRef {
					return nil, fmt.Errorf("fixture owner pin mismatch")
				}
				return &cp.BeginInteractionDeliveryResponse{DeliveryRef: claim.DeliveryRef, InputDigest: digest, Allowed: calls == 1, AlreadyStarted: calls > 1}, nil
			}
			if audience == "direct" {
				wrong := snap
				wrong.BindingChannelID = team.ID
				wrongDigest, err := integrationpackage.MattermostNotificationDigest(wrong)
				if err != nil {
					t.Fatal("invalid fixture denial pin")
				}
				pin := claim.MattermostNotification
				pin.BindingChannelId, pin.InputDigest = wrong.BindingChannelID, wrongDigest
				if receipt, err := adapter.DeliverNotification(t.Context(), claim, begin); err == nil || receipt != nil || calls != 0 || providerWrites.Load() != writesBefore {
					t.Fatal("mismatched project channel gave a direct notification effect")
				}
				pin.BindingChannelId, pin.InputDigest = snap.BindingChannelID, digest
			}
			denials := 0
			deny := func(_ context.Context, input *cp.BeginInteractionDeliveryRequest) (*cp.BeginInteractionDeliveryResponse, error) {
				denials++
				return &cp.BeginInteractionDeliveryResponse{DeliveryRef: input.GetDeliveryRef(), InputDigest: input.GetInputDigest()}, nil
			}
			if receipt, err := adapter.DeliverNotification(t.Context(), claim, deny); !errors.Is(err, ErrNotificationNotAdmitted) ||
				receipt != nil || denials != 1 || providerWrites.Load() != writesBefore {
				t.Fatal("denied owner admission produced a provider write")
			}
			received, err := adapter.DeliverNotification(t.Context(), claim, begin)
			if err != nil || received.GetBotUserId() != bot.UserID || received.GetPostId() == "" || (audience == "project") != (received.GetChannelId() == channel.ID) {
				t.Fatal("real peer delivery failed or returned mismatched metadata")
			}
			if receipt, err := adapter.DeliverNotification(t.Context(), claim, begin); !errors.Is(err, ErrNotificationNotAdmitted) || receipt != nil || calls != 2 {
				t.Fatal("delivery replay returned invalid owner result")
			}
			var result struct {
				Message string `json:"message"`
				Channel string `json:"channel_id"`
				User    string `json:"user_id"`
			}
			call("GET", "/posts/"+received.GetPostId(), nil, access.Token, 200, &result)
			if result.User != bot.UserID || result.Channel != received.GetChannelId() || result.Message != "Test notification from Kodex.\n\n[Open in Kodex](https://control.example.test/projects/prj_fixture)" {
				t.Fatal("real-provider readback mismatch")
			}
			var posts struct {
				Items map[string]struct {
					Message string `json:"message"`
					User    string `json:"user_id"`
				} `json:"posts"`
			}
			call("GET", "/channels/"+received.GetChannelId()+"/posts", nil, access.Token, 200, &posts)
			matching := 0
			for _, post := range posts.Items {
				if post.Message == result.Message && post.User == bot.UserID {
					matching++
				}
			}
			expectedWrites := int64(1)
			if audience == "direct" {
				expectedWrites++
				var members []struct {
					User string `json:"user_id"`
				}
				call("GET", "/channels/"+received.GetChannelId()+"/members", nil, access.Token, http.StatusOK, &members)
				if len(members) != 2 || !(members[0].User == bot.UserID && members[1].User == recipient.ID ||
					members[1].User == bot.UserID && members[0].User == recipient.ID) {
					t.Fatal("real-provider direct participants mismatch")
				}
			}
			if matching != 1 || posts.Items[received.GetPostId()].Message != result.Message ||
				providerWrites.Load() != writesBefore+expectedWrites || tls13Writes.Load() != tls13Before+expectedWrites {
				t.Fatal("duplicate delivery, missing exact provider post or missing adapter TLS 1.3 evidence")
			}
			t.Log("Exact post persisted once and all adapter writes negotiated TLS 1.3")
			t.Run("lost_response", func(t *testing.T) {
				// После проверки назначения отправляем отдельное событие запуска
				// в установленный канал. Допуск владельца остаётся одноразовым.
				snap.EventType, snap.RunRef = "FINISHED", "run_lost_"+audience
				snap.BotUserID, snap.TeamID, snap.ChannelID = bot.UserID, team.ID, received.GetChannelId()
				digest, err = integrationpackage.MattermostNotificationDigest(snap)
				if err != nil {
					t.Fatal("invalid finished notification pin")
				}
				pin := claim.MattermostNotification
				pin.EventType, pin.RunRef, pin.InputDigest = snap.EventType, snap.RunRef, digest
				pin.BotUserId, pin.TeamId, pin.ChannelId = snap.BotUserID, snap.TeamID, snap.ChannelID
				claim.DeliveryRef, claim.Lease.Ref = "delivery_lost_"+audience, "lease_lost_"+audience
				calls = 0
				writesBefore, tls13Before := providerWrites.Load(), tls13Writes.Load()
				loseCreatedResponse.Store(true)
				defer loseCreatedResponse.Store(false)
				receipt, sendErr := adapter.DeliverNotification(t.Context(), claim, begin)
				success, code := Outcome(sendErr)
				if loseCreatedResponse.Load() || calls != 1 || receipt != nil || success || code != "INTERACTION_UNAVAILABLE" || ConfirmedNoEffect(sendErr) {
					t.Fatal("lost response did not produce an uncertain outcome without a receipt")
				}
				if replay, replayErr := adapter.DeliverNotification(t.Context(), claim, begin); !errors.Is(replayErr, ErrNotificationNotAdmitted) || replay != nil || calls != 2 {
					t.Fatal("repeated admission was not rejected after response loss")
				}
				var history struct {
					Posts map[string]peerPost `json:"posts"`
				}
				call("GET", "/channels/"+snap.ChannelID+"/posts", nil, access.Token, http.StatusOK, &history)
				want := "Work finished.\n\n[Open in Kodex](https://control.example.test/projects/prj_fixture/runs/" + snap.RunRef + "?chat=1)"
				count := 0
				for id, post := range history.Posts {
					if post.Message == want && post.User == bot.UserID && post.Channel == snap.ChannelID && post.Root == "" && id != "" && post.ID == id {
						count++
					}
				}
				if count != 1 || providerWrites.Load() != writesBefore+1 || tls13Writes.Load() != tls13Before+1 {
					t.Fatal("response loss produced a duplicate or missing provider post")
				}
				t.Log("Lost HTTP 201, uncertain outcome, replay denied, one TLS 1.3 write and one persisted post verified")
			})
		})
	}
	peer := peerChannel{adapter: adapter, credential: credential, base: "https://" + hostname, channel: channel.ID, team: team.ID, bot: bot.UserID, author: admin.ID, verified: verified}
	peer.post = func(message, root string) string {
		var post oid
		call("POST", "/posts", map[string]string{"channel_id": channel.ID, "message": message, "root_id": root}, adminToken, 201, &post)
		return post.ID
	}
	peer.read = func(id string) peerPost {
		var post peerPost
		call("GET", "/posts/"+id, nil, access.Token, 200, &post)
		return post
	}
	otherPassword := password()
	call("POST", "/users", map[string]string{"email": "other@example.test", "username": "fixture-other", "password": otherPassword}, adminToken, 201, nil)
	other := call("POST", "/users/login", map[string]string{"login_id": "fixture-other", "password": otherPassword}, "", 200, nil).Get("Token")
	if other == "" {
		t.Fatal("missing participant session")
	}
	call("POST", "/posts", map[string]string{"channel_id": channel.ID, "message": "no channel membership"}, other, http.StatusForbidden, nil)
	writes, protected := providerWrites.Load(), tls13Writes.Load()
	peer.exercise(t)
	if providerWrites.Load()-writes != 3 || tls13Writes.Load()-protected != 3 {
		t.Fatal("unexpected effect count or unprotected request")
	}
}

// exerciseTLS12OnlyPeer proves the production transport rejects a reachable TLS 1.2-only peer.
// The negative control uses an independently trusted localhost listener inside the worker.
// exerciseTLS12OnlyPeer подтверждает отказ штатного транспорта при доступном сервере только с TLS 1.2.
// Для отрицательной проверки используется отдельно доверенный listener внутри тестового контейнера.
func exerciseTLS12OnlyPeer(t *testing.T, adapter *Adapter) {
	t.Helper()
	var requests atomic.Int64
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}
	server.StartTLS()
	defer server.Close()
	control := server.Client()
	defer control.CloseIdleConnections()
	baseline, err := control.Get(server.URL)
	if err != nil {
		t.Fatal("TLS 1.2 control listener is unavailable")
	}
	baseline.Body.Close()
	if baseline.StatusCode != http.StatusNoContent || baseline.TLS == nil || baseline.TLS.Version != tls.VersionTLS12 {
		t.Fatal("TLS 1.2 control listener negotiated an unexpected protocol")
	}
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal("parse local TLS control target")
	}
	transport := adapter.defaultTransport(endpoint).(*http.Transport)
	transport.Proxy = nil
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	transport.TLSClientConfig.RootCAs = roots
	client := &http.Client{Transport: transport, Timeout: 4 * time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Get(server.URL)
	if response != nil {
		response.Body.Close()
	}
	if err == nil || requests.Load() != 1 {
		t.Fatal("adapter negotiated with a TLS 1.2-only listener")
	}
}
