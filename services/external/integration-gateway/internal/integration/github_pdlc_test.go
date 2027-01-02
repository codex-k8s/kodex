package integration

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// pdlcGitHub stores the isolated provider state. A lost response keeps the provider write visible to reads.
// pdlcGitHub хранит состояние изолированного провайдера. После потери ответа запись остаётся видна при чтении.
type pdlcGitHub struct {
	t                            *testing.T
	actor, fault                 string
	push                         bool
	issue, comment, pull, review map[string]any
	changes                      []string
	head, base, merge            string
}

// serve handles only the allowed API origin in memory. All requests still use the real adapter and SDK.
// serve обслуживает разрешённый адрес API в памяти. Запросы формируются настоящими адаптером и SDK.
func (f *pdlcGitHub) serve(r *http.Request) (*http.Response, error) {
	f.t.Helper()
	if r.Header.Get("Authorization") != "Bearer fixture-"+f.actor {
		f.t.Fatal("wrong synthetic actor")
	}
	if r.URL.Host != "api.github.com" || r.URL.Scheme != "https" {
		f.t.Fatal("unexpected provider boundary")
	}
	if r.Method != http.MethodGet {
		f.changes = append(f.changes, f.actor+" "+r.Method+" "+r.URL.Path)
	}
	reply := func(value any) (*http.Response, error) {
		raw, err := json.Marshal(value)
		if err != nil {
			f.t.Fatal(err)
		}
		return &http.Response{Request: r, StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	}
	read := func() map[string]any {
		var value map[string]any
		if json.NewDecoder(r.Body).Decode(&value) != nil || value["repository_id"] != nil || value["repository_full_name"] != nil {
			f.t.Fatal("invalid provider mutation")
		}
		return value
	}
	repo := map[string]any{"id": 17, "name": "repo", "full_name": "acme/repo", "owner": map[string]any{"id": 9, "login": "acme", "type": "Organization"}, "permissions": map[string]bool{"pull": true, "push": f.push}}
	alter := func(item map[string]any, fault string) {
		if fault == "foreign-actor" {
			item["user"] = map[string]any{"id": 999}
		}
		if fault == "foreign-scope" {
			item["issue_url"] = "https://api.github.com/repos/acme/repo/issues/9"
			item["repository_url"] = "https://api.github.com/repos/acme/other"
		}
		if fault == "edited" {
			item["body"] = "Other text\n" + item["body"].(string)
		}
		if fault == "renamed" {
			item["title"] = "Other title"
		}
	}
	created := func(item map[string]any) (*http.Response, error) {
		fault, direct := strings.CutPrefix(f.fault, "direct-")
		if !direct {
			return nil, context.DeadlineExceeded
		}
		alter(item, fault)
		response, err := reply(item)
		response.StatusCode = http.StatusCreated
		return response, err
	}
	list := func(item map[string]any) (*http.Response, error) {
		if item == nil {
			return reply([]any{})
		}
		if f.fault == "null-page" {
			return reply(nil)
		}
		if f.fault == "empty-row" {
			return reply([]any{map[string]any{}})
		}
		alter(item, f.fault)
		if f.fault == "duplicate-page" {
			res, err := reply([]any{item})
			if r.URL.Query().Get("page") == "1" {
				res.Header.Set("Link", "<https://api.github.com"+r.URL.Path+"?page=2>; rel=\"next\"")
			}
			return res, err
		}
		if f.fault == "duplicate" {
			return reply([]any{item, item})
		}
		return reply([]any{item})
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /user":
		id := map[string]int{"support": 7, "author": 8, "reviewer": 12, "manager": 13}[f.actor]
		return reply(map[string]any{"id": id, "login": f.actor})
	case "GET /user/repos":
		return reply([]any{repo})
	case "GET /repos/acme/repo":
		return reply(repo)
	case "GET /repos/acme/repo/issues/1":
		if f.pull != nil {
			return reply(map[string]any{"number": 1, "pull_request": map[string]any{}})
		}
		return reply(map[string]any{"id": 10, "number": 1, "title": "CSV", "state": "open", "body": "How can I import a long ID?"})
	case "GET /repos/acme/repo/issues":
		return list(f.issue)
	case "GET /repos/acme/repo/issues/1/comments":
		return list(f.comment)
	case "POST /repos/acme/repo/issues/1/comments":
		if f.actor != "support" {
			f.t.Fatal("unexpected comment author")
		}
		f.comment = read()
		f.comment["id"] = 21
		f.comment["user"] = map[string]any{"id": 7}
		f.comment["issue_url"] = "https://api.github.com/repos/acme/repo/issues/1"
		return created(f.comment)
	case "POST /repos/acme/repo/issues":
		if f.actor != "support" {
			f.t.Fatal("unexpected task author")
		}
		f.issue = read()
		f.issue["user"] = map[string]any{"id": 7}
		f.issue["repository_url"] = "https://api.github.com/repos/acme/repo"
		f.issue["id"], f.issue["number"], f.issue["state"] = 20, 2, "open"
		return created(f.issue)
	case "PUT /repos/acme/repo/contents/guide.md":
		in := read()
		if f.actor != "author" || in["branch"] != "feature" || in["content"] != base64.StdEncoding.EncodeToString([]byte("Import ID as text.")) {
			f.t.Fatal("file content or target changed")
		}
		return reply(map[string]any{"commit": map[string]any{"sha": f.head}})
	case "POST /repos/acme/repo/pulls":
		f.pull = read()
		if f.actor != "author" || f.pull["head"] != "feature" || f.pull["base"] != "main" {
			f.t.Fatal("wrong review target")
		}
		f.pull["number"], f.pull["state"], f.pull["changed_files"] = 3, "open", 1
		f.pull["head"], f.pull["base"] = map[string]string{"ref": "feature", "sha": f.head}, map[string]string{"ref": "main", "sha": f.base}
		f.pull["html_url"] = "https://github.com/acme/repo/pull/3"
		return reply(f.pull)
	case "GET /repos/acme/repo/pulls/3":
		return reply(f.pull)
	case "GET /repos/acme/repo/check-runs/4":
		return reply(map[string]any{"id": 4, "name": "test", "status": "completed", "conclusion": "success", "head_sha": f.head, "output": map[string]string{"title": "Test", "summary": "OK"}})
	case "POST /repos/acme/repo/pulls/3/reviews":
		f.review = read()
		if f.actor != "reviewer" || f.review["event"] != "COMMENT" || f.review["commit_id"] != f.head {
			f.t.Fatal("review target changed")
		}
		f.review["id"], f.review["state"], f.review["html_url"] = 5, "COMMENTED", "https://github.com/acme/repo/pull/3#pullrequestreview-5"
		return reply(f.review)
	case "PUT /repos/acme/repo/pulls/3/merge":
		in := read()
		if f.actor != "manager" || in["sha"] != f.head || in["merge_method"] != "squash" {
			f.t.Fatal("merge candidate changed")
		}
		if f.fault == "bad-sha" {
			return reply(map[string]any{"merged": true, "sha": "abc"})
		}
		if f.fault == "missing-status" {
			return reply(map[string]any{"sha": f.merge})
		}
		return reply(map[string]any{"merged": f.fault != "not-merged", "sha": f.merge})
	default:
		f.t.Fatalf("unexpected synthetic route %s %s", r.Method, r.URL.Path)
	}
	return nil, context.Canceled
}

// session returns a role-specific adapter with an isolated token and the current scoped definition.
// session возвращает адаптер роли с отдельным тестовым ключом и текущим пакетом с областью репозиториев.
func (f *pdlcGitHub) session(actor, operation string, input map[string]any) (*Adapter, Request) {
	f.t.Helper()
	adapter := testAdapter(f.t)
	adapter.githubHTTPClient = &http.Client{Transport: roundTripFunc(f.serve)}
	f.actor = actor
	credential := testCredential(f.t, adapter, "fixture-"+actor)
	credential.Ref = "icr_" + actor
	input["repository_id"], input["repository_full_name"] = 17, "acme/repo"
	request := pinnedInvocationRequest(f.t, adapter.definitions["github"], operation, input, credential)
	if request.DefinitionVersion != "6.8.0" || request.ResourceKind != "GITHUB_SCOPE" {
		f.t.Fatal("missing current GitHub profile")
	}
	request.PersonalCredentialAdmission = true
	request.ResourcePermissionProfile = integrationpackage.CredentialResourcePermissionGitHubScopedV1
	request.GrantRef = "igr_" + actor + "_" + strings.ReplaceAll(operation, ".", "_")
	request.EffectKey = "eff_" + request.InputDigest[:32]
	if request.Risk != "READ" {
		request.ApprovalPolicy = "HUMAN_EACH_EFFECT"
	}
	return adapter, request
}

// TestGitHubPDLCUnprovenResult never treats a conflicting marker or unconfirmed merge as a receipt.
// TestGitHubPDLCUnprovenResult исключает квитанции по спорной метке или неподтверждённому слиянию.
func TestGitHubPDLCUnprovenResult(t *testing.T) {
	for _, test := range []struct {
		operation, actor string
		faults           []string
		input            func(string) map[string]any
	}{
		{"github.issue.create", "support", []string{"edited", "renamed", "duplicate", "duplicate-page", "null-page", "foreign-scope", "foreign-actor"}, func(string) map[string]any { return map[string]any{"title": "CSV", "body": "Update guide"} }},
		{"github.pull_request.comment.create", "support", []string{"edited", "duplicate", "duplicate-page", "null-page", "foreign-scope", "foreign-actor"}, func(string) map[string]any {
			return map[string]any{"pull_request_number": 1, "body": "Import ID as text."}
		}},
		{"github.issue.comment.create", "support", []string{"edited", "duplicate", "duplicate-page", "null-page", "foreign-scope", "foreign-actor"}, func(string) map[string]any { return map[string]any{"issue_number": 1, "body": "Import ID as text."} }},
		{"github.pull_request.merge", "manager", []string{"missing-status", "not-merged", "bad-sha"}, func(sha string) map[string]any {
			return map[string]any{"pull_request_number": 3, "sha": sha, "merge_method": "squash"}
		}},
	} {
		if test.actor == "support" {
			test.faults = append(test.faults, "empty-row", "direct-edited", "direct-foreign-actor", "direct-foreign-scope")
			if test.operation == "github.issue.create" {
				test.faults = append(test.faults, "direct-renamed")
			}
		}
		for _, fault := range test.faults {
			t.Run(test.operation+"/"+fault, func(t *testing.T) {
				f := pdlcGitHub{t: t, push: true, fault: fault, head: strings.Repeat("a", 40), merge: strings.Repeat("c", 40)}
				if test.operation == "github.pull_request.comment.create" {
					f.pull = map[string]any{}
				}
				adapter, request := f.session(test.actor, test.operation, test.input(f.head))
				result, err := adapter.Execute(t.Context(), request)
				if !IsUnknownOutcome(err) || result.Receipt.ProviderEffectRef != "" || len(f.changes) != 1 {
					t.Fatalf("unproven result: writes=%d receipt=%t error=%v", len(f.changes), result.Receipt.ProviderEffectRef != "", err)
				}
				if test.actor == "support" {
					if _, err := adapter.Execute(t.Context(), request); !IsUnknownOutcome(err) || len(f.changes) != 1 {
						t.Fatal("existing conflicting marker did not stop creation", err)
					}
				}
			})
		}
	}
}

// TestGitHubPDLC verifies a support request, handoff, implementation, checks, review and one gated merge.
// The grant and approval inputs are synthetic. Owner transactions have separate PostgreSQL coverage.
// TestGitHubPDLC проверяет обращение, передачу, изменение, проверки, рецензию и одно согласованное слияние.
// Полномочия и решение заданы оснасткой. Транзакции владельца отдельно проверяются на PostgreSQL.
func TestGitHubPDLC(t *testing.T) {
	f := pdlcGitHub{t: t, push: true, head: strings.Repeat("a", 40), base: strings.Repeat("b", 40), merge: strings.Repeat("c", 40)}
	execute := func(actor, op string, input map[string]any, receipt string) map[string]any {
		t.Helper()
		adapter, request := f.session(actor, op, input)
		result, err := adapter.Execute(t.Context(), request)
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		digest := sha256.Sum256([]byte(result.Summary))
		if result.Receipt.ProviderEffectRef != receipt || result.Receipt.InputDigest != request.InputDigest || result.Receipt.EffectKey != request.EffectKey || result.Receipt.ResponseDigest != hex.EncodeToString(digest[:]) {
			t.Fatal("receipt mismatch", op)
		}
		if actor == "support" && request.Risk != "READ" {
			count := len(f.changes)
			repeated, err := adapter.Execute(t.Context(), request)
			if err != nil || repeated.Receipt.ProviderEffectRef != receipt || len(f.changes) != count {
				t.Fatal("support delivery repeated", op, err)
			}
		}
		var out map[string]any
		if json.Unmarshal([]byte(result.Summary), &out) != nil {
			t.Fatal("invalid result", op)
		}
		return out
	}
	question := execute("support", "github.issue.read", map[string]any{"issue_number": 1}, "github-issue:1")
	if question["body"] != "How can I import a long ID?" {
		t.Fatal("support request lost its body")
	}
	execute("support", "github.issue.comment.create", map[string]any{"issue_number": 1, "body": "Import ID as text."}, "github-comment:21")
	task := execute("support", "github.issue.create", map[string]any{"title": "CSV guide", "body": "Document ID import for #1."}, "github-issue:2")
	change := execute("author", "github.repository.content.create", map[string]any{"path": "guide.md", "branch": "feature", "message": fmt.Sprintf("Resolve #%v", task["number"]), "content_base64": base64.StdEncoding.EncodeToString([]byte("Import ID as text."))}, "github-commit:"+f.head)
	pull := execute("author", "github.pull_request.create", map[string]any{"title": "CSV guide", "body": "Closes #2", "head": "feature", "base": "main"}, "github-pull:3")
	review := execute("reviewer", "github.pull_request.read", map[string]any{"pull_request_number": pull["number"]}, "github-pull:3")
	check := execute("reviewer", "github.check_run.read", map[string]any{"check_run_id": 4}, "github-check:4")
	if review["sha"] != change["sha"] || check["head_sha"] != change["sha"] || check["conclusion"] != "success" {
		t.Fatal("checks do not cover the candidate")
	}
	verdict := execute("reviewer", "github.pull_request.review.create", map[string]any{"pull_request_number": 3, "sha": review["sha"], "event": "COMMENT", "body": "Verified the CSV import guide."}, "github-review:5")
	if verdict["commit_id"] != review["sha"] || verdict["state"] != "COMMENTED" || verdict["url"] != f.review["html_url"] {
		t.Fatal("review lost its subject")
	}
	merge := map[string]any{"pull_request_number": 3, "sha": verdict["commit_id"], "merge_method": "squash"}
	adapter, req := f.session("manager", "github.pull_request.merge", merge)
	for _, policy := range []string{"NONE", "HUMAN_SCOPED", "HUMAN_EACH_EFFECT"} {
		req.ApprovalPolicy = policy
		f.push = policy != "HUMAN_EACH_EFFECT"
		count := len(f.changes)
		if _, err := adapter.Execute(t.Context(), req); err == nil || len(f.changes) != count {
			t.Fatal("merge without gate or push", policy)
		}
	}
	f.push = true
	merged := execute("manager", "github.pull_request.merge", merge, "github-pull:3")
	if merged["merged"] != true || merged["sha"] != f.merge || len(f.changes) != 6 {
		t.Fatal("invalid merge receipt or write count")
	}
}
