package integration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/credentialfs"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// workflowFixture binds two unrelated synthetic credentials to one short-lived immutable receipt target.
// workflowFixture привязывает два независимых тестовых ключа к одному временному неизменяемому назначению.
func workflowFixture(t *testing.T) (*Adapter, *cp.WorkflowDeliveryWork, *cp.BeginWorkflowDeliveryResponse) {
	t.Helper()
	root := t.TempDir()
	store, err := credentialfs.New(root)
	if err != nil {
		t.Fatal(err)
	}
	revision := func(name, value string) *cp.IntegrationCredentialRevision {
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0440); err != nil {
			t.Fatal(err)
		}
		return &cp.IntegrationCredentialRevision{Ref: "icr_" + name, Revision: 1, SecretRef: exactCredentialSecretPrefix + name, SecretUid: "3f18ba8c-8829-4c7f-8350-b8ed65f80d41", SecretResourceVersion: "18", ContentSha256: fmt.Sprintf("%x", sha256.Sum256([]byte(value)))}
	}
	body := []byte(`{"result":{"number":"9007199254740993"},"files":[{"path":"report/a.pdf","content":"YWJj"}]}`)
	attempt := &cp.WorkflowDeliveryAttempt{DeliveryId: "delivery-2589", DeliveryRef: "wd_2589", ConnectionRef: "int_2589", ConnectionVersion: 1, Attempt: 1, WorkloadInstance: "ig-1", BodySha256: fmt.Sprintf("%x", sha256.Sum256(body)), Lease: &cp.WorkLease{Ref: "lease", Fence: "test-fence", Generation: 1, ExpiresAt: timestamppb.New(time.Now().Add(time.Minute))}}
	permit := &cp.BeginWorkflowDeliveryResponse{Attempt: proto.CloneOf(attempt), Admitted: true, AuthorizedUntil: timestamppb.New(time.Now().Add(30 * time.Second)), BaseUrl: "https://gitlab.example.invalid", ResourcePath: "/workflow/delivery", AuthScheme: workflowBearer, SigningCredential: revision("signing", strings.Repeat("x", 40)), BearerCredential: revision("bearer", "synthetic-receiver")}
	return &Adapter{credentials: store}, &cp.WorkflowDeliveryWork{Attempt: attempt, BodyJson: body}, permit
}

// workflowDeferredAck selects a receiver that commits the first request before replying only to a duplicate.
// workflowDeferredAck выбирает приёмник, который фиксирует первый запрос и отвечает только на повтор.
const workflowDeferredAck = -1

// writeInvalidWorkflowStatus simulates a three-digit response outside the valid HTTP range over the same TLS connection.
// writeInvalidWorkflowStatus передаёт недопустимый трёхзначный ответ HTTP через то же соединение TLS.
func writeInvalidWorkflowStatus(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "HTTP/1.1 099 Invalid\r\nContent-Length: 0\r\n\r\n"); err != nil {
		t.Error(err)
	}
}

// TestNativeHTTPSProcessWorkflowDelivery exercises actual TLS and the native CONNECT policy for both classes of operator pins.
// A disposable receiver validates the exact signature, then simulates refusals and a dropped acknowledgement with a call counter.
// TestNativeHTTPSProcessWorkflowDelivery проверяет TLS и политику CONNECT для обоих классов закреплённых адресов.
// Временный получатель сверяет точную подпись, воспроизводит отказы и потерю ответа и считает запросы.
func TestNativeHTTPSProcessWorkflowDelivery(t *testing.T) {
	binary := os.Getenv("KODEX_TEST_NATIVE_GATEWAY_BINARY")
	if binary == "" {
		t.Skip("run make test-native-integration-egress")
	}
	if info, err := os.Lstat(binary); err != nil || !info.Mode().IsRegular() || !filepath.IsAbs(binary) {
		t.Fatal("invalid native test binary")
	}
	for _, profile := range []string{"", "public-pin"} {
		t.Run("pin-"+profile, func(t *testing.T) {
			ad, work, permit := workflowFixture(t)
			certificate, roots := nativeHTTPSCertificate(t)
			var calls, status atomic.Int32
			var accepted atomic.Bool
			release := make(chan struct{})
			api := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				payload, err := io.ReadAll(r.Body)
				stamp := r.Header.Get("X-Kodex-Timestamp")
				code := status.Load()
				id := "delivery-2589"
				if code == workflowDeferredAck {
					id = "delivery-2589-once"
				}
				mac := hmac.New(sha256.New, bytes.Repeat([]byte("x"), 40))
				fmt.Fprintf(mac, "v1\n%s\n%s\nhttps://gitlab.example.invalid/workflow/delivery\n%s", stamp, id, payload)
				expectedBearer := "Bearer synthetic-receiver"
				if profile == "" {
					expectedBearer = ""
				}
				if err != nil || !bytes.Equal(payload, work.BodyJson) || r.Method != "POST" || r.ProtoMajor != 1 || r.Host != "gitlab.example.invalid" || r.URL.RequestURI() != "/workflow/delivery" || r.TLS == nil || r.TLS.ServerName != r.Host || r.TLS.Version != tls.VersionTLS13 ||
					r.Header.Get("Authorization") != expectedBearer || r.Header.Get("X-Kodex-Delivery") != id || r.Header.Get("Idempotency-Key") != id ||
					r.Header.Get("X-Kodex-Signature") != "v1="+hex.EncodeToString(mac.Sum(nil)) || stamp == "" {
					t.Error("wrong signed request")
					w.WriteHeader(403)
					return
				}
				if code == workflowDeferredAck {
					// Hold the first acknowledgement beyond the deadline. The same key and bytes must yield a duplicate receipt.
					// Задерживаем первый ответ до таймаута. Для того же ключа и байтов возвращаем подтверждение повтора.
					if accepted.CompareAndSwap(false, true) {
						<-release
						return
					}
					w.WriteHeader(http.StatusOK)
					return
				}
				if code == 0 {
					panic(http.ErrAbortHandler)
				}
				if code == 99 {
					writeInvalidWorkflowStatus(t, w)
					return
				}
				if code >= 300 && code < 400 {
					w.Header().Set("Location", "https://gitlab.example.invalid/second")
				}
				w.Header().Set("Retry-After", "15")
				w.WriteHeader(int(code))
				_, _ = io.WriteString(w, "ignored receiver data")
			}))
			api.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate}}
			api.Config.ErrorLog = log.New(io.Discard, "", 0)
			api.EnableHTTP2 = true
			api.StartTLS()
			defer api.Close()
			defer close(release)
			listener := nativeProcessListener(t, binary, api.Listener.Addr().String(), profile)
			base := &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if "http://"+addr != nativeProxyURL {
					t.Error("proxy escaped")
					return nil, net.ErrClosed
				}
				return (&net.Dialer{}).DialContext(ctx, network, listener)
			}}
			if profile == "" {
				permit.AuthScheme = "HMAC_SHA256"
				permit.BearerCredential = nil
			}
			bind := func() {
				var e error
				ad.nativeHTTPClient, e = newNativeHTTPClient(nativeProxyURL, base, 3*time.Second)
				if e != nil {
					t.Fatal(e)
				}
			}
			bind()
			for _, tc := range []struct {
				code    int32
				outcome string
				retry   int32
			}{
				{202, WorkflowDelivered, 0}, {204, WorkflowDelivered, 0},
				{301, "REJECTED", 0}, {302, "REJECTED", 0}, {303, "REJECTED", 0}, {307, "REJECTED", 0}, {308, "REJECTED", 0},
				{403, "REJECTED", 0}, {409, "REJECTED", 0}, {429, "RATE_LIMITED", 15},
				{408, WorkflowUnknown, 0}, {500, WorkflowUnknown, 0}, {502, WorkflowUnknown, 0}, {503, WorkflowUnknown, 15},
				{504, WorkflowUnknown, 0}, {999, WorkflowUnknown, 0}, {0, WorkflowUnknown, 0},
			} {
				before := calls.Load()
				status.Store(tc.code)
				got := ad.SendWorkflowDelivery(t.Context(), work, permit)
				if got.Outcome != tc.outcome || got.HTTPStatus != tc.code || got.RetryAfterSeconds != tc.retry || calls.Load() != before+1 {
					t.Fatalf("status %d outcome %+v attempts %d", tc.code, got, calls.Load()-before)
				}
			}
			before := calls.Load()
			status.Store(99)
			if got := ad.SendWorkflowDelivery(t.Context(), work, permit); got != (WorkflowDeliveryResult{Outcome: WorkflowUnknown}) || calls.Load() != before+1 {
				t.Fatalf("invalid status escaped into receipt: %+v", got)
			}
			t.Run("timeout-and-owner-retry", func(t *testing.T) {
				before := calls.Load()
				status.Store(workflowDeferredAck)
				once, grant := proto.CloneOf(work), proto.CloneOf(permit)
				once.Attempt.DeliveryId = "delivery-2589-once"
				grant.Attempt = proto.CloneOf(once.Attempt)
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				got := ad.SendWorkflowDelivery(ctx, once, grant)
				if ctx.Err() != context.DeadlineExceeded || !accepted.Load() || calls.Load() != before+1 || got != (WorkflowDeliveryResult{Outcome: WorkflowUnknown}) {
					t.Fatalf("unconfirmed delivery: %+v, calls %d", got, calls.Load()-before)
				}
				once.Attempt.Attempt++
				once.Attempt.Lease.Generation++
				once.Attempt.Lease.Fence = "next-test-fence"
				if got = ad.SendWorkflowDelivery(t.Context(), once, grant); got.Outcome != WorkflowNotSent || calls.Load() != before+1 {
					t.Fatal("stale authorization permitted a retry")
				}
				grant.Attempt = proto.CloneOf(once.Attempt)
				got = ad.SendWorkflowDelivery(t.Context(), once, grant)
				if got != (WorkflowDeliveryResult{Outcome: WorkflowDelivered, HTTPStatus: 200}) || calls.Load() != before+2 {
					t.Fatalf("authorized retry: %+v, calls %d", got, calls.Load()-before)
				}
			})
			before = calls.Load()
			status.Store(202)
			base.TLSClientConfig.RootCAs = x509.NewCertPool()
			bind()
			if ad.SendWorkflowDelivery(t.Context(), work, permit).Outcome != WorkflowNotSent || calls.Load() != before {
				t.Fatal("untrusted CA was accepted")
			}
			base.TLSClientConfig.RootCAs = roots
			bind()
			permit.BaseUrl = "https://unlisted.example.invalid"
			if ad.SendWorkflowDelivery(t.Context(), work, permit).Outcome != WorkflowNotSent || calls.Load() != before {
				t.Fatal("unknown target was accepted")
			}
		})
	}
}

// TestWorkflowDeliveryRejectsInvalidInputs verifies that no malformed claim or missing credential can start a connection.
// TestWorkflowDeliveryRejectsInvalidInputs проверяет отсутствие соединений при ошибках допуска или привязки ключей.
func TestWorkflowDeliveryRejectsInvalidInputs(t *testing.T) {
	for _, scenario := range []string{"scope", "hash", "invalidJSON", "duplicate", "oversize", "expired", "generation", "redirect", "query", "origin", "key", "same", "mode", "missing", "disabled", "unknown", "denied"} {
		t.Run(scenario, func(t *testing.T) {
			ad, w, p := workflowFixture(t)
			tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}, DialContext: func(context.Context, string, string) (net.Conn, error) {
				t.Error("unexpected network")
				return nil, net.ErrClosed
			}}
			ad.nativeHTTPClient, _ = newNativeHTTPClient(nativeProxyURL, tr, time.Second)
			switch scenario {
			case "scope":
				p.Attempt.ConnectionVersion++
			case "hash":
				w.BodyJson[0] = ' '
			case "invalidJSON", "duplicate", "oversize":
				w.BodyJson = []byte(`{"a":1,"a":2}`)
				if scenario == "invalidJSON" {
					w.BodyJson = []byte("null")
				}
				if scenario == "oversize" {
					w.BodyJson = append(w.BodyJson, bytes.Repeat([]byte(" "), 2<<20)...)
				}
				w.Attempt.BodySha256 = fmt.Sprintf("%x", sha256.Sum256(w.BodyJson))
				p.Attempt.BodySha256 = w.Attempt.BodySha256
			case "expired":
				p.AuthorizedUntil = timestamppb.New(time.Now().Add(-time.Second))
			case "generation":
				p.Attempt.Lease.Generation++
			case "redirect":
				p.ResourcePath = "//other.test"
			case "query":
				p.ResourcePath = "/path?url=other"
			case "origin":
				p.BaseUrl = "https://127.0.0.1"
			case "key":
				p.SigningCredential.ContentSha256 = strings.Repeat("0", 64)
			case "same":
				p.BearerCredential = p.SigningCredential
			case "mode":
				p.AuthScheme = "UNKNOWN"
			case "missing":
				p.BearerCredential = nil
			case "disabled":
				ad.nativeHTTPClient = nil
			case "unknown":
				p.ProtoReflect().SetUnknown([]byte{120, 1})
			case "denied":
				p.Admitted = false
			}
			if ad.SendWorkflowDelivery(t.Context(), w, p).Outcome != WorkflowNotSent {
				t.Fatal("invalid request accepted")
			}
		})
	}
}

// TestWorkflowResponse keeps owner receipts valid and ignores ambiguous or unrelated retry hints.
// TestWorkflowResponse проверяет допустимость квитанций и исключает неоднозначные и неприменимые сроки повтора.
func TestWorkflowResponse(t *testing.T) {
	for _, tc := range []struct {
		code   int
		delays []string
		want   WorkflowDeliveryResult
	}{
		{99, nil, WorkflowDeliveryResult{Outcome: WorkflowUnknown}},
		{1000, nil, WorkflowDeliveryResult{Outcome: WorkflowUnknown}},
		{999, nil, WorkflowDeliveryResult{Outcome: WorkflowUnknown, HTTPStatus: 999}},
		{429, []string{"2", "3"}, WorkflowDeliveryResult{Outcome: "RATE_LIMITED", HTTPStatus: 429}},
		{503, []string{"2", "3"}, WorkflowDeliveryResult{Outcome: WorkflowUnknown, HTTPStatus: 503}},
		{503, []string{"86401"}, WorkflowDeliveryResult{Outcome: WorkflowUnknown, HTTPStatus: 503, RetryAfterSeconds: 86401}},
		{502, []string{"10"}, WorkflowDeliveryResult{Outcome: WorkflowUnknown, HTTPStatus: 502}},
	} {
		got := workflowResponse(&http.Response{StatusCode: tc.code, Header: http.Header{"Retry-After": tc.delays}})
		if got != tc.want {
			t.Errorf("status %d delays %v: got %+v, want %+v", tc.code, tc.delays, got, tc.want)
		}
	}
}

// TestWorkflowDelay preserves both HTTP date and delta forms without truncating a receiver's long wait to a day.
// TestWorkflowDelay проверяет дату HTTP и задержку в секундах без сокращения большого интервала до суток.
func TestWorkflowDelay(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 450000000, time.UTC)
	for raw, expected := range map[string]int32{
		"15": 15, "86401": 86401, "999999999999": 2147483647, "-3": 0, "invalid": 0,
		now.Add(17 * time.Second).Format(http.TimeFormat): 17,
		now.Add(-time.Second).Format(http.TimeFormat):     0,
	} {
		if got := workflowDelay(raw, now); got != expected {
			t.Errorf("delay %q = %d, expected %d", raw, got, expected)
		}
	}
}
