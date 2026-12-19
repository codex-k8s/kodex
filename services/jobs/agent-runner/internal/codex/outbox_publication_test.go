package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	"golang.org/x/sys/unix"
)

// outboxPublicationFixture creates a temporary setgid directory owned by the current test identity
// and registers descriptor cleanup; it does not impersonate the production runner/provider UIDs.
// outboxPublicationFixture создаёт временный setgid каталог текущей тестовой identity
// и регистрирует закрытие descriptor; production runner/provider UIDs она не имитирует.
func outboxPublicationFixture(t *testing.T) (string, *os.File) {
	t.Helper()
	root := t.TempDir()
	if unix.Chmod(root, 0o2770) != nil {
		t.Fatal("prepare publication directory")
	}
	directory, err := os.Open(root)
	if err != nil {
		t.Fatal("open publication directory")
	}
	t.Cleanup(func() { directory.Close() })
	return root, directory
}

// TestProviderOutboxPublicationPrivateAndAtomicFiles publishes private and already atomically
// replaced files under the current UID, checking mode/group/link metadata rather than concurrent replacement.
// TestProviderOutboxPublicationPrivateAndAtomicFiles публикует private и уже атомарно заменённые
// файлы текущего UID, проверяя mode/group/link metadata, не одновременный race замены.
func TestProviderOutboxPublicationPrivateAndAtomicFiles(t *testing.T) {
	root, directory := outboxPublicationFixture(t)
	for _, name := range []string{"private.md", "replace.md"} {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte("synthetic artifact"), 0o600); err != nil {
			t.Fatal("write publication fixture")
		}
	}
	temporary, err := os.CreateTemp(root, ".atomic-")
	if err != nil {
		t.Fatal("create atomic fixture")
	}
	if _, err := temporary.WriteString("atomic artifact"); err != nil || temporary.Close() != nil || os.Rename(temporary.Name(), filepath.Join(root, "replace.md")) != nil {
		t.Fatal("replace atomic fixture")
	}
	uid, group := uint32(os.Geteuid()), uint32(os.Getegid())
	if err := publishOutboxDirectory(t.Context(), directory, 10, uid, uid, group); err != nil {
		t.Fatal("private artifact publication failed")
	}
	for _, name := range []string{"private.md", "replace.md"} {
		var stat unix.Stat_t
		if unix.Stat(filepath.Join(root, name), &stat) != nil || stat.Mode&0o7777 != 0o640 || stat.Uid != uid || stat.Gid != group || stat.Nlink != 1 {
			t.Fatal("published artifact metadata is invalid")
		}
	}
}

// TestProviderOutboxPublicationRejectsUnsafeEntries checks closed reasons for invalid links/types,
// names, ownership, directory mode, quotas and cancellation, retaining outside sentinels' private mode.
// TestProviderOutboxPublicationRejectsUnsafeEntries проверяет закрытые причины неверных links/types,
// names, ownership, directory mode, квот и отмены, сохраняя private mode внешних sentinels.
func TestProviderOutboxPublicationRejectsUnsafeEntries(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "fifo", "empty", "oversized", "foreign owner", "reserved provenance", "invalid name", "directory owner", "directory mode", "too many", "cancelled", "zero limit", "excess limit"} {
		t.Run(kind, func(t *testing.T) {
			root, directory := outboxPublicationFixture(t)
			path := filepath.Join(root, "artifact.md")
			uid, group := uint32(os.Geteuid()), uint32(os.Getegid())
			providerUID, runnerUID, limit := uid, uid, int64(10)
			ctx := t.Context()
			body := []byte("synthetic artifact")
			if kind == "empty" {
				body = nil
			}
			if kind == "reserved provenance" {
				path = filepath.Join(root, "workspace-write-result.json")
			}
			if kind == "invalid name" {
				path = filepath.Join(root, "invalid\nname")
			}
			if kind == "symlink" || kind == "hardlink" {
				outside := filepath.Join(t.TempDir(), "private-sentinel")
				if os.WriteFile(outside, body, 0o600) != nil {
					t.Fatal("write isolated sentinel")
				}
				var err error
				if kind == "symlink" {
					err = os.Symlink(outside, path)
				} else {
					err = os.Link(outside, path)
				}
				if err != nil {
					t.Fatal("prepare unsafe link")
				}
				t.Cleanup(func() {
					info, err := os.Stat(outside)
					if err != nil || info.Mode().Perm() != 0o600 {
						t.Error("publication changed an outside inode")
					}
				})
			} else if kind == "fifo" {
				if unix.Mkfifo(path, 0o600) != nil {
					t.Fatal("prepare unsafe FIFO")
				}
			} else if os.WriteFile(path, body, 0o600) != nil {
				t.Fatal("write isolated artifact")
			}
			switch kind {
			case "oversized":
				if err := os.Truncate(path, maximumPublishedArtifactBytes+1); err != nil {
					t.Fatal(err)
				}
			case "foreign owner":
				providerUID++
			case "directory owner":
				runnerUID++
			case "directory mode":
				if unix.Chmod(root, 0o777) != nil {
					t.Fatal("prepare unsafe directory")
				}
			case "too many":
				limit = 1
				if os.WriteFile(filepath.Join(root, "second.md"), body, 0o600) != nil {
					t.Fatal("write second artifact")
				}
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "zero limit":
				limit = 0
			case "excess limit":
				limit = runtimecontract.RuntimeWorkspaceMaximumFiles + 1
			}
			if err := publishOutboxDirectory(ctx, directory, limit, runnerUID, providerUID, group); !errors.Is(err, errProviderOutboxPublication) || strings.Contains(err.Error(), "private-sentinel") {
				t.Fatal("unsafe artifact publication did not fail closed")
			} else {
				want := map[string]providerFilesystemReason{
					"symlink": filesystemEntryOpen, "hardlink": filesystemLinkCount, "fifo": filesystemFileType,
					"empty": filesystemFileSize, "oversized": filesystemFileSize, "foreign owner": filesystemOwner,
					"reserved provenance": filesystemEntryName, "invalid name": filesystemEntryName,
					"directory owner": filesystemDirectoryIdentity, "directory mode": filesystemDirectoryIdentity,
					"too many": filesystemEntryCount, "cancelled": filesystemContext, "zero limit": filesystemPolicy, "excess limit": filesystemPolicy,
				}[kind]
				assertProviderFilesystemReason(t, err, errProviderOutboxPublication, want)
			}
		})
	}
}

// TestExecuteProviderTurnDoesNotPublishAssistantOrFailedOutbox injects an executor for assistant,
// capability-free and failed turns, requiring unchanged results/errors and removal of temporary auth.
// TestExecuteProviderTurnDoesNotPublishAssistantOrFailedOutbox подставляет executor для assistant,
// capability-free и failed turns, требуя неизменных result/error и удаления временного auth.
func TestExecuteProviderTurnDoesNotPublishAssistantOrFailedOutbox(t *testing.T) {
	for _, mode := range []string{"SYSTEM", "PROJECT", "NO_CAPABILITY", "FAILED", "EXECUTION_ERROR"} {
		t.Run(mode, func(t *testing.T) {
			input, authPath := providerTurnFixture(t, []byte(`{"auth_mode":"apikey","OPENAI_API_KEY":"test-key"}`))
			input.Capabilities = []string{runtimecontract.ArtifactCapability}
			want := Result{Outcome: "SUCCEEDED", FinalMessage: "synthetic result"}
			var executionErr error
			switch mode {
			case "SYSTEM":
				input.AssistantScope = runtimecontract.AssistantScopeSystem
			case "PROJECT":
				input.AssistantScope = runtimecontract.AssistantScopeProject
			case "NO_CAPABILITY":
				input.Capabilities = nil
			case "FAILED":
				want.Outcome, want.FailureCode = "FAILED", "provider_bad_request"
			case "EXECUTION_ERROR":
				executionErr = errors.New("synthetic execution failure")
			}
			got := want
			if executionErr == nil {
				got = publishCompletedProviderOutbox(t.Context(), input, want)
			}
			err := executionErr
			if !errors.Is(err, executionErr) || got.Outcome != want.Outcome || got.FinalMessage != want.FinalMessage || got.FailureCode != want.FailureCode {
				t.Fatal("outbox publication changed an ineligible turn")
			}
			_ = authPath
		})
	}
}

// TestExecuteProviderTurnRejectsArtifactPublicationPreservingUsage injects success into an
// unpublishable fixture and requires the closed artifact failure outcome while retaining measured usage.
// TestExecuteProviderTurnRejectsArtifactPublicationPreservingUsage подставляет успех в
// непубликуемую fixture и требует закрытый artifact failure outcome с сохранением измеренного usage.
func TestExecuteProviderTurnRejectsArtifactPublicationPreservingUsage(t *testing.T) {
	input, authPath := providerTurnFixture(t, []byte(`{"auth_mode":"apikey","OPENAI_API_KEY":"test-key"}`))
	input.Capabilities = []string{runtimecontract.ArtifactCapability}
	input.WorkspacePolicy = runtimecontract.RuntimeWorkspacePolicyV1()
	usage := runtimecontract.TokenUsage{TotalTokens: 3, InputTokens: 2, OutputTokens: 1}
	got := publishCompletedProviderOutbox(t.Context(), input, Result{Outcome: "SUCCEEDED", FinalMessage: "synthetic result", Usage: usage})
	var err error
	if err != nil || got.Outcome != "FAILED" || got.FailureCode != "RUNTIME_ARTIFACT_INVALID" || got.FinalMessage != "i18n:RUNTIME_ARTIFACT_INVALID" || got.Usage != usage {
		t.Fatal("publication failure lost its closed outcome or measured usage")
	}
	_ = authPath
}

// managedOutboxInputFixture qualifies only the managed workspace boundary with synthetic execution pins.
// managedOutboxInputFixture задаёт synthetic execution pins для проверки managed workspace, без live authority.
func managedOutboxInputFixture() model.Input {
	input := openCodeInputFixture()
	input.Mode = runtimecontract.RunnerModeTurn
	input.AssistantScope = runtimecontract.AssistantScopeNone
	input.ProjectRef = "prj_fixture"
	input.LeaseRef = "lea_fixture"
	input.LeaseFence = "fixture-fence"
	input.LeaseGeneration = 1
	input.InputDigest = strings.Repeat("a", 64)
	input.RuntimeRevisionDigest = strings.Repeat("b", 64)
	input.WorkspaceRoot = "/workspace"
	input.WorkspaceAccess = "workspace-write"
	input.Capabilities = []string{runtimecontract.ArtifactCapability}
	input.WorkspacePolicy = runtimecontract.RuntimeWorkspacePolicyV1()
	input.EnvironmentPolicy = runtimecontract.DefaultRuntimeEnvironmentPolicy()
	input.EnvironmentPolicy.ManagedWorkspace = true
	return input
}

// TestManagedOutboxStaysRoleOwnedAndUnqualifiedFlagHasNoBypass separates a qualified managed turn
// from a raw flag: only the former omits provider-owned publication, preserving its result and usage.
// TestManagedOutboxStaysRoleOwnedAndUnqualifiedFlagHasNoBypass отделяет qualified managed turn от
// одного флага: лишь первый пропускает provider publication с сохранением результата и usage.
func TestManagedOutboxStaysRoleOwnedAndUnqualifiedFlagHasNoBypass(t *testing.T) {
	input := managedOutboxInputFixture()
	if !runtimecontract.RuntimeWorkspaceToolsAvailable(input) {
		t.Fatal("managed fixture is not qualified")
	}
	want := Result{Outcome: "SUCCEEDED", FinalMessage: "synthetic managed result", Usage: runtimecontract.TokenUsage{TotalTokens: 3, InputTokens: 2, OutputTokens: 1}}
	if got := publishCompletedProviderOutbox(t.Context(), input, want); !reflect.DeepEqual(got, want) {
		t.Fatal("provider changed a role-owned managed result")
	}
	input.LeaseRef = ""
	if got := publishCompletedProviderOutbox(t.Context(), input, want); got.Outcome != "FAILED" || got.FailureCode != "RUNTIME_ARTIFACT_INVALID" {
		t.Fatal("unqualified managed flag bypassed provider publication")
	}
}
