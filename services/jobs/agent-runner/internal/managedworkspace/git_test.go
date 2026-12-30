package managedworkspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"

	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// gitFixture supplies one connection with action-specific grants and installed image commands.
// gitFixture готовит одно подключение с отдельными разрешениями операций и программами образа.
func gitFixture(t *testing.T, provider string) (*Handler, *[]runtimecontract.NativeToolCall) {
	t.Helper()
	handler, calls := handlerFixture(t)
	input := &handler.store.input
	for _, command := range []string{"git", "gh", "glab"} {
		input.EnvironmentTools = append(input.EnvironmentTools, runtimecontract.RuntimeEnvironmentTool{Command: command})
	}
	for _, action := range []string{"fetch", "push", "propose"} {
		risk, approval := "WRITE", "HUMAN_EACH_EFFECT"
		if provider == "gitlab" {
			risk = "SENSITIVE"
		}
		if action == "fetch" {
			risk, approval = "READ", "NONE"
		}
		operation := provider + ".git." + action
		input.IntegrationGrants = append(input.IntegrationGrants, runtimecontract.RunnerIntegrationGrant{
			Ref: "grt_fixture_" + action, GrantVersion: 1, ConnectionRef: "int_fixture123", ConnectionVersion: 4,
			DefinitionKey: provider, DefinitionDigest: strings.Repeat("a", 64), Risk: risk, ApprovalPolicy: approval,
			CapabilityKey: operation, Operation: operation,
		})
	}
	handler.execute = func(ctx context.Context, req ExecutorRequest) (CommandResult, error) {
		if req.Command != "git" {
			t.Fatal("unexpected command")
		}
		return runCommandInWork(ctx, req, filepath.Join(handler.store.root, "work"), func() error { return nil })
	}
	return handler, calls
}

// gitArguments supplies synthetic numeric identities and never accepts a caller-provided pack.
// gitArguments подставляет тестовые идентификаторы без пакета от вызывающего кода.
func gitArguments(provider, action, head string) map[string]any {
	args := map[string]any{"provider": provider, "operation": action, "directory": "work/source", "branch": "main", "head_sha": head, "connection_ref": "int_fixture123"}
	if provider == "github" {
		args["repository_id"], args["repository_full_name"] = 42, "fixture/test"
	} else {
		args["project_id"], args["project_path"] = 42, "fixture/test"
	}
	return args
}

// gitTool exercises argument validation, both owner checks and terminal activity recording.
// gitTool проходит проверку аргументов, проверки владельца и регистрацию результата операции.
func gitTool(t *testing.T, h *Handler, args map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	value, err := h.call(t.Context(), "workspace-git-"+args["operation"].(string), runtimecontract.WorkspaceToolGit, raw)
	if err != nil {
		t.Fatal(args["operation"], err)
	}
	return value.(map[string]any)
}

// gitFixtureCommand runs only in the synthetic repository with the fixed child environment.
// gitFixtureCommand запускает Git в тестовом репозитории с фиксированным окружением процесса.
func gitFixtureCommand(t *testing.T, directory string, args ...string) string {
	t.Helper()
	c := exec.CommandContext(t.Context(), "/usr/bin/git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "core.hooksPath=/dev/null"}, args...)...)
	c.Dir, c.Env = directory, commandEnvironment(false)
	raw, err := c.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(raw))
	}
	return strings.TrimSpace(string(raw))
}

// TestGitTransportRoundTrip applies a real incremental bundle to the original repository.
// A repeated fetch must preserve local edits. No pack reaches the model or the activity stream.
// TestGitTransportRoundTrip применяет реальный пакет изменений к исходному репозиторию.
// Повторный fetch сохраняет правки. Пакеты не попадают к модели и в журнал действий.
func TestGitTransportRoundTrip(t *testing.T) {
	for _, provider := range []string{"github", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			h, calls := gitFixture(t, provider)
			remote := t.TempDir()
			gitFixtureCommand(t, remote, "init", "-q", "--initial-branch=main")
			gitFixtureCommand(t, remote, "commit", "-qm", "one", "--allow-empty")
			large := provider == "gitlab"
			content := make([]byte, gittransfer.PartSize+1327)
			if large {
				rand.Read(content)
				if os.WriteFile(filepath.Join(remote, "data.bin"), content, 0600) != nil {
					t.Fatal("write large fixture")
				}
				gitFixtureCommand(t, remote, "add", "data.bin")
			}
			gitFixtureCommand(t, remote, "commit", "-qm", "two", "--allow-empty")
			base := gitFixtureCommand(t, remote, "rev-parse", "HEAD")
			gitFixtureCommand(t, remote, "bundle", "create", "initial.bundle", "refs/heads/main")
			initial, err := os.ReadFile(filepath.Join(remote, "initial.bundle"))
			if err != nil {
				t.Fatal(err)
			}
			parts := make(map[string]map[int64]*gittransfer.Part)
			h.transfer = func(ctx context.Context, r gittransfer.Request) (gittransfer.Response, error) {
				if p := r.Part; p != nil {
					ref := "gitb_" + p.Digest
					if parts[ref] == nil {
						parts[ref] = map[int64]*gittransfer.Part{}
					}
					copy := *p
					copy.Content = bytes.Clone(p.Content)
					parts[ref][p.Offset] = &copy
					return gittransfer.Response{Ref: ref, Next: p.Offset + int64(len(p.Content))}, nil
				}
				return gittransfer.Response{Part: parts[r.Ref][r.Offset]}, nil
			}
			field, encoded, err := gittransfer.Export(t.Context(), initial, gittransfer.Request{}, h.transfer)
			if err != nil || large != (field == "bundle_ref") {
				t.Fatal("unexpected transfer encoding", err)
			}
			owner := h.owner
			writes := 0
			h.owner = func(ctx context.Context, id, name string, args map[string]any) (map[string]any, error) {
				if name != "invoke_integration" {
					return owner(ctx, id, name, args)
				}
				fields := args["input"].(map[string]any)
				response := map[string]any{"head_sha": fields["head_sha"]}
				switch args["grant_ref"] {
				case "grt_fixture_fetch":
					response[field] = encoded
				case "grt_fixture_push":
					writes++
					if fields["expected_old_sha"] != gitZero || fields["base_sha"] != base {
						t.Fatal("missing publication fences")
					}
					inline, _ := fields["bundle_base64"].(string)
					ref, _ := fields["bundle_ref"].(string)
					if large != (ref != "") {
						t.Fatal("wrong delta encoding")
					}
					data, err := gittransfer.Import(ctx, inline, gittransfer.Request{Ref: ref}, h.transfer)
					if err != nil || os.WriteFile(filepath.Join(remote, "delta.bundle"), data, 0o600) != nil {
						t.Fatal("missing delta")
					}
					gitFixtureCommand(t, remote, "bundle", "verify", "delta.bundle")
					gitFixtureCommand(t, remote, "fetch", "--quiet", "./delta.bundle", "refs/heads/kodex/unit:refs/heads/kodex/unit")
					response["branch"] = "kodex/unit"
					response["head_sha"] = gitFixtureCommand(t, remote, "rev-parse", "refs/heads/kodex/unit")
				default:
					t.Fatal("unexpected grant")
				}
				raw, _ := json.Marshal(response)
				return map[string]any{"ok": true, "invocationRef": "inv_synthetic", "result": string(raw)}, nil
			}
			fetch := gitArguments(provider, "fetch", base)
			if result := gitTool(t, h, fetch); len(result) != 3 || result["head_sha"] != base {
				t.Fatal("invalid fetch receipt")
			}
			local := filepath.Join(h.store.root, "work", "source")
			if gitFixtureCommand(t, local, "rev-list", "--count", "HEAD") != "2" || gitFixtureCommand(t, local, "remote") != "" {
				t.Fatal("missing history or retained scratch origin")
			}
			gitFixtureCommand(t, local, "switch", "-qc", "kodex/unit")
			if err := os.WriteFile(filepath.Join(local, "note"), []byte("local change"), 0o660); err != nil {
				t.Fatal(err)
			}
			gitTool(t, h, fetch)
			if gitFixtureCommand(t, local, "branch", "--show-current") != "kodex/unit" || gitFixtureCommand(t, local, "status", "--short") != "?? note" {
				t.Fatal("existing work was changed")
			}
			if large {
				initial, err := os.ReadFile(filepath.Join(local, "data.bin"))
				if err != nil || !bytes.Equal(initial, content) {
					t.Fatal("different large checkout")
				}
				rand.Read(content)
				if os.WriteFile(filepath.Join(local, "data.bin"), content, 0600) != nil {
					t.Fatal("write large change")
				}
				gitFixtureCommand(t, local, "add", "data.bin")
			}
			gitFixtureCommand(t, local, "add", "note")
			gitFixtureCommand(t, local, "commit", "-qm", "change")
			head := gitFixtureCommand(t, local, "rev-parse", "HEAD")
			push := gitArguments(provider, "push", head)
			push["branch"], push["base_branch"], push["base_sha"], push["expected_old_sha"] = "kodex/unit", "main", base, gitZero
			if gitTool(t, h, push)["head_sha"] != head || writes != 1 {
				t.Fatal("wrong publication")
			}
			if gitFixtureCommand(t, remote, "show", "kodex/unit:note") != "local change" {
				t.Fatal("missing change")
			}
			push["head_sha"] = strings.Repeat("d", 40)
			raw, _ := json.Marshal(push)
			if _, err := h.call(t.Context(), "wrong-head", runtimecontract.WorkspaceToolGit, raw); err == nil || writes != 1 {
				t.Fatal("wrong local head reached owner")
			}
			logged, _ := json.Marshal(calls)
			for _, private := range []string{"bundle", encoded, "int_fixture123", head, "local change"} {
				if bytes.Contains(logged, []byte(private)) {
					t.Fatal("private bytes in activity")
				}
			}
		})
	}
}

// TestGitProposalInstalledCLI uses the actual binaries from the developer image against
// a single loopback endpoint. No GitHub or GitLab service or credentials are required.
// TestGitProposalInstalledCLI проверяет реальные программы образа через локальный адрес.
// Внешний GitHub или GitLab и учётные данные не требуются.
func TestGitProposalInstalledCLI(t *testing.T) {
	dir := os.Getenv("KODEX_TEST_GIT_CLI_DIR")
	if dir == "" {
		t.Skip("set KODEX_TEST_GIT_CLI_DIR to the developer image CLI directory")
	}
	for _, provider := range []string{"github", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			h, calls := gitFixture(t, provider)
			local := filepath.Join(h.store.root, "work", "source")
			if err := os.Mkdir(local, 0o770); err != nil {
				t.Fatal(err)
			}
			gitFixtureCommand(t, local, "init", "-q", "--initial-branch=kodex/unit")
			gitFixtureCommand(t, local, "commit", "-qm", "base", "--allow-empty")
			base := gitFixtureCommand(t, local, "rev-parse", "HEAD")
			gitFixtureCommand(t, local, "commit", "-qm", "next", "--allow-empty")
			head := gitFixtureCommand(t, local, "rev-parse", "HEAD")
			owner, execute := h.owner, h.execute
			h.execute = func(ctx context.Context, req ExecutorRequest) (CommandResult, error) {
				if req.Command == "git" {
					return execute(ctx, req)
				}
				home, err := proposalHome()
				if err != nil {
					t.Fatal(err)
				}
				defer os.RemoveAll(home)
				if provider == "github" && req.Command != "gh" || provider == "gitlab" && req.Command != "glab" {
					t.Fatal("wrong provider CLI")
				}
				cmd := exec.CommandContext(ctx, filepath.Join(dir, req.Command), req.Proposal.arguments()...)
				cmd.Env, cmd.Dir = proposalEnvironment(home, req.Command), home
				cmd.Stdin = bytes.NewReader(req.Proposal.Input)
				if err := cmd.Run(); err != nil {
					t.Fatal("CLI refused local request", err)
				}
				return CommandResult{Status: "SUCCEEDED"}, nil
			}
			proposals := 0
			h.owner = func(ctx context.Context, id, name string, args map[string]any) (map[string]any, error) {
				if name != "invoke_integration" {
					return owner(ctx, id, name, args)
				}
				proposals++
				fields := args["input"].(map[string]any)
				if args["grant_ref"] != "grt_fixture_propose" || fields["title"] != "synthetic title" || fields["body"] != "private fixture" || fields["bundle_base64"] != nil {
					t.Fatal("unexpected proposal")
				}
				return map[string]any{"ok": true, "result": fmt.Sprintf(`{"url":"https://example.invalid/proposals/7","number":7,"head_sha":%q}`, head)}, nil
			}
			args := gitArguments(provider, "propose", head)
			args["branch"], args["base_branch"], args["base_sha"], args["title"], args["body"] = "kodex/unit", "main", base, "synthetic title", "private fixture"
			receipt := gitTool(t, h, args)
			if proposals != 1 || receipt["number"] != int64(7) {
				t.Fatal("missing proposal confirmation")
			}
			activity, _ := json.Marshal(calls)
			if bytes.Contains(activity, []byte("private fixture")) {
				t.Fatal("proposal body was logged")
			}
		})
	}
}

// TestGitProposalRequiresOneExactPost rejects an invented CLI success, changed body, wrong
// path and replay. Even a successful local exit cannot authorize a different request.
// TestGitProposalRequiresOneExactPost отклоняет ложный успех CLI, замену тела, неверный
// путь и повтор. Успешный выход локальной программы не разрешает иной запрос.
func TestGitProposalRequiresOneExactPost(t *testing.T) {
	for _, test := range []string{"missing", "body", "path", "duplicate", "exact"} {
		t.Run(test, func(t *testing.T) {
			h, _ := gitFixture(t, "github")
			h.execute = func(ctx context.Context, req ExecutorRequest) (CommandResult, error) {
				endpoint := req.Proposal.arguments()[1]
				data := req.Proposal.Input
				switch test {
				case "missing":
					return CommandResult{Status: "SUCCEEDED"}, nil
				case "body":
					data = []byte("{}")
				case "path":
					endpoint += "/other"
				}
				client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
				for i := 0; i < 2; i++ {
					r, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
					if err != nil {
						t.Fatal(err)
					}
					r.Header.Set("Content-Type", "application/json")
					resp, err := client.Do(r)
					if err != nil {
						t.Fatal(err)
					}
					resp.Body.Close()
					if test != "duplicate" {
						break
					}
				}
				return CommandResult{Status: "SUCCEEDED"}, nil
			}
			err := h.gitProposal(t.Context(), gitRequest{Provider: "github", Branch: "kodex/unit", BaseBranch: "main", Title: "fixture", Body: "private fixture"})
			if (err == nil) != (test == "exact") {
				t.Fatal("wrong proposal decision")
			}
		})
	}
}

// TestGitBoundaryRejectsUnboundInput denies unsafe refs, mismatched targets and opaque pack
// inputs before any local execution or invocation. A pending owner response never becomes success.
// TestGitBoundaryRejectsUnboundInput исключает опасные ссылки, другую цель и пакеты со стороны
// модели до запуска команды или интеграции. Ожидание решения не считается успехом.
func TestGitBoundaryRejectsUnboundInput(t *testing.T) {
	h, _ := gitFixture(t, "github")
	h.execute = func(context.Context, ExecutorRequest) (CommandResult, error) {
		t.Fatal("unexpected command")
		return CommandResult{}, errGit
	}
	owner := h.owner
	calls := 0
	h.owner = func(ctx context.Context, id, name string, args map[string]any) (map[string]any, error) {
		if name != "invoke_integration" {
			return owner(ctx, id, name, args)
		}
		calls++
		return map[string]any{"ok": false, "owner_decision_required": true}, nil
	}
	base := strings.Repeat("a", 40)
	for key, value := range map[string]string{
		"branch": "main", "base_branch": "../main", "base_sha": gitZero, "head_sha": "HEAD", "connection_ref": "int_other",
		"directory": "work/../x", "expected_old_sha": "-f", "bundle_base64": "caller", "repository_full_name": "../other", "project_path": "owner/test",
	} {
		args := gitArguments("github", "push", strings.Repeat("b", 40))
		args["branch"], args["base_branch"], args["base_sha"], args["expected_old_sha"] = "kodex/unit", "main", base, gitZero
		args[key] = value
		raw, _ := json.Marshal(args)
		if _, err := h.call(t.Context(), "invalid-"+key, runtimecontract.WorkspaceToolGit, raw); err == nil || calls != 0 {
			t.Fatal("unsafe Git argument passed", key)
		}
	}
	raw, _ := json.Marshal(gitArguments("github", "fetch", base))
	if _, err := h.call(t.Context(), "waiting-decision", runtimecontract.WorkspaceToolGit, raw); err != errGitDecision || calls != 1 {
		t.Fatal("pending decision incorrectly handled", err)
	}
}

// TestGitReservedNames protects other workflows and server-owned markers before any CLI runs.
// TestGitReservedNames защищает служебные ветки и метки владельца до запуска CLI.
func TestGitReservedNames(t *testing.T) {
	g := gitRequest{Provider: "github", RepositoryID: 1, RepositoryName: "owner/source", Directory: "work/source", Operation: "propose", Head: strings.Repeat("a", 40), Base: strings.Repeat("b", 40), BaseBranch: "main", Title: "fixture", Body: "fixture"}
	for _, name := range []string{"kodex/bundle/internal", "kodex/writeback/internal", "refs/heads/main", "kodex/x.lock", "kodex/.hidden", "kodex/other..branch"} {
		g.Branch = name
		if _, err := g.fields(12); err == nil {
			t.Fatalf("accepted reserved branch %q", name)
		}
	}
	g.Branch = "kodex/unit"
	if _, err := g.fields(12); err != nil {
		t.Fatal("valid branch denied")
	}
	g.Body = "[kodex-effect:fixture]"
	if _, err := g.fields(12); err == nil {
		t.Fatal("accepted a caller-selected marker")
	}
}
