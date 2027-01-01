package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// sentryExchange specifies one expected request and a synthetic provider response independent of the adapter.
// sentryExchange задаёт ожидаемый запрос и независимый от адаптера синтетический ответ провайдера.
type sentryExchange struct {
	method, uri, body string
	status            int
	response          string
}

// sentryTranscript fixes the complete read/write order, request payload and expected receipt reference for each operation.
// sentryTranscript задаёт порядок чтений и записей, тело запроса и ссылку в квитанции для каждого действия.
func sentryTranscript(t *testing.T, operation string) ([]sentryExchange, string) {
	t.Helper()
	const (
		org          = "/api/0/organizations/fixture-org/"
		project      = "/api/0/projects/fixture-org/fixture-project/"
		issue        = org + "issues/17/"
		workflow     = org + "workflows/31/"
		eventID      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		organization = `{"id":"1","name":"Beta","slug":"fixture-org","features":[]}`
		projectInfo  = `{"id":"3","slug":"fixture-project","name":"Tools","organization":` + organization + `,"teams":[],"options":{"internal":"hidden-field"}}`
		group        = `{"id":"17","title":"Failure","shortId":"TEST-1","status":"unresolved","project":{"id":"3","slug":"fixture-project"},"assignedTo":null}`
		currentToken = `{"version":"0","auth":{"scopes":["event:write","event:read","project:read","project:releases","alerts:write","org:read"]},"user":{"id":"7","name":"hidden-field"}}`
		event        = `{"eventID":"` + eventID + `","id":"` + eventID + `","groupID":"17","projectID":"3","platform":"go","title":"Failure","user":null,"entries":[{"type":"exception","data":{"values":[{"type":"Error","value":"Check","stacktrace":{"frames":[{"filename":"main.go","lineNo":23,"colNo":null,"vars":{"local":"hidden-field"}}]}}]}}]}`
		comment      = `{"id":"21","type":"note","user":{"id":"7","email":"hidden-field"},"data":{"text":"Synthetic comment"},"isNew":false}`
		release      = `{"id":42,"version":"fixture@1","status":"open","ref":"abcdef","projects":[{"id":3,"slug":"fixture-project","name":"Tools"},{"id":4,"slug":"other-project"}]}`
		alert        = `{"organizationId":"1","id":"31","name":"Synthetic alert","enabled":true,"environment":null,"detectorIds":["41"]}`
		scope        = `{"projectIds":["3"],"includesAllProjects":false}`
		detector     = `{"id":"41","projectId":"3","name":"Signal","type":"error","enabled":true,"workflowIds":["31"]}`
		writeAlert   = `{"name":"Synthetic alert","enabled":true,"detectorIds":[41],"config":{"frequency":30},"triggers":{"logicType":"any-short","conditions":[{"type":"first_seen_event","comparison":true,"conditionResult":true}]},"actionFilters":[{"logicType":"all","conditions":[],"actions":[{"type":"email","data":{"fallthroughType":"NoOne"},"config":{"targetType":"team","targetIdentifier":"9"}}]}]}`
	)
	var steps []sentryExchange
	read := func(uri, body string) { steps = append(steps, sentryExchange{"GET", uri, "", 200, body}) }
	list := func(uri, body string) { read(uri+"?per_page=2", "["+body+"]") }
	write := func(method, uri, body string, status int, result string) {
		steps = append(steps, sentryExchange{method, uri, body, status, result})
	}
	ref := "sentry-project:3"
	if strings.HasPrefix(operation, "sentry.organization.") {
		read(org, organization)
		ref = "sentry-organization:1"
		if strings.HasSuffix(operation, ".create") || strings.HasSuffix(operation, ".update") || strings.HasSuffix(operation, ".delete") {
			read("/api/0/", currentToken)
		}
	} else {
		read(project, projectInfo)
		if strings.HasPrefix(operation, "sentry.issue.") && operation != "sentry.issue.list" {
			read(issue, group)
			ref = "sentry-issue:17"
		}
	}
	switch operation {
	case "sentry.project.read", "sentry.organization.read":
	case "sentry.issue.list":
		read(project+"issues/?limit=2&query=is%3Aunresolved", "["+group+"]")
	case "sentry.issue.read":
	case "sentry.issue.event.list":
		list(issue+"events/", event)
	case "sentry.event.read":
		read(project+"events/"+eventID+"/", event)
		ref = "sentry-event:" + eventID
	case "sentry.issue.comment.list":
		list(issue+"comments/", comment)
	case "sentry.issue.comment.create":
		read("/api/0/", currentToken)
		write("POST", issue+"comments/", `{"text":"Synthetic comment"}`, 201, comment)
		ref = "sentry-comment:21"
	case "sentry.issue.status.update":
		read("/api/0/", currentToken)
		write("PUT", issue, `{"status":"resolved"}`, 200, strings.Replace(group, "unresolved", "resolved", 1))
	case "sentry.issue.assignment.update":
		read("/api/0/", currentToken)
		write("PUT", issue, `{"assignedTo":"user:7"}`, 200, strings.Replace(group, "null", `{"type":"user","id":"7","name":"hidden-field"}`, 1))
	case "sentry.release.list":
		list(project+"releases/", release)
	case "sentry.release.read":
		read(project+"releases/fixture@1/", release)
		ref = "sentry-release:fixture@1"
	case "sentry.alert.list":
		read(org+"workflows/?per_page=2&project=3", "["+alert+"]")
		read(workflow+"project-scope/", scope)
	case "sentry.alert.read":
		read(workflow+"project-scope/", scope)
		read(workflow, alert)
		ref = "sentry-alert:31"
	case "sentry.organization.project.list":
		list(org+"projects/", projectInfo)
	case "sentry.organization.release.list":
		list(org+"releases/", release)
	case "sentry.organization.release.read", "sentry.organization.release.update":
		read(org+"releases/fixture@1/", release)
		if strings.HasSuffix(operation, ".update") {
			write("PUT", org+"releases/fixture@1/", `{"ref":"abcdef","status":"open"}`, 200, release)
		}
		ref = "sentry-release:1:fixture@1"
	case "sentry.organization.release.create":
		read(project, projectInfo)
		write("POST", org+"releases/", `{"version":"fixture@1","projects":["fixture-project"],"ref":"abcdef","status":"open"}`, 201, release)
		ref = "sentry-release:1:fixture@1"
	case "sentry.organization.detector.list":
		list(org+"detectors/", detector)
	case "sentry.organization.detector.read":
		read(org+"detectors/41/", detector)
		ref = "sentry-detector:41"
	case "sentry.organization.alert.list":
		list(org+"workflows/", alert)
		read(workflow+"project-scope/", scope)
	case "sentry.organization.alert.read", "sentry.organization.alert.create", "sentry.organization.alert.update", "sentry.organization.alert.delete":
		if operation != "sentry.organization.alert.create" {
			read(workflow, alert)
			read(workflow+"project-scope/", scope)
		}
		switch operation {
		case "sentry.organization.alert.create", "sentry.organization.alert.update":
			read(org+"detectors/41/", detector)
			if strings.HasSuffix(operation, ".create") {
				write("POST", org+"workflows/", writeAlert, 201, sentryWorkflowFixture())
			} else {
				write("PUT", workflow, writeAlert, 200, sentryWorkflowFixture())
			}
			read(workflow+"project-scope/", scope)
		case "sentry.organization.alert.delete":
			write("DELETE", workflow, "", 204, "")
		}
		ref = "sentry-alert:31"
	default:
		t.Fatal("missing Sentry HTTPS scenario")
	}
	return steps, ref
}

// sentryTLSClient accepts only the configured SNI and routes that host exclusively to the current loopback server.
// sentryTLSClient допускает только заданное имя TLS и направляет его исключительно на локальный сервер текущего теста.
func sentryTLSClient(t *testing.T, host string, steps []sentryExchange) *http.Client {
	t.Helper()
	var count atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(count.Add(1)) - 1
		if i >= len(steps) {
			t.Error("unexpected Sentry request")
			w.WriteHeader(400)
			return
		}
		want := steps[i]
		raw, err := io.ReadAll(r.Body)
		if err != nil || r.Host != host || r.TLS == nil || r.TLS.ServerName != host || r.Header.Get("Authorization") != "Bearer synthetic-sentry-token" || r.Header.Get("Idempotency-Key") != "" || r.Method != want.method || r.RequestURI != want.uri {
			t.Errorf("wrong Sentry transport, method or URI at step %d", i)
			w.WriteHeader(400)
			return
		}
		if want.body == "" {
			if len(raw) != 0 {
				t.Errorf("unexpected body at step %d", i)
			}
		} else {
			var got, expected any
			if r.Header.Get("Content-Type") != "application/json" || json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(want.body), &expected) != nil || !reflect.DeepEqual(got, expected) {
				t.Errorf("wrong JSON at step %d", i)
			}
		}
		if want.status == 0 {
			panic(http.ErrAbortHandler)
		}
		if strings.HasPrefix(want.response, "[") && !strings.HasSuffix(r.URL.Path, "/stats/") {
			w.Header().Set("Link", `<https://`+host+r.URL.Path+`?cursor=0%3A2%3A0>; rel="next"; results="true"; cursor="0:2:0"`)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(want.status)
		if want.response != "" {
			_, _ = io.WriteString(w, want.response)
		}
	}))
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{host}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(func() {
		server.Close()
		if int(count.Load()) != len(steps) {
			t.Errorf("observed %d of %d Sentry calls", count.Load(), len(steps))
		}
	})
	transport := server.Client().Transport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != host+":443" {
			t.Error("Sentry route escaped fixture")
			return nil, net.ErrClosed
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// sentryHTTPS binds one synthetic identity and keeps the other transport routes unavailable.
// sentryHTTPS привязывает одну тестовую учётную запись и закрывает остальные пути транспорта.
func sentryHTTPS(t *testing.T, adapter *Adapter, key, operation string, input map[string]any, steps []sentryExchange) Request {
	t.Helper()
	request := sentryInvocation(t, adapter, key, operation, input)
	adapter.providerHTTPClient, adapter.nativeHTTPClient, adapter.openAPIHTTPClient = nil, nil, nil
	if strings.HasPrefix(key, "sentry-self-hosted") {
		adapter.nativeHTTPClient = sentryTLSClient(t, "sentry.example.invalid", steps)
	} else {
		adapter.openAPIHTTPClient = sentryTLSClient(t, "sentry.io", steps)
	}
	return request
}

// TestSentryHTTPSOperations exercises each shipped capability and both credential routes against explicit local TLS exchanges.
// TestSentryHTTPSOperations проверяет каждую поставляемую операцию и оба пути учётных данных через заданные локальные HTTPS-запросы.
func TestSentryHTTPSOperations(t *testing.T) {
	for _, key := range []string{"sentry", "sentry-self-hosted", "sentry-organization", "sentry-self-hosted-organization"} {
		adapter := testAdapter(t)
		capabilities := adapter.definitions[key].Spec.Capabilities
		if len(capabilities) != 13 {
			t.Fatal("unexpected Sentry package size")
		}
		for _, capability := range capabilities {
			t.Run(key+"/"+capability.Key, func(t *testing.T) {
				operation := capability.Operation
				steps, ref := sentryTranscript(t, operation)
				request := sentryHTTPS(t, adapter, key, operation, sentryInput(t, operation), steps)
				got, err := adapter.Execute(t.Context(), request)
				if err != nil || got.Receipt.ProviderEffectRef != ref || got.Receipt.EffectKey != request.EffectKey || got.Receipt.InputDigest != request.InputDigest || got.Receipt.ResponseDigest != fmt.Sprintf("%x", sha256.Sum256([]byte(got.Summary))) || strings.Contains(got.Summary, "hidden-field") {
					t.Fatal("unexpected Sentry result or receipt", err)
				}
				if strings.HasSuffix(operation, ".list") && !strings.Contains(got.Summary, "0:2:0") {
					t.Fatal("missing Sentry cursor")
				}
				if strings.HasPrefix(operation, "sentry.release.") && strings.Contains(got.Summary, "other-project") {
					t.Fatal("foreign release member projected")
				}
			})
		}
	}
}

// TestSentryHTTPSFailures injects denial at each operation, then loses or delays every write acknowledgment and checks recovery without replay.
// TestSentryHTTPSFailures проверяет отказ каждой операции, потерю и задержку подтверждения записей и восстановление без повтора.
func TestSentryHTTPSFailures(t *testing.T) {
	for _, key := range []string{"sentry", "sentry-self-hosted", "sentry-organization", "sentry-self-hosted-organization"} {
		adapter := testAdapter(t)
		for _, capability := range adapter.definitions[key].Spec.Capabilities {
			write := capability.Risk != "READ"
			statuses := []int{403}
			if write {
				statuses = append(statuses, 0, 202, 429, 503)
			}
			for _, status := range statuses {
				t.Run(fmt.Sprintf("%s/%s/%d", key, capability.Key, status), func(t *testing.T) {
					operation := capability.Operation
					steps, _ := sentryTranscript(t, operation)
					if write {
						for index, step := range steps {
							if step.method != "GET" {
								steps = steps[:index+1]
								break
							}
						}
						if steps[len(steps)-1].method == "GET" {
							t.Fatal("missing mutation")
						}
					}
					last := &steps[len(steps)-1]
					last.status = status
					if status >= 400 {
						last.response = `{"detail":"hidden-field"}`
					}
					request := sentryHTTPS(t, adapter, key, operation, sentryInput(t, operation), steps)
					result, err := adapter.Execute(t.Context(), request)
					unknown := status == 0 || status == 202 || status >= 500
					if err == nil || IsUnknownOutcome(err) != unknown || result != (Result{}) || strings.Contains(err.Error(), "hidden-field") || !unknown && ObservedProviderHTTPStatus(err) != status {
						t.Fatal("wrong Sentry failure class or unsafe receipt", err)
					}
					if write {
						got, recoverErr := adapter.Recover(t.Context(), request)
						if !IsUnknownOutcome(recoverErr) || got != (Result{}) {
							t.Fatal("Sentry recovery invented a receipt")
						}
					}
				})
			}
		}
	}
}

// TestSentryHTTPSVariants checks native nulls, numeric IDs, optional readback, pagination and ambiguous provider responses on both origins.
// TestSentryHTTPSVariants проверяет null, числовые идентификаторы, дополнительные чтения, страницы и неоднозначные ответы для обоих источников.
func TestSentryHTTPSVariants(t *testing.T) {
	for _, prefix := range []string{"sentry", "sentry-self-hosted"} {
		adapter := testAdapter(t)
		for _, tc := range []struct{ name, operation, outcome string }{
			{"counts", "sentry.project.read", "success"},
			{"next-page", "sentry.issue.list", "success"},
			{"wrong-group", "sentry.issue.event.list", "reject"},
			{"bad-event", "sentry.issue.event.list", "reject"},
			{"foreign-issue", "sentry.issue.status.update", "reject"},
			{"unauthenticated", "sentry.issue.read", "reject"},
			{"missing-actor", "sentry.issue.comment.create", "reject"},
			{"team", "sentry.issue.assignment.update", "success"},
			{"unassigned", "sentry.issue.assignment.update", "success"},
			{"omitted-assignee", "sentry.issue.assignment.update", "unknown"},
			{"already-reported", "sentry.organization.release.create", "success"},
			{"different-project", "sentry.organization.release.create", "unknown"},
			{"missing-status", "sentry.release.list", "reject"},
			{"all-projects", "sentry.organization.detector.read", "success"},
			{"missing-project", "sentry.organization.detector.read", "reject"},
			{"missing-list-project", "sentry.organization.detector.list", "reject"},
			{"owners", "sentry.organization.alert.create", "success"},
			{"user", "sentry.organization.alert.update", "success"},
			{"different-target", "sentry.organization.alert.update", "unknown"},
			{"scope-lost", "sentry.organization.alert.create", "unknown"},
			{"scope-unknown", "sentry.alert.read", "reject"},
			{"no-scope", "sentry.organization.alert.delete", "reject"},
		} {
			t.Run(prefix+"/"+tc.name, func(t *testing.T) {
				key := prefix
				if strings.HasPrefix(tc.operation, "sentry.organization.") {
					key += "-organization"
				}
				input := sentryInput(t, tc.operation)
				steps, ref := sentryTranscript(t, tc.operation)
				last := &steps[len(steps)-1]
				replace := func(value, old, next string) string {
					t.Helper()
					if !strings.Contains(value, old) {
						t.Fatal("Sentry fixture shape changed")
					}
					return strings.Replace(value, old, next, 1)
				}
				switch tc.name {
				case "counts":
					input["include_error_counts"] = true
					end := time.Now().UTC().Truncate(time.Hour).Unix()
					var buckets [24][2]int64
					for i := range buckets {
						buckets[i] = [2]int64{end - 86400 + int64(i)*3600, int64(i)}
					}
					raw, _ := json.Marshal(buckets)
					steps = append(steps, sentryExchange{"GET", fmt.Sprintf("/api/0/projects/fixture-org/fixture-project/stats/?resolution=1h&since=%d&stat=received&until=%d", end-86400, end-1), "", 200, string(raw)})
				case "next-page":
					input["cursor"] = "0:1:0"
					last.uri = replace(last.uri, "?limit=", "?cursor=0%3A1%3A0&limit=")
				case "wrong-group":
					last.response = replace(last.response, `"groupID":"17"`, `"groupID":"18"`)
				case "bad-event":
					last.response = replace(last.response, "aaaa", "zzzz")
				case "foreign-issue":
					steps = steps[:2]
					steps[1].response = replace(steps[1].response, `"id":"3"`, `"id":"4"`)
				case "unauthenticated":
					steps = steps[:1]
					steps[0].status = 401
					steps[0].response = `{"detail":"hidden-field"}`
				case "missing-actor", "no-scope":
					for i, step := range steps {
						if step.uri == "/api/0/" {
							steps = steps[:i+1]
							steps[i].response = `{"auth":{"scopes":["event:write"]},"user":null}`
							break
						}
					}
				case "team":
					input["assignee"] = "team:7"
					last.body = replace(last.body, "user:7", "team:7")
					last.response = replace(last.response, `"type":"user"`, `"type":"team"`)
				case "unassigned", "omitted-assignee":
					input["assignee"] = "unassigned"
					last.body = `{"assignedTo":""}`
					last.response = steps[1].response
					if tc.name == "omitted-assignee" {
						last.response = replace(last.response, `,"assignedTo":null`, "")
					}
				case "already-reported", "different-project":
					last.status = 208
					if tc.name == "different-project" {
						last.response = replace(last.response, `"id":3`, `"id":5`)
					}
				case "missing-status":
					last.response = replace(last.response, `"status":"open",`, "")
				case "all-projects":
					last.response = replace(last.response, `"projectId":"3"`, `"projectId":null`)
				case "missing-project", "missing-list-project":
					last.response = replace(last.response, `"projectId":"3",`, "")
				case "owners", "user", "different-target":
					write := &steps[len(steps)-2]
					if tc.name == "owners" {
						input["notification_target"] = "issue_owners"
						write.body = replace(write.body, `"targetType":"team","targetIdentifier":"9"`, `"targetType":"issue_owners"`)
						write.response = replace(write.response, `"targetType":"team","targetIdentifier":"9"`, `"targetType":"issue_owners","targetIdentifier":null`)
					} else if tc.name == "user" {
						input["notification_target"] = "user:9"
						write.body = replace(write.body, `"targetType":"team"`, `"targetType":"user"`)
						write.response = replace(write.response, `"targetType":"team"`, `"targetType":"user"`)
					} else {
						write.response = replace(write.response, `"targetIdentifier":"9"`, `"targetIdentifier":"10"`)
						steps = steps[:len(steps)-1]
					}
				case "scope-lost", "scope-unknown":
					if tc.name == "scope-unknown" {
						steps = steps[:2]
						last = &steps[1]
					}
					last.status = 404
					last.response = `{"detail":"hidden-field"}`
				default:
					t.Fatal("unexpected scenario")
				}
				request := sentryHTTPS(t, adapter, key, tc.operation, input, steps)
				result, err := adapter.Execute(t.Context(), request)
				if tc.outcome == "success" {
					if err != nil || result.Receipt.ProviderEffectRef != ref {
						t.Fatal("missing Sentry variant receipt", err)
					}
					text := sentryDiagnosticFixtureText(t, result.Summary)
					if tc.name == "counts" && !strings.Contains(text, `"total":276`) || tc.name == "all-projects" && !strings.Contains(text, `"includes_all_projects":true`) {
						t.Fatal("missing Sentry observation")
					}
				} else if err == nil || result != (Result{}) || IsUnknownOutcome(err) != (tc.outcome == "unknown") {
					t.Fatal("wrong Sentry outcome", err)
				}
			})
		}
	}
}
