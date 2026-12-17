package codex

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// workingInputFixture allocates an isolated temporary root and delegates complete source setup.
// workingInputFixture выделяет изолированный временный root и передаёт создание источника helper.
func workingInputFixture(t *testing.T) (model.Input, string, string) {
	t.Helper()
	return workingInputAtRoot(t, t.TempDir())
}

// setFixtureInputModes sets exact access on synthetic inputs independently of the test process umask.
// setFixtureInputModes задаёт точные права тестовых входных файлов независимо от маски процесса.
func setFixtureInputModes(t *testing.T, root, source string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(source, mode); err != nil {
		t.Fatal(err)
	}
	for dir := filepath.Dir(source); dir != root; dir = filepath.Dir(dir) {
		if !strings.HasPrefix(dir, root+string(filepath.Separator)) {
			t.Fatal("input fixture outside temporary directory")
		}
		if err := os.Chmod(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
}

// workingInputAtRoot creates deterministic INPUT bytes and the minimal runtime directories under
// a caller-selected disposable root, returning descriptor/source/copy paths with current process ownership.
// workingInputAtRoot создаёт детерминированные INPUT bytes и минимальные runtime directories под
// выбранным disposable root, возвращая descriptor/source/copy paths с owner текущего процесса.
func workingInputAtRoot(t *testing.T, root string) (model.Input, string, string) {
	t.Helper()
	input, source, target := workingInputDescriptor(root)
	relative := "input/aset_abcdefgh/files/0001-brief.txt"
	for _, directory := range []string{filepath.Dir(relative), "work", ".kodex/outbox", "knowledge", "context"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(source, []byte("bounded task input\n"), 0o440); err != nil {
		t.Fatal(err)
	}
	setFixtureInputModes(t, root, source, 0o440)
	return input, source, target
}

// workingInputDescriptor constructs synthetic attachment metadata and exact payload digest plus
// canonical source/working-copy paths without creating files or proving external attachment provenance.
// workingInputDescriptor строит synthetic attachment metadata, точный payload digest и
// канонические source/working-copy paths без создания файлов и доказательства внешнего происхождения.
func workingInputDescriptor(root string) (model.Input, string, string) {
	payload := []byte("bounded task input\n")
	digest := sha256.Sum256(payload)
	artifact := runtimecontract.RunnerInputArtifact{Ref: "artifact_abcdefgh", FileName: "brief.txt", MediaType: "text/plain",
		Digest: "sha256:" + hex.EncodeToString(digest[:]), SizeBytes: int64(len(payload)), Revision: 1, Version: 1,
		Scope: runtimecontract.AttachmentScopeInput, Position: 1, Source: "CONTROL_CENTER", AttachmentSetRef: "aset_abcdefgh",
		AttachmentPurpose: "RUN_INPUT", Provenance: "CURRENT_TURN"}
	input := model.Input{WorkspaceRoot: root, WorkspacePolicy: runtimecontract.RuntimeWorkspacePolicyV1(), AttachmentSetRef: "aset_abcdefgh",
		AttachmentSets: []runtimecontract.RunnerAttachmentSet{{Ref: "aset_abcdefgh", ManifestDigest: strings.Repeat("a", 64), Purpose: "RUN_INPUT", Scope: runtimecontract.AttachmentScopeInput, Provenance: "CURRENT_TURN"}},
		InputArtifacts: []runtimecontract.RunnerInputArtifact{artifact}}
	relative := "input/aset_abcdefgh/files/0001-brief.txt"
	source := filepath.Join(root, relative)
	return input, source, filepath.Join(root, "work", relative)
}

// persistentWorkingFixture creates real files and an opt-in binding without simulating owner BIND.
// These tests exercise the locked preparation helper; mount/authority need separate native proof.
// persistentWorkingFixture создаёт настоящие файлы и opt-in binding, не имитируя owner BIND.
// Здесь проверяется preparation helper; mount/authority требуют отдельного native proof.
func persistentWorkingFixture(t *testing.T) (model.Input, string, string) {
	t.Helper()
	input, source, target := workingInputFixture(t)
	input.Mode, input.AssistantScope = runtimecontract.RunnerModeTurn, runtimecontract.AssistantScopeNone
	input.OrganizationRef, input.ProjectRef = "org_fixture000", "prj_fixture000"
	input.SessionRef, input.AgentRef = "ses_fixture000", "agt_fixture000"
	input.RoleRuntimeContractRevision = runtimecontract.WorkspaceStorageRuntimeContractRevision
	input.WorkspaceStorage = &runtimecontract.WorkspaceStorageBinding{Profile: runtimecontract.WorkspaceStorageProfile,
		Scope:        runtimecontract.WorkspaceStorageScope{OrganizationRef: input.OrganizationRef, ProjectRef: input.ProjectRef, SessionRef: input.SessionRef, AgentRef: input.AgentRef},
		WorkspaceRef: "wks_fixture000", Generation: 1}
	return input, source, target
}

// preparePersistentFixture invokes real preparation with owned descriptors but no fake mount authority.
// The production opener must still validate its read-only exact-subPath proof separately.
// preparePersistentFixture вызывает настоящую подготовку с owned descriptors, не fake mount authority.
// Production opener отдельно проверяет read-only exact-subPath proof.
func preparePersistentFixture(t *testing.T, input model.Input) error {
	t.Helper()
	directory, err := os.Open(filepath.Join(input.WorkspaceRoot, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	root, err := os.OpenRoot(filepath.Join(input.WorkspaceRoot, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	return preparePersistentWorkingTree(t.Context(), input, root, directory, uint32(os.Geteuid()))
}

// TestPersistentWorkingTreeKeepsDraftAndEditedInput proves preservation and current-original checks.
// A corrupted original must fail even though an independently edited working copy already exists.
// TestPersistentWorkingTreeKeepsDraftAndEditedInput доказывает сохранение draft и проверку оригинала.
// Повреждённый оригинал отклоняется и при уже существующей изменённой рабочей копии.
func TestPersistentWorkingTreeKeepsDraftAndEditedInput(t *testing.T) {
	input, source, target := persistentWorkingFixture(t)
	if err := preparePersistentFixture(t, input); err != nil {
		t.Fatal(err)
	}
	for file, mode := range map[string]os.FileMode{source: 0o440, target: 0o660, filepath.Dir(target): 0o770 | os.ModeSetgid} {
		info, err := os.Stat(file)
		if err != nil || info.Mode()&(os.ModeSetgid|os.ModePerm) != mode {
			t.Fatalf("unexpected shared mode for %s", filepath.Base(file))
		}
	}
	guidePath := filepath.Join(input.WorkspaceRoot, "work", workspaceGuideName)
	guide, err := os.ReadFile(guidePath)
	if err != nil || strings.Contains(string(guide), "рабочие файлы\nсбрасываются") || !strings.Contains(string(guide), "не дают\nполномочий на повтор внешнего действия") {
		t.Fatal("persistent guide contradicts preservation or grants external replay")
	}
	draft := filepath.Join(input.WorkspaceRoot, "work", "draft.go")
	edited := map[string]string{draft: "package draft\n", target: "edited source copy\n", guidePath: "custom notes\n"}
	for name, value := range edited {
		if err := os.WriteFile(name, []byte(value), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := preparePersistentFixture(t, input); err != nil {
		t.Fatal(err)
	}
	edited[source] = "bounded task input\n"
	for name, value := range edited {
		if raw, err := os.ReadFile(name); err != nil || string(raw) != value {
			t.Fatal("persistent preparation replaced existing work or original bytes")
		}
	}
	if err := os.Chmod(source, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("changed task input\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(source, 0o440); err != nil {
		t.Fatal(err)
	}
	if err := preparePersistentFixture(t, input); err == nil {
		t.Fatal("edited working copy concealed current original tampering")
	}
	if raw, _ := os.ReadFile(draft); string(raw) != "package draft\n" {
		t.Fatal("refusal deleted saved work")
	}
}

// TestPersistentWorkingTreeMaterializesOnlyInputScope verifies that current INPUT is copied
// while even physically materialized SESSION and KNOWLEDGE originals remain outside work.
// TestPersistentWorkingTreeMaterializesOnlyInputScope проверяет копирование текущего INPUT.
// Смонтированные оригиналы SESSION и KNOWLEDGE остаются за пределами рабочего каталога.
func TestPersistentWorkingTreeMaterializesOnlyInputScope(t *testing.T) {
	input, _, target := persistentWorkingFixture(t)
	for _, artifact := range []runtimecontract.RunnerInputArtifact{
		{AttachmentSetRef: "aset_history1", Scope: runtimecontract.AttachmentScopeSession, FileName: "history.txt", Position: 1},
		{Scope: runtimecontract.AttachmentScopeKnowledge, FileName: "knowledge.txt", Position: 1},
	} {
		path, err := runtimecontract.ArtifactWorkspacePath(input.AttachmentSetRef, artifact)
		if err != nil {
			t.Fatal(err)
		}
		relative := strings.TrimPrefix(path, runtimecontract.RuntimeWorkspaceRoot+"/")
		mounted := filepath.Join(input.WorkspaceRoot, relative)
		if err := os.MkdirAll(filepath.Dir(mounted), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mounted, []byte("read-only context\n"), 0o440); err != nil {
			t.Fatal(err)
		}
		input.InputArtifacts = append(input.InputArtifacts, artifact)
	}
	if err := preparePersistentFixture(t, input); err != nil {
		t.Fatal(err)
	}
	if copy, err := os.ReadFile(target); err != nil || string(copy) != "bounded task input\n" {
		t.Fatal("current INPUT was not copied")
	}
	for _, relative := range []string{"work/input/aset_history1", "work/knowledge"} {
		if _, err := os.Lstat(filepath.Join(input.WorkspaceRoot, relative)); !os.IsNotExist(err) {
			t.Fatal("read-only attachment scope appeared under work")
		}
	}
}

// TestPersistentWorkingTreeRefusesUnsafeCopyWithoutDeletingData checks real link and quota failures.
// The directory budget counts missing INPUT parent directories before materialization starts.
// TestPersistentWorkingTreeRefusesUnsafeCopyWithoutDeletingData проверяет link и quota отказы.
// Directory budget учитывает недостающие INPUT parents до начала материализации.
func TestPersistentWorkingTreeRefusesUnsafeCopyWithoutDeletingData(t *testing.T) {
	for _, kind := range []string{"hardlink", "symlink", "parent-symlink", "entry-quota", "byte-quota"} {
		t.Run(kind, func(t *testing.T) {
			input, _, target := persistentWorkingFixture(t)
			draft := filepath.Join(input.WorkspaceRoot, "work", "saved.txt")
			if err := os.WriteFile(draft, []byte("keep"), 0o640); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "hardlink", "symlink":
				if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
					t.Fatal(err)
				}
				var err error
				if kind == "hardlink" {
					err = os.Link(draft, target)
				} else {
					err = os.Symlink(draft, target)
				}
				if err != nil {
					t.Fatal(err)
				}
			case "parent-symlink":
				if err := os.Symlink(".", filepath.Join(input.WorkspaceRoot, "work", "input")); err != nil {
					t.Fatal(err)
				}
			case "entry-quota":
				input.WorkspacePolicy.MaximumFileCount = 7
			case "byte-quota":
				input.WorkspacePolicy.MaximumWritableBytes = int64(len(materializedWorkspaceGuide(input)))
			}
			if err := preparePersistentFixture(t, input); err == nil {
				t.Fatal("unsafe persistent preparation accepted")
			}
			if raw, err := os.ReadFile(draft); err != nil || string(raw) != "keep" {
				t.Fatal("closed refusal deleted saved bytes")
			}
			if _, err := os.Lstat(filepath.Join(input.WorkspaceRoot, "work", workspaceGuideName)); !os.IsNotExist(err) {
				t.Fatal("preflight refusal wrote the platform guide")
			}
		})
	}
}

// TestPersistentWorkingTreeRejectsSpecialOriginal refuses a stale FIFO without waiting for its
// producer and without exposing an empty working copy at the canonical path.
// TestPersistentWorkingTreeRejectsSpecialOriginal отклоняет FIFO без ожидания записи
// и без создания пустой рабочей копии по каноническому пути.
func TestPersistentWorkingTreeRejectsSpecialOriginal(t *testing.T) {
	input, source, target := persistentWorkingFixture(t)
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(source, 0o440); err != nil {
		t.Fatal(err)
	}
	if err := preparePersistentFixture(t, input); err == nil {
		t.Fatal("FIFO was accepted as an INPUT artifact")
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("invalid original created a working copy")
	}
}

// TestPublishNewWorkingFileDoesNotExposePartialOrReplace tests actual staged writes and atomic
// no-replace semantics, allowing a retry after an interrupted copy without changing an edited file.
// TestPublishNewWorkingFileDoesNotExposePartialOrReplace проверяет временную запись и запрет
// замены существующего файла, разрешая повтор после прерванного копирования.
func TestPublishNewWorkingFileDoesNotExposePartialOrReplace(t *testing.T) {
	root := t.TempDir()
	parent, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	fd, name := int(parent.Fd()), "local.txt"
	if err := publishNewWorkingFile(t.Context(), fd, name, 0o660, func(file *os.File) error {
		_, _ = file.WriteString("partial")
		return errors.New("synthetic copy interruption")
	}); err == nil {
		t.Fatal("interrupted copy accepted")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal("interrupted copy left a visible file")
	}
	target := filepath.Join(root, name)
	if err := os.WriteFile(target, []byte("edited"), 0o660); err != nil {
		t.Fatal(err)
	}
	if err := publishNewWorkingFile(t.Context(), fd, name, 0o660, func(file *os.File) error {
		_, err := file.WriteString("original")
		return err
	}); err == nil {
		t.Fatal("pending copy replaced existing work")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "edited" {
		t.Fatal("existing work changed")
	}
}
