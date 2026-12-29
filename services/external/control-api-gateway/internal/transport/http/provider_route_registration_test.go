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

// TestProviderRouteReviewLocalDiscovery permits an empty list only before authenticated local discovery.
// TestProviderRouteReviewLocalDiscovery допускает пустой список до проверки локального сервера с ключом.
func TestProviderRouteReviewLocalDiscovery(t *testing.T) {
	input := &cp.ProviderRouteReview{Step: "VERIFIED", BaseUrl: "http://192.168.10.50:8080/v1", Protocol: "CHAT_COMPLETIONS",
		Addresses: []string{"192.168.10.50/32"}, PlanSha256: strings.Repeat("a", 64), ExpiresAt: timestamppb.New(time.Now().Add(time.Minute))}
	review, ok := providerRouteReviewView(input, "SUBMITTED")
	if !ok || review.ModelIds == nil || *review.ModelIds == nil || len(*review.ModelIds) != 0 {
		t.Fatal("local decision lost its empty discovery list")
	}
	for _, base := range []string{"https://api.example.com/v1", "http://127.0.0.1:8080/v1", "http://8.8.8.8:8080/v1"} {
		proposal := proto.CloneOf(input)
		proposal.BaseUrl = base
		if _, ok := providerRouteReviewView(proposal, "SUBMITTED"); ok {
			t.Fatalf("unqualified discovery route: %s", base)
		}
	}
	input.ModelIds = []string{"unverified"}
	if _, ok := providerRouteReviewView(input, "SUBMITTED"); ok {
		t.Fatal("unobserved model leaked into the review")
	}
}
