package authorization

import (
	"context"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	api "github.com/codex-k8s/kodex/libs/go/internalrpcauth/gen/internalrpcauthority/v1"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/serviceidentity"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/transportprofile"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// supportFixture authorizes one verified operator and simulates a mid-read revocation.
// supportFixture допускает одного подтверждённого оператора и имитирует отзыв права во время чтения.
type supportFixture struct {
	revoked bool
}

// SupportPrincipal assigns only the fixture subject to an allowed read in the verified session.
// SupportPrincipal назначает только тестового субъекта для допустимого чтения в проверенной сессии.
func (*supportFixture) SupportPrincipal(_ context.Context, p value.Principal, read bool, expected string) (value.Principal, error) {
	if expected != "" && expected != "sv_live_view" {
		return value.Principal{}, errs.ErrSupportViewChanged
	}
	if !read || p.ActorID != "resolved-actor" || p.CredentialSessionDigest != value.SessionDigest("session-fixture") {
		return value.Principal{}, errs.ErrForbidden
	}
	p.SupportActorID, p.ActorID, p.SupportViewRef = p.ActorID, "subject", "view"
	return p, nil
}

// CheckSupportResponse rejects disclosure after revocation and any mismatch with the original admission.
// CheckSupportResponse отклоняет выдачу после отзыва и при несовпадении с исходным допуском.
func (f *supportFixture) CheckSupportResponse(_ context.Context, p value.Principal, success bool) error {
	if f.revoked || !success || p.SupportViewRef != "view" || p.SupportActorID != "resolved-actor" || p.ActorID != "subject" {
		return errs.ErrForbidden
	}
	return nil
}

// TestSupportUnary verifies exact-method policy after trusted admission, ignoring caller hints
// and preventing both invocation of denied methods and disclosure after revocation.
// TestSupportUnary проверяет допуск точного метода после проверки транспорта, игнорирование
// подсказок вызывающего, запрет вызова недопущенных методов и выдачи после отзыва.
func TestSupportUnary(t *testing.T) {
	b := &supportFixture{}
	incoming := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-kodex-support-actor", "spoofed", "x-kodex-session-id", "session-fixture"))
	p := value.Principal{ActorID: "resolved-actor", AuthorityTenant: "org", Permission: "platform.read", CallerWorkload: "control-api-gateway", CorrelationRef: "corr", CredentialRevision: 1, CredentialSessionDigest: value.SessionDigest("session-fixture")}
	call := func(method string, expected codes.Code) {
		t.Helper()
		ctx := context.WithValue(incoming, resolvedPrincipalKey{}, resolvedPrincipal{method: method, principal: p, profile: transportprofile.TrustedCluster})
		result, err := SupportUnary(b)(ctx, nil, &grpc.UnaryServerInfo{FullMethod: method}, func(ctx context.Context, _ any) (any, error) {
			if !supportRead(method) {
				t.Fatalf("unexpected method %s", method)
			}
			principal, err := TrustedPrincipal(ctx, method)
			if err != nil || principal.ActorID != "subject" || principal.SupportActorID != p.ActorID {
				t.Fatalf("invalid trusted identity: %v", err)
			}
			if _, err := Principal(ctx, "other"); err == nil {
				t.Fatal("method binding lost")
			}
			return "ok", nil
		})
		if status.Code(err) != expected || (expected != codes.OK && result != nil) {
			t.Fatalf("unexpected support result %s %v", method, err)
		}
	}
	for _, method := range []string{cp.PlatformCommandService_CreateProject_FullMethodName, cp.PlatformQueryService_GetPlatformEventCursor_FullMethodName, cp.PlatformQueryService_GetRuntimeSecret_FullMethodName, cp.PlatformCommandService_UploadArtifact_FullMethodName, "/unregistered/Read"} {
		call(method, codes.PermissionDenied)
	}
	method := cp.PlatformQueryService_GetBootstrapState_FullMethodName
	call(method, codes.OK)
	b.revoked = true
	call(method, codes.PermissionDenied)
	b.revoked = false
	p.CredentialSessionDigest = ""
	call(method, codes.PermissionDenied)
	if _, _, err := supportContext(incoming, b, method); status.Code(err) != codes.PermissionDenied {
		t.Fatal("metadata admitted without identity")
	}
}

// TestSupportDownloadChecksEveryChunk composes service-v1 admission with a support view, including
// the late installation of the principal after the initial frame has been verified.
// TestSupportDownloadChecksEveryChunk проверяет совместную работу допуска service-v1 и просмотра,
// включая назначение субъекта после подтверждения первого сообщения и отзыв между частями.
func TestSupportDownloadChecksEveryChunk(t *testing.T) {
	method := cp.PlatformCommandService_DownloadArtifactRevision_FullMethodName
	auth, resolver, _, _, ctx := userServiceStreamFixture(t, serviceidentity.Binding{CallerSPIFFEID: "spiffe://kodex.local/ns/kodex-system/sa/control-api-gateway", FullMethod: method, OperationID: "artifact.download", Permission: "artifact.download", ActorMode: serviceidentity.UserActor}, "")
	b := &supportFixture{}
	md, _ := metadata.FromIncomingContext(ctx)
	md.Set("x-kodex-support-view", "sv_live_view")
	transport := &streamTransportFixture{ctx: metadata.NewIncomingContext(ctx, md)}
	info := &grpc.StreamServerInfo{FullMethod: method, IsServerStream: true}
	err := ServiceIdentityStream(auth, resolver)(nil, transport, info, func(server any, stream grpc.ServerStream) error {
		return SupportStream(b)(server, stream, info, func(_ any, view grpc.ServerStream) error {
			if err := view.RecvMsg(&cp.DownloadArtifactRevisionRequest{}); err != nil {
				t.Fatal(err)
			}
			if p, err := Principal(view.Context(), method); err != nil || p.ActorID != "subject" {
				t.Fatalf("missing subject: %v", err)
			}
			if err := view.SendMsg(&cp.DownloadArtifactResponse{}); err != nil {
				t.Fatal(err)
			}
			b.revoked = true
			return view.SendMsg(&cp.DownloadArtifactResponse{})
		})
	})
	if status.Code(err) != codes.PermissionDenied || transport.sent != 1 {
		t.Fatalf("sent=%d err=%v", transport.sent, err)
	}
}

// TestSupportLegacySession requires signed OIDC origin and credential revision for the browser,
// leaving runtime execution provenance distinct even for work originally launched by a user.
// TestSupportLegacySession требует подтверждённого происхождения OIDC и ревизии для браузера,
// сохраняя различие с происхождением задания даже при запуске человеком.
func TestSupportLegacySession(t *testing.T) {
	proof := &api.AuthorityProvenance{Source: api.AuthoritySource_AUTHORITY_SOURCE_OIDC_SESSION, Revision: 7, Reference: "verified-session"}
	v := &api.VerifiedAuthorizationContext{ContractVersion: 1, Audience: expectedAudience, TargetWorkloadId: expectedWorkloadID, FullMethod: "method", Permission: "read", Jti: "trace", CallerWorkloadId: "control-api-gateway", CallerCredentialRevision: 7, Authority: &api.CallerAuthority{ActorKind: api.ActorKind_ACTOR_KIND_HUMAN, Actor: &api.AuthorityIdentity{Id: "actor", Provenance: proof}, Tenant: &api.AuthorityIdentity{Id: "org"}}}
	if p, err := legacyPrincipal(v, "method"); err != nil || p.CredentialSessionDigest != value.SessionDigest("verified-session") {
		t.Fatalf("session missing: %v", err)
	}
	proof.Revision++
	if _, err := legacyPrincipal(v, "method"); err == nil {
		t.Fatal("mismatched credential accepted")
	}
	proof.Revision--
	proof.Source = api.AuthoritySource_AUTHORITY_SOURCE_RUNTIME_EXECUTION
	if _, err := legacyPrincipal(v, "method"); err == nil {
		t.Fatal("browser accepted non-session origin")
	}
	v.CallerWorkloadId = "runtime-controller"
	if p, err := legacyPrincipal(v, "method"); err != nil || p.CredentialSessionDigest != "" {
		t.Fatalf("invalid runtime origin: %v", err)
	}
}
