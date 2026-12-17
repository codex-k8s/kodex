package controlplaneclient

import (
	"context"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// serviceIdentityClientStream supplies a synthetic client stream without opening a connection in interceptor tests.
// serviceIdentityClientStream предоставляет искусственный клиентский поток без соединения в тестах interceptor.
type serviceIdentityClientStream struct{ grpc.ClientStream }

// TestServiceIdentityForwardsExplicitContextOnceWithoutLegacy verifies header replacement and absence of fallback or retry.
// TestServiceIdentityForwardsExplicitContextOnceWithoutLegacy проверяет замену заголовков и отсутствие запасного пути либо повтора.
func TestServiceIdentityForwardsExplicitContextOnceWithoutLegacy(t *testing.T) {
	const method = "/example.v1.Service/Read"
	ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("authorization", "stale", "x-kodex-authorization", "stale", "x-kodex-project-ref", "foreign"))
	ctx, err := WithApplicationGrant(ctx, "synthetic-user-credential")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = WithProjectReference(ctx, "prj_abcdefghijk")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = serviceIdentityUnary(operationSet{method: "project.read"}, map[string]struct{}{"project.read": {}})(ctx, method, nil, nil, nil, func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
		calls++
		md, _ := metadata.FromOutgoingContext(ctx)
		if len(md.Get("x-kodex-authorization")) != 0 || len(md.Get("authorization")) != 1 || md.Get("authorization")[0] != "Bearer synthetic-user-credential" || md.Get("x-kodex-project-ref")[0] != "prj_abcdefghijk" || md.Get("x-kodex-rpc-profile")[0] != "service-v1" {
			t.Fatal("incorrect service metadata")
		}
		return status.Error(codes.Unavailable, "synthetic unavailable")
	})
	if status.Code(err) != codes.Unavailable || calls != 1 {
		t.Fatal("unexpected fallback or retry")
	}
}

// TestServiceIdentityRejectsMissingProjectBeforeInvoke ensures a required project pin fails before invoking the transport.
// TestServiceIdentityRejectsMissingProjectBeforeInvoke проверяет отказ без обязательного project pin до вызова transport.
func TestServiceIdentityRejectsMissingProjectBeforeInvoke(t *testing.T) {
	called := false
	err := serviceIdentityUnary(operationSet{"/example.v1.Service/Read": "project.read"}, map[string]struct{}{"project.read": {}})(t.Context(), "/example.v1.Service/Read", nil, nil, nil, func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error {
		called = true
		return nil
	})
	if status.Code(err) != codes.InvalidArgument || called {
		t.Fatal("missing project reached transport")
	}
}

// TestServiceIdentityAllowsExactArtifactUploadStream verifies the allowed client-stream shape and bound metadata.
// TestServiceIdentityAllowsExactArtifactUploadStream проверяет разрешённую форму исходящего потока и привязанные метаданные.
func TestServiceIdentityAllowsExactArtifactUploadStream(t *testing.T) {
	method := cp.PlatformCommandService_UploadArtifact_FullMethodName
	ctx, err := WithApplicationGrant(t.Context(), "synthetic-user-credential")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = WithProjectReference(ctx, "prj_abcdefghijk")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	stream, err := serviceIdentityStream(operationSet{method: "platform.command.artifacts.upload"}, map[string]struct{}{"platform.command.artifacts.upload": {}})(
		ctx, &grpc.StreamDesc{ClientStreams: true}, nil, method,
		func(ctx context.Context, _ *grpc.StreamDesc, _ *grpc.ClientConn, _ string, _ ...grpc.CallOption) (grpc.ClientStream, error) {
			calls++
			md, _ := metadata.FromOutgoingContext(ctx)
			if md.Get("x-kodex-rpc-profile")[0] != "service-v1" || md.Get("x-kodex-project-ref")[0] != "prj_abcdefghijk" || md.Get("authorization")[0] != "Bearer synthetic-user-credential" {
				t.Fatal("artifact upload stream metadata is incomplete")
			}
			return serviceIdentityClientStream{}, nil
		},
	)
	if err != nil || stream == nil || calls != 1 {
		t.Fatalf("artifact upload stream rejected: calls=%d err=%v", calls, err)
	}
}

// TestServiceIdentityAllowsExactAgentAvatarUploadStream covers the separate registered avatar upload method.
// TestServiceIdentityAllowsExactAgentAvatarUploadStream проверяет отдельный зарегистрированный метод загрузки аватара.
func TestServiceIdentityAllowsExactAgentAvatarUploadStream(t *testing.T) {
	method := cp.PlatformCommandService_UploadAgentAvatar_FullMethodName
	ctx, err := WithApplicationGrant(t.Context(), "synthetic-user-credential")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = WithProjectReference(ctx, "prj_abcdefghijk")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	stream, err := serviceIdentityStream(operationSet{method: "platform.command.agents.avatar.upload"}, map[string]struct{}{"platform.command.agents.avatar.upload": {}})(
		ctx, &grpc.StreamDesc{ClientStreams: true}, nil, method,
		func(ctx context.Context, _ *grpc.StreamDesc, _ *grpc.ClientConn, _ string, _ ...grpc.CallOption) (grpc.ClientStream, error) {
			calls++
			md, _ := metadata.FromOutgoingContext(ctx)
			if md.Get("x-kodex-rpc-profile")[0] != "service-v1" || md.Get("x-kodex-project-ref")[0] != "prj_abcdefghijk" || md.Get("authorization")[0] != "Bearer synthetic-user-credential" {
				t.Fatal("agent avatar upload stream metadata is incomplete")
			}
			return serviceIdentityClientStream{}, nil
		},
	)
	if err != nil || stream == nil || calls != 1 {
		t.Fatalf("agent avatar upload stream rejected: calls=%d err=%v", calls, err)
	}
}

// TestServiceIdentityAllowsExactArtifactDownloadStream verifies server-stream direction and explicit grant/project metadata.
// TestServiceIdentityAllowsExactArtifactDownloadStream проверяет направление входящего потока и явные grant/project метаданные.
func TestServiceIdentityAllowsExactArtifactDownloadStream(t *testing.T) {
	method := cp.PlatformCommandService_DownloadArtifact_FullMethodName
	ctx, err := WithApplicationGrant(t.Context(), "synthetic-user-credential")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = WithProjectReference(ctx, "prj_abcdefghijk")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	stream, err := serviceIdentityStream(operationSet{method: "platform.command.artifacts.download"}, map[string]struct{}{"platform.command.artifacts.download": {}})(
		ctx, &grpc.StreamDesc{ServerStreams: true}, nil, method,
		func(ctx context.Context, _ *grpc.StreamDesc, _ *grpc.ClientConn, _ string, _ ...grpc.CallOption) (grpc.ClientStream, error) {
			calls++
			md, _ := metadata.FromOutgoingContext(ctx)
			if md.Get("x-kodex-rpc-profile")[0] != "service-v1" || md.Get("x-kodex-project-ref")[0] != "prj_abcdefghijk" || md.Get("authorization")[0] != "Bearer synthetic-user-credential" {
				t.Fatal("artifact download stream metadata is incomplete")
			}
			return serviceIdentityClientStream{}, nil
		},
	)
	if err != nil || stream == nil || calls != 1 {
		t.Fatalf("artifact download stream rejected: calls=%d err=%v", calls, err)
	}
}

// TestServiceIdentityRejectsArtifactDownloadWithWrongStreamShape rejects a client-stream disguise for a download method.
// TestServiceIdentityRejectsArtifactDownloadWithWrongStreamShape отвергает маскировку метода скачивания под исходящий поток.
func TestServiceIdentityRejectsArtifactDownloadWithWrongStreamShape(t *testing.T) {
	method := cp.PlatformCommandService_DownloadArtifact_FullMethodName
	called := false
	_, err := serviceIdentityStream(operationSet{method: "platform.command.artifacts.download"}, nil)(
		t.Context(), &grpc.StreamDesc{ClientStreams: true}, nil, method,
		func(context.Context, *grpc.StreamDesc, *grpc.ClientConn, string, ...grpc.CallOption) (grpc.ClientStream, error) {
			called = true
			return serviceIdentityClientStream{}, nil
		},
	)
	if status.Code(err) != codes.PermissionDenied || called {
		t.Fatal("artifact download with wrong stream shape reached transport")
	}
}

// TestServiceIdentityRejectsUnknownClientStream keeps unregistered upload methods from reaching the transport.
// TestServiceIdentityRejectsUnknownClientStream не пропускает незарегистрированный метод загрузки в transport.
func TestServiceIdentityRejectsUnknownClientStream(t *testing.T) {
	called := false
	_, err := serviceIdentityStream(operationSet{"/example.v1.Service/Upload": "unknown.upload"}, nil)(
		t.Context(), &grpc.StreamDesc{ClientStreams: true}, nil, "/example.v1.Service/Upload",
		func(context.Context, *grpc.StreamDesc, *grpc.ClientConn, string, ...grpc.CallOption) (grpc.ClientStream, error) {
			called = true
			return serviceIdentityClientStream{}, nil
		},
	)
	if status.Code(err) != codes.PermissionDenied || called {
		t.Fatal("unknown client stream reached transport")
	}
}

// TestServiceIdentityOrdinaryReadinessDoesNotRequireLegacyIssuer keeps ordinary readiness independent of the old issuer.
// TestServiceIdentityOrdinaryReadinessDoesNotRequireLegacyIssuer проверяет независимость обычной readiness от прежнего issuer.
func TestServiceIdentityOrdinaryReadinessDoesNotRequireLegacyIssuer(t *testing.T) {
	client := &Client{serviceIdentity: true}
	if err := client.CheckLocalAuthority(t.Context()); err != nil {
		t.Fatalf("ordinary service readiness depends on legacy issuer: %v", err)
	}
}

// TestServiceProjectOperationsAcceptsRegisteredProofOperation allows a project pin for an explicitly registered proof method.
// TestServiceProjectOperationsAcceptsRegisteredProofOperation разрешает project pin для явно зарегистрированного proof-метода.
func TestServiceProjectOperationsAcceptsRegisteredProofOperation(t *testing.T) {
	projects, err := serviceProjectOperations(
		operationSet{"/controlplane.v1.Runtime/Claim": "runtime.claim"},
		map[string]string{"runtime.credentials.materialize": "/secretbroker.v1.Runtime/Materialize"},
		map[string]struct{}{"runtime.credentials.materialize": {}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := projects["runtime.credentials.materialize"]; !ok {
		t.Fatal("registered proof operation is missing")
	}
}

// TestServiceProjectOperationsRejectsUnknownOperation closes configuration when a project-required operation has no registration.
// TestServiceProjectOperationsRejectsUnknownOperation закрывает конфигурацию при отсутствии регистрации обязательной проектной операции.
func TestServiceProjectOperationsRejectsUnknownOperation(t *testing.T) {
	_, err := serviceProjectOperations(
		operationSet{"/controlplane.v1.Runtime/Claim": "runtime.claim"},
		map[string]string{"runtime.credentials.materialize": "/secretbroker.v1.Runtime/Materialize"},
		map[string]struct{}{"runtime.credentials.unknown": {}},
	)
	if err == nil || err.Error() != "service project operation is not registered" {
		t.Fatalf("unknown operation must be rejected: %v", err)
	}
}

// TestCompletionServiceStreamShape permits the registered upload only in the controller direction.
// TestCompletionServiceStreamShape разрешает зарегистрированную загрузку только со стороны контроллера.
func TestCompletionServiceStreamShape(t *testing.T) {
	const method = cp.RuntimeWorkService_CompleteExecution_FullMethodName
	call := serviceIdentityStream(operationSet{method: "platform.runtime.execution.complete"}, nil)
	calls := 0
	next := func(ctx context.Context, _ *grpc.StreamDesc, _ *grpc.ClientConn, _ string, _ ...grpc.CallOption) (grpc.ClientStream, error) {
		calls++
		md, _ := metadata.FromOutgoingContext(ctx)
		if len(md.Get("authorization")) != 0 || len(md.Get("x-kodex-rpc-profile")) != 1 {
			t.Fatal("unexpected service credentials")
		}
		return serviceIdentityClientStream{}, nil
	}
	for _, shape := range []*grpc.StreamDesc{nil, {}, {ServerStreams: true}, {ClientStreams: true, ServerStreams: true}} {
		if _, err := call(t.Context(), shape, nil, method, next); status.Code(err) != codes.PermissionDenied {
			t.Fatal("invalid stream direction", err)
		}
	}
	if _, err := call(t.Context(), &grpc.StreamDesc{ClientStreams: true}, nil, method, next); err != nil || calls != 1 {
		t.Fatal("registered completion rejected", err)
	}
}
