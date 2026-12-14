package httptransport

import (
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestProviderRouteRegistrationView preserves exact owner receipt metadata and rejects malformed
// state and source bindings before they can become a successful browser response.
// TestProviderRouteRegistrationView сохраняет метаданные квитанции владельца и отклоняет
// недопустимое состояние и привязки до успешного ответа браузеру.
func TestProviderRouteRegistrationView(t *testing.T) {
	at := time.Date(2026, 12, 14, 8, 30, 0, 0, time.UTC)
	receipt := &cp.ProviderRouteRegistration{
		Ref: "preg_" + strings.Repeat("x", 24), ProviderId: "test-provider", DefinitionKey: "opencode-test-provider",
		Version: 3, State: "PUBLISHED", RegistrationSha256: strings.Repeat("a", 64),
		SubmittedAt: timestamppb.New(at), UpdatedAt: timestamppb.New(at.Add(time.Minute)),
	}
	view, ok := providerRouteRegistrationView(receipt)
	if !ok || view.Ref != receipt.Ref || view.Version != 3 || string(view.State) != "PUBLISHED" ||
		view.RegistrationSha256 != receipt.RegistrationSha256 || !view.SubmittedAt.Equal(at) {
		t.Fatal("valid owner receipt was not projected exactly")
	}
	for name, change := range map[string]func(*cp.ProviderRouteRegistration){
		"invalid locator":        func(value *cp.ProviderRouteRegistration) { value.Ref = "unknown" },
		"foreign definition":     func(value *cp.ProviderRouteRegistration) { value.DefinitionKey = "opencode-foreign" },
		"uppercase fingerprint":  func(value *cp.ProviderRouteRegistration) { value.RegistrationSha256 = strings.Repeat("A", 64) },
		"inexact version number": func(value *cp.ProviderRouteRegistration) { value.Version = 1 << 53 },
		"undefined state":        func(value *cp.ProviderRouteRegistration) { value.State = "SUCCESS" },
		"inverted chronology":    func(value *cp.ProviderRouteRegistration) { value.UpdatedAt = timestamppb.New(at.Add(-time.Minute)) },
		"failure on success":     func(value *cp.ProviderRouteRegistration) { value.ProblemCode = "CATALOG_CHANGED" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := proto.CloneOf(receipt)
			change(changed)
			if _, ok := providerRouteRegistrationView(changed); ok {
				t.Fatal("invalid receipt reached the browser projection")
			}
		})
	}
}
