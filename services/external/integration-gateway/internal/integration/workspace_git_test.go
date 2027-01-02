package integration

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// TestWorkspaceGitTransport publishes a linear change over a real local HTTPS Git server, then reads it back through a fresh bare clone.
// TestWorkspaceGitTransport передаёт линейное изменение через локальный HTTPS-сервер Git и сверяет запись из новой служебной копии.
func TestWorkspaceGitTransport(t *testing.T) {
	root := t.TempDir()
	repository := filepath.Join(root, "repo.git")
	gitFixtureRun(t, root, nil, "init", "--bare", "--quiet", repository)
	gitFixtureRun(t, repository, nil, "config", "http.receivepack", "true")
	blob := gitFixtureRun(t, repository, []byte("original\n"), "hash-object", "-w", "--stdin")
	tree := gitFixtureRun(t, repository, []byte("100644 blob "+blob+"\tREADME.md\n"), "mktree")
	base := gitFixtureRun(t, repository, []byte("baseline\n"), "commit-tree", tree)
	gitFixtureRun(t, repository, nil, "update-ref", "refs/heads/main", base)
	server, ca, key := gitFixtureHTTPServer(t, root)
	open := func() *writeBackGitWorkspace {
		t.Helper()
		w, err := newWriteBackGitWorkspace(t.Context(), server.URL+"/repo.git", "", []byte(key), "Test", "test@kodex.invalid", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(w.close)
		w.environment = append(w.environment, "GIT_SSL_CAINFO="+ca)
		return w
	}
	request := Request{DefinitionKey: "gitlab", EffectKey: "fixture", permissionEffect: &permissionEffectObservation{}}
	result, err := open().exportWorkspaceGit(t.Context(), request, workspaceGitInput{Head: base, Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	var reply workspaceGitInput
	if json.Unmarshal([]byte(result.Summary), &reply) != nil || reply.Head != base {
		t.Fatal("missing export pin")
	}
	raw, err := base64.StdEncoding.DecodeString(reply.Bundle)
	file := filepath.Join(root, "source.bundle")
	if err != nil || os.WriteFile(file, raw, 0600) != nil || gitFixtureRun(t, root, nil, "bundle", "list-heads", file) != base+" refs/heads/main" {
		t.Fatal("incomplete export")
	}
	local := filepath.Join(root, "author")
	gitFixtureRun(t, root, nil, "clone", "--quiet", "--branch", "main", file, local)
	change := func(name, parent string) workspaceGitInput {
		t.Helper()
		if err := os.WriteFile(filepath.Join(local, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		gitFixtureRun(t, local, nil, "add", name)
		gitFixtureRun(t, local, nil, "commit", "-qm", "change")
		head := gitFixtureRun(t, local, nil, "rev-parse", "HEAD")
		gitFixtureRun(t, local, nil, "update-ref", "refs/heads/kodex/csv", head)
		gitFixtureRun(t, local, nil, "bundle", "create", file, "refs/heads/kodex/csv", "^"+base)
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return workspaceGitInput{Head: head, Previous: parent, Base: base, Branch: "kodex/csv", BaseBranch: "main", Bundle: base64.StdEncoding.EncodeToString(body)}
	}
	first := change("csv.go", workspaceGitZero)
	if _, err = open().publishWorkspaceGit(t.Context(), request, first, false); err != nil || !request.permissionEffect.mutationAttempted {
		t.Fatalf("publish: %v", err)
	}
	request.permissionEffect.mutationAttempted = false
	if _, err = open().publishWorkspaceGit(t.Context(), request, first, true); err != nil || request.permissionEffect.mutationAttempted {
		t.Fatal("recovery attempted another write")
	}
	if _, err = open().publishWorkspaceGit(t.Context(), request, first, false); err == nil || request.permissionEffect.mutationAttempted {
		t.Fatal("create-only lease not enforced")
	}
	payload := make([]byte, gittransfer.PartSize+32768)
	rand.Read(payload)
	if os.WriteFile(filepath.Join(local, "data.bin"), payload, 0600) != nil {
		t.Fatal("write large change")
	}
	gitFixtureRun(t, local, nil, "add", "data.bin")
	next := change("time.go", first.Head)
	delta, err := base64.StdEncoding.DecodeString(next.Bundle)
	if err != nil || len(delta) < gittransfer.PartSize {
		t.Fatal("missing multipart change")
	}
	parts := map[string]map[int64]*gittransfer.Part{}
	request.GitTransfer = func(ctx context.Context, r gittransfer.Request) (gittransfer.Response, error) {
		if p := r.Part; p != nil {
			ref := "gitb_" + p.Digest
			if parts[ref] == nil {
				parts[ref] = map[int64]*gittransfer.Part{}
			}
			copied := *p
			copied.Content = append([]byte(nil), p.Content...)
			parts[ref][p.Offset] = &copied
			return gittransfer.Response{Ref: ref, Next: p.Offset + int64(len(p.Content))}, nil
		}
		return gittransfer.Response{Part: parts[r.Ref][r.Offset]}, nil
	}
	_, next.BundleRef, err = gittransfer.Export(t.Context(), delta, gittransfer.Request{}, request.GitTransfer)
	if err != nil {
		t.Fatal(err)
	}
	next.Bundle = ""
	if _, err = open().publishWorkspaceGit(t.Context(), request, next, false); err != nil {
		t.Fatal(err)
	}
	request.permissionEffect.mutationAttempted = false
	large, err := open().exportWorkspaceGit(t.Context(), request, workspaceGitInput{Head: next.Head, Branch: next.Branch})
	var received workspaceGitInput
	if err != nil || json.Unmarshal([]byte(large.Summary), &received) != nil || received.Bundle != "" || len(parts[received.BundleRef]) < 2 {
		t.Fatal("missing multipart history", err)
	}
	for _, unsafe := range []workspaceGitInput{
		change(".gitlab-ci.yml", next.Head),
		{Base: base, Branch: first.Branch, Head: first.Head, BaseBranch: "main", Previous: next.Head, Bundle: first.Bundle},
		{Base: base, Branch: "kodex/other", Head: first.Head, BaseBranch: "main", Previous: workspaceGitZero, Bundle: first.Bundle},
	} {
		if _, err = open().publishWorkspaceGit(t.Context(), request, unsafe, false); err == nil || request.permissionEffect.mutationAttempted {
			t.Fatal("unsafe history permitted")
		}
	}
	if gitFixtureRun(t, repository, nil, "rev-parse", "refs/heads/main") != base || gitFixtureRun(t, repository, nil, "rev-parse", "refs/heads/kodex/csv") != next.Head {
		t.Fatal("remote ref changed")
	}
}

// testWorkspaceGitCatalog exercises the exact provider route before every effect, including loss of a successful proposal response.
// testWorkspaceGitCatalog проверяет маршрут каждой операции до записи, включая потерю подтверждения создания предложения.
func testWorkspaceGitCatalog(t *testing.T, provider, op string) {
	t.Helper()
	a := testAdapter(t)
	gitlab := provider == "gitlab"
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	fields := map[string]any{"branch": "kodex/csv", "head_sha": head}
	proposal := strings.HasSuffix(op, ".propose")
	if !gitlab {
		fields["repository_id"], fields["repository_full_name"] = 17, "acme/repo"
	}
	if proposal || strings.HasSuffix(op, ".push") {
		fields["base_branch"], fields["base_sha"] = "main", base
		if proposal {
			fields["title"], fields["body"] = "CSV", "Long IDs"
		} else {
			fields["expected_old_sha"], fields["bundle_base64"] = workspaceGitZero, "YQ=="
		}
	}
	key := "test-token"
	r := pinnedInvocationRequest(t, a.definitions[provider], op, fields, testCredential(t, a, key))
	r.PersonalCredentialAdmission = true
	r.ResourcePermissionProfile = integrationpackage.CredentialResourcePermissionGitHubScopedV1
	if gitlab {
		r.ResourcePermissionProfile = integrationpackage.CredentialResourcePermissionGitLabScopedV2
	}
	n, posts := 0, 0
	var proposalRow map[string]any
	repo := map[string]any{"id": 17, "full_name": "acme/repo", "name": "repo", "archived": false, "default_branch": "main", "owner": map[string]any{"id": 9, "login": "acme", "type": "Organization"}, "permissions": map[string]bool{"pull": true, "push": true}}
	transport := roundTripFunc(func(q *http.Request) (*http.Response, error) {
		n++
		respond := func(v any) (*http.Response, error) {
			data, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			return &http.Response{StatusCode: 200, Request: q, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(data)))}, nil
		}
		path := q.URL.Path
		if q.URL.Scheme != "https" || !strings.HasSuffix(q.Header.Get("Authorization"), " "+key) || (gitlab && q.URL.Host != "gitlab.example.test") || (!gitlab && q.URL.Host != "api.github.com") {
			t.Fatal("wrong origin or credential")
		}
		switch path {
		case "/api/v4/projects/group/project", "/api/v4/projects/1":
			return respond(map[string]any{"id": 1, "path_with_namespace": "group/project", "archived": false, "default_branch": "main", "permissions": map[string]any{"project_access": nil, "group_access": map[string]any{"access_level": 30}}, "namespace": map[string]any{"id": 10, "full_path": "group", "kind": "group"}, "repository_access_level": "enabled", "merge_requests_access_level": "enabled"})
		case "/api/v4/version", "/api/v4/user", "/api/v4/personal_access_tokens/self":
			return gitLabPermissionResponse(t, r, q, "allow"), nil
		case "/api/v4/projects/1/protected_branches":
			if proposal {
				return respond([]any{})
			}
			return respond([]any{map[string]any{"name": "kodex/*"}})
		case "/user":
			return respond(map[string]any{"id": 7, "login": "author"})
		case "/user/repos":
			return respond([]any{repo})
		case "/repos/acme/repo":
			return respond(repo)
		case "/repos/acme/repo/rules/branches/kodex/csv":
			return respond([]any{map[string]any{"type": "creation"}})
		case "/repos/acme/repo/pulls", "/api/v4/projects/1/merge_requests":
			if q.Method == http.MethodGet {
				if proposalRow == nil {
					return respond([]any{})
				}
				return respond([]any{proposalRow})
			}
			if q.Method != http.MethodPost || posts != 0 {
				t.Fatal("unexpected proposal replay")
			}
			posts++
			var body map[string]any
			if json.NewDecoder(q.Body).Decode(&body) != nil || body["title"] != "CSV" {
				t.Fatal("wrong body")
			}
			if gitlab {
				proposalRow = map[string]any{"id": 5, "iid": 3, "state": "opened", "draft": false, "title": "CSV", "sha": head, "web_url": "https://gitlab.example.test/group/project/-/merge_requests/3", "author": map[string]int{"id": 7}, "description": body["description"], "source_branch": body["source_branch"], "target_branch": body["target_branch"], "source_project_id": 1, "target_project_id": 1}
			} else {
				proposalRow = map[string]any{"number": 3, "state": "open", "draft": false, "title": "CSV", "body": body["body"], "html_url": "https://github.com/acme/repo/pull/3", "user": map[string]int{"id": 7}, "head": map[string]any{"ref": body["head"], "sha": head, "repo": repo}, "base": map[string]any{"ref": body["base"], "sha": base, "repo": repo}}
			}
			return nil, context.DeadlineExceeded
		}
		for _, prefix := range []string{"/repos/acme/repo/branches/", "/api/v4/projects/1/repository/branches/"} {
			if name, ok := strings.CutPrefix(path, prefix); ok {
				sha := head
				if name == "main" {
					sha = base
				}
				return respond(map[string]any{"name": name, "protected": false, "commit": map[string]string{"id": sha, "sha": sha}})
			}
		}
		t.Fatalf("unhandled path %q", path)
		return nil, context.Canceled
	})
	if gitlab {
		a.nativeHTTPClient = &http.Client{Transport: transport}
		a.providerHTTPClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("unexpected core fallback")
			return nil, context.Canceled
		})}
	} else {
		a.githubHTTPClient = &http.Client{Transport: transport}
	}
	bad := r
	bad.ResourceScopeDigest = strings.Repeat("0", 64)
	if _, err := a.Execute(t.Context(), bad); err == nil || n != 0 {
		t.Fatal("scope admitted")
	}
	if strings.HasSuffix(op, ".fetch") {
		// A stale project ID must fail before selecting the Git remote or running a subprocess.
		// Устаревший ID проекта должен завершить вызов до выбора Git и запуска дочернего процесса.
		input := make(map[string]any, len(r.Input))
		for k, v := range r.Input {
			input[k] = v
		}
		if gitlab {
			input["project_id"] = 2
		} else {
			input["repository_id"] = 18
		}
		r.Input = input
		wire, _ := json.Marshal(input)
		c, _ := a.definitions[provider].Capability(op)
		canonical, err := c.ValidateInput(wire)
		if err != nil {
			t.Fatal(err)
		}
		r.InputDigest = sourceContentDigest(canonical)
	}
	_, err := a.Execute(t.Context(), r)
	if err == nil || n == 0 {
		t.Fatalf("expected provider check and rejection: calls=%d err=%v", n, err)
	}
	if !proposal {
		expected := "INTEGRATION_REQUEST_REJECTED"
		if op == "gitlab.git.fetch" {
			expected = "INTEGRATION_RESPONSE_INVALID"
		}
		if _, code := Outcome(err); code != expected || posts != 0 {
			t.Fatalf("unsafe access: %v", err)
		}
		return
	}
	if !IsUnknownOutcome(err) || posts != 1 {
		t.Fatalf("lost response: %v posts=%d", err, posts)
	}
	got, err := a.Recover(t.Context(), r)
	if err != nil || posts != 1 || got.Receipt.InputDigest != r.InputDigest || !strings.Contains(got.Summary, head) {
		t.Fatalf("recovery: %v", err)
	}
	for _, mismatch := range []struct {
		key   string
		value any
	}{{"state", "closed"}, {"draft", nil}, {"draft", true}, {"title", "changed"}} {
		old := proposalRow[mismatch.key]
		proposalRow[mismatch.key] = mismatch.value
		if _, err := a.Recover(t.Context(), r); !IsUnknownOutcome(err) || posts != 1 {
			t.Fatalf("invalid proposal accepted after changing %s", mismatch.key)
		}
		proposalRow[mismatch.key] = old
	}
}
