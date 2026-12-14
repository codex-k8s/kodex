package contextfiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/sys/unix"
)

// fakeSource provides fixed synthetic skill bytes, call counting and an optional read failure for local materialization tests, without network or owner storage.
// fakeSource предоставляет фиксированные синтетические байты навыка, счётчик вызовов и необязательную ошибку чтения для локальных тестов материализации без сети и хранилища владельца.
type fakeSource struct {
	mu    sync.Mutex
	body  []byte
	calls int
	fail  bool
}

// WriteSkillFile counts the call and writes configured bytes or returns unexpected EOF; it deliberately leaves pin verification to the materializer.
// WriteSkillFile учитывает вызов и записывает заданные байты либо возвращает неожиданный конец потока; проверка привязок намеренно остаётся материализатору.
func (source *fakeSource) WriteSkillFile(_ context.Context, _ runtimecontract.RunnerInput, _ runtimecontract.RuntimeSkillBundle, _ runtimecontract.RuntimeSkillFile, writer io.Writer) error {
	source.mu.Lock()
	source.calls++
	source.mu.Unlock()
	if source.fail {
		return io.ErrUnexpectedEOF
	}
	_, err := writer.Write(source.body)
	return err
}

// concurrentSkillSource exercises overlapping reads and cancellation without contacting the owner.
// concurrentSkillSource проверяет пересекающиеся чтения и отмену без обращений к владельцу.
type concurrentSkillSource func(context.Context, runtimecontract.RuntimeSkillBundle, runtimecontract.RuntimeSkillFile, io.Writer) error

// WriteSkillFile delegates to the scenario's controlled read under the original context.
// WriteSkillFile передаёт чтение управляемому сценарию под исходным контекстом.
func (source concurrentSkillSource) WriteSkillFile(ctx context.Context, _ runtimecontract.RunnerInput, skill runtimecontract.RuntimeSkillBundle, pin runtimecontract.RuntimeSkillFile, writer io.Writer) error {
	return source(ctx, skill, pin, writer)
}

// multiSkillFixture builds two distinct valid bundles with three pinned files each, including prepared subdirectories.
// multiSkillFixture строит два отдельных корректных навыка с тремя закреплёнными файлами и вложенными каталогами у каждого.
func multiSkillFixture() (runtimecontract.RunnerInput, runtimecontract.RuntimeContextSnapshot, map[string][]byte, time.Time) {
	input, snapshot, _, now := fixture()
	base := snapshot.Skills[0]
	snapshot.Skills = nil
	content := make(map[string][]byte)
	for index := 1; index <= 2; index++ {
		skill := base
		skill.BundleRef = fmt.Sprintf("sklb_fixture%02d", index)
		skill.RevisionRef = fmt.Sprintf("sklv_fixture%02d", index)
		skill.BindingRef = fmt.Sprintf("ctxb_fixture%02d", index)
		skill.Name = fmt.Sprintf("fixture-%d", index)
		skill.Files = nil
		for position, path := range []string{"SKILL.md", "references/input.txt", "templates/output.txt"} {
			body := []byte(fmt.Sprintf("fixture %d file %d\n", index, position))
			if position == 0 {
				body = []byte(fmt.Sprintf("---\nname: %s\ndescription: %s\n---\nUse the bundled files.\n", skill.Name, skill.Description))
			}
			digest := sha256.Sum256(body)
			ref := fmt.Sprintf("art_fixture%d%d", index, position)
			skill.Files = append(skill.Files, runtimecontract.RuntimeSkillFile{Path: path, ArtifactRef: ref, ArtifactRevision: 3,
				Digest: "sha256:" + hex.EncodeToString(digest[:]), SizeBytes: int64(len(body))})
			content[ref] = body
		}
		snapshot.Skills = append(snapshot.Skills, skill)
	}
	snapshot.Digest, _ = snapshot.ComputeDigest()
	return input, snapshot, content, now
}

// TestMaterializePreparesPathsAndBoundsConcurrentReads proves overlap, the two-reader limit and publication after all exact bytes have arrived.
// TestMaterializePreparesPathsAndBoundsConcurrentReads доказывает пересечение чтений, предел в два чтения и публикацию после получения всех точных байтов.
func TestMaterializePreparesPathsAndBoundsConcurrentReads(t *testing.T) {
	input, snapshot, bodies, now := multiSkillFixture()
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan string, len(bodies))
	release := make(chan struct{})
	var active atomic.Int32
	source := concurrentSkillSource(func(ctx context.Context, _ runtimecontract.RuntimeSkillBundle, pin runtimecontract.RuntimeSkillFile, writer io.Writer) error {
		if count := active.Add(1); count > 2 {
			t.Errorf("unexpected concurrent skill reads: %d", count)
		}
		defer active.Add(-1)
		started <- pin.ArtifactRef
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			_, err := writer.Write(bodies[pin.ArtifactRef])
			return err
		}
	})
	result := make(chan error, 1)
	go func() { result <- materializeAt(ctx, root, input, snapshot, source, now) }()
	fetched := make([]string, 0, len(bodies))
	for range 2 {
		select {
		case ref := <-started:
			fetched = append(fetched, ref)
		case err := <-result:
			t.Fatalf("materializer stopped before overlapping reads: %v", err)
		case <-ctx.Done():
			t.Fatal("skill reads did not overlap")
		}
	}
	for _, skill := range snapshot.Skills {
		for _, dir := range []string{"references", "templates"} {
			info, err := os.Stat(filepath.Join(root, "skills", skill.BundleRef, dir))
			if err != nil || info.Mode() != (os.ModeDir|os.ModeSetgid|0o750) {
				t.Fatal("skill directory was not prepared before reads")
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, "manifest.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("context was published before file transfers finished")
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	for len(started) != 0 {
		fetched = append(fetched, <-started)
	}
	seen := make(map[string]bool)
	for _, ref := range fetched {
		if seen[ref] || bodies[ref] == nil {
			t.Fatal("unexpected skill read")
		}
		seen[ref] = true
	}
	if len(seen) != len(bodies) || verifyAt(root, input, snapshot, now, false) != nil {
		t.Fatal("materialized tree differs from the exact pins")
	}
}

// TestMaterializeCancelsAndJoinsReadersBeforeCleanup verifies both peer failure and caller cancellation leave no manifest or partial tree.
// TestMaterializeCancelsAndJoinsReadersBeforeCleanup проверяет, что ошибка соседнего чтения и отмена вызывающим не оставляют манифеста или частичного дерева.
func TestMaterializeCancelsAndJoinsReadersBeforeCleanup(t *testing.T) {
	for _, cancelCaller := range []bool{false, true} {
		t.Run(fmt.Sprintf("caller cancellation=%t", cancelCaller), func(t *testing.T) {
			input, snapshot, bodies, now := multiSkillFixture()
			root := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			entered := make(chan string, len(bodies))
			failFirst := make(chan struct{})
			peerCanceled := make(chan struct{})
			peerRelease := make(chan struct{})
			releasePeer := sync.OnceFunc(func() { close(peerRelease) })
			defer releasePeer()
			first, peer := snapshot.Skills[0].Files[0], snapshot.Skills[0].Files[1]
			source := concurrentSkillSource(func(ctx context.Context, _ runtimecontract.RuntimeSkillBundle, pin runtimecontract.RuntimeSkillFile, writer io.Writer) error {
				entered <- pin.ArtifactRef
				if pin == first {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-failFirst:
						return io.ErrUnexpectedEOF
					}
				}
				if pin == peer {
					<-ctx.Done()
					close(peerCanceled)
					<-peerRelease
				}
				_, err := writer.Write(bodies[pin.ArtifactRef])
				return err
			})
			result := make(chan error, 1)
			go func() { result <- materializeAt(ctx, root, input, snapshot, source, now) }()
			deadline := time.After(5 * time.Second)
			for range 2 {
				select {
				case <-entered:
				case err := <-result:
					t.Fatalf("materializer stopped before overlapping reads: %v", err)
				case <-deadline:
					t.Fatal("expected two active skill reads")
				}
			}
			want := ErrContextFiles
			if cancelCaller {
				want = context.Canceled
				cancel()
			} else {
				close(failFirst)
			}
			select {
			case <-peerCanceled:
			case <-deadline:
				t.Fatal("peer read did not see cancellation")
			}
			select {
			case err := <-result:
				t.Fatalf("materializer returned before its peer stopped: %v", err)
			case <-time.After(25 * time.Millisecond):
			}
			if _, err := os.Stat(filepath.Join(root, "skills", snapshot.Skills[0].BundleRef, peer.Path)); err != nil {
				t.Fatal("tree was cleaned before the peer read completed")
			}
			releasePeer()
			select {
			case err := <-result:
				if !errors.Is(err, want) {
					t.Fatalf("unexpected materializer result: %v", err)
				}
			case <-deadline:
				t.Fatal("materializer did not join the peer")
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 || len(entered) != 0 {
				t.Fatal("failed materialization retained files or started another read")
			}
		})
	}
}

// fixture creates fresh synthetic input, one hashed skill, one retained memory record and a fixed clock with recomputed snapshot digest.
// No real scan or provider is run; scan/provenance fields are inert test metadata.
// fixture создаёт новые синтетические вход, один хешированный навык, одну сохраняемую запись памяти и фиксированное время с пересчитанным дайджестом снимка.
// Настоящее сканирование и провайдер не запускаются; поля сканирования и происхождения — неактивные тестовые метаданные.
func fixture() (runtimecontract.RunnerInput, runtimecontract.RuntimeContextSnapshot, *fakeSource, time.Time) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	input := runtimecontract.RunnerInput{OrganizationRef: "org_abcdefgh", ProjectRef: "proj_abcdefgh", AgentRef: "agt_abcdefgh",
		RuntimeRevisionRef: "rrev_abcdefgh", RuntimeRevisionDigest: strings.Repeat("a", 64), SessionRef: "ses_abcdefgh", TurnRef: "turn_abcdefgh", Attempt: 1}
	source := &fakeSource{body: []byte("---\nname: fixture\ndescription: Synthetic skill\n---\nRead references before acting.\n")}
	digest := sha256.Sum256(source.body)
	provenance := runtimecontract.RuntimeContextProvenance{ActorRef: "act_abcdefgh", SourceKind: "UI", Digest: strings.Repeat("b", 64), CreatedAt: now}
	snapshot := runtimecontract.RuntimeContextSnapshot{Schema: runtimecontract.RuntimeContextSchema, OrganizationRef: input.OrganizationRef, ProjectRef: input.ProjectRef, AgentRef: input.AgentRef,
		Skills: []runtimecontract.RuntimeSkillBundle{{BundleRef: "sklb_abcdefgh", RevisionRef: "sklv_abcdefgh", Revision: 1,
			Digest: strings.Repeat("c", 64), Name: "fixture", Description: "Synthetic skill", BindingRef: "ctxb_abcdefgh", BindingVersion: 1, Provenance: provenance,
			ScanEngine: "fixture", ScanDigest: strings.Repeat("d", 64), ScannedAt: now,
			Files: []runtimecontract.RuntimeSkillFile{{Path: "SKILL.md", ArtifactRef: "art_abcdefgh", ArtifactRevision: 3, Digest: "sha256:" + hex.EncodeToString(digest[:]), SizeBytes: int64(len(source.body))}}}},
		Memories: []runtimecontract.RuntimeMemoryRecord{{RecordRef: "memr_abcdefgh", RevisionRef: "memv_abcdefgh", Revision: 2,
			Digest: strings.Repeat("e", 64), Title: "Fixture memory", Summary: "Remember the synthetic constraint.", BindingRef: "ctxb_ijklmnop", BindingVersion: 1, Provenance: provenance, RetentionUntil: now.Add(time.Hour)}},
	}
	snapshot.Digest, _ = snapshot.ComputeDigest()
	return input, snapshot, source, now
}

// TestMaterializesExactSkillAndMemoryThenClearsRemovedContext checks exact local skill/memory materialization and fetch count, ordinary attempt separation and removal of context dropped by renewal.
// TestMaterializesExactSkillAndMemoryThenClearsRemovedContext проверяет точную локальную материализацию навыка и памяти, число загрузок, разделение обычных попыток и удаление контекста, исключённого при обновлении.
func TestMaterializesExactSkillAndMemoryThenClearsRemovedContext(t *testing.T) {
	input, snapshot, source, now := fixture()
	root := t.TempDir()
	if err := materializeAt(t.Context(), root, input, snapshot, source, now); err != nil {
		t.Fatal(err)
	}
	if err := verifyAt(root, input, snapshot, now, false); err != nil {
		t.Fatal(err)
	}
	if source.calls != 1 {
		t.Fatal("unexpected file fetch cardinality")
	}
	if raw, err := os.ReadFile(filepath.Join(root, "memory/memr_abcdefgh.md")); err != nil || !strings.Contains(string(raw), snapshot.Memories[0].Summary) {
		t.Fatal("typed memory was not materialized")
	}
	previous := input
	input.Attempt++
	input.TurnRef = "turn_ijklmnop"
	input.RuntimeRevisionRef = "rrev_ijklmnop"
	input.RuntimeRevisionDigest = strings.Repeat("f", 64)
	if verifyAt(root, input, snapshot, now, false) == nil {
		t.Fatal("previous attempt manifest was reused")
	}
	snapshot.Skills, snapshot.Memories = nil, nil
	snapshot.Digest, _ = snapshot.ComputeDigest()
	if err := materializeAt(t.Context(), root, input, snapshot, nil, now); err != nil {
		t.Fatal(err)
	}
	if verifyAt(root, previous, snapshot, now, false) == nil {
		t.Fatal("old attempt accepted renewed context")
	}
	for _, relative := range []string{"skills/sklb_abcdefgh/SKILL.md", "memory/memr_abcdefgh.md"} {
		if _, err := os.Lstat(filepath.Join(root, relative)); !os.IsNotExist(err) {
			t.Fatal("removed context survived renewal")
		}
	}
}

// TestWarmContextReusesOnlyIdenticalPins checks SYSTEM warm context survives a new turn/attempt with identical pins but rejects a changed memory snapshot.
// TestWarmContextReusesOnlyIdenticalPins проверяет сохранение прогретого контекста SYSTEM при новом ходе и попытке с одинаковыми привязками и отказ для изменённого снимка памяти.
func TestWarmContextReusesOnlyIdenticalPins(t *testing.T) {
	input, snapshot, source, now := fixture()
	input.AssistantScope = runtimecontract.AssistantScopeSystem
	input.Mode = runtimecontract.RunnerModeWarm
	root := t.TempDir()
	if err := materializeAt(t.Context(), root, input, snapshot, source, now); err != nil {
		t.Fatal(err)
	}
	input.Mode = runtimecontract.RunnerModeTurn
	input.Attempt++
	input.TurnRef = "turn_ijklmnop"
	input.RuntimeRevisionRef = "rrev_ijklmnop"
	input.RuntimeRevisionDigest = strings.Repeat("f", 64)
	if err := verifyAt(root, input, snapshot, now, false); err != nil {
		t.Fatal("identical warm context was not reusable")
	}
	snapshot.Memories = nil
	snapshot.Digest, _ = snapshot.ComputeDigest()
	if verifyAt(root, input, snapshot, now, false) == nil {
		t.Fatal("removed memory retained old warm tree")
	}
}

// TestProjectAssistantContextCannotReuseForeignAttemptPins checks PROJECT context rejects a manifest after turn/attempt changes, without inheriting SYSTEM-only reuse behavior.
// TestProjectAssistantContextCannotReuseForeignAttemptPins проверяет отказ проектного контекста для манифеста после изменения хода и попытки без наследования повторного использования, доступного только SYSTEM.
func TestProjectAssistantContextCannotReuseForeignAttemptPins(t *testing.T) {
	input, snapshot, source, now := fixture()
	input.AssistantScope = runtimecontract.AssistantScopeProject
	input.AssistantProfileRef = "asstprof_abcdefgh"
	input.Mode = runtimecontract.RunnerModeTurn
	root := t.TempDir()
	if err := materializeAt(t.Context(), root, input, snapshot, source, now); err != nil {
		t.Fatal(err)
	}
	input.Attempt++
	input.TurnRef = "turn_ijklmnop"
	if verifyAt(root, input, snapshot, now, false) == nil {
		t.Fatal("project assistant reused another attempt context authority")
	}
}

// TestContextValidationPrecedesFileFetch checks five digest/path/retention/project/binding mutations fail before the synthetic source is called.
// TestContextValidationPrecedesFileFetch проверяет отказ до обращения к синтетическому источнику для пяти изменений дайджеста, пути, срока хранения, проекта и привязки.
func TestContextValidationPrecedesFileFetch(t *testing.T) {
	for _, kind := range []string{"digest", "traversal", "retention", "foreign", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			input, snapshot, source, now := fixture()
			switch kind {
			case "digest":
				snapshot.Digest = strings.Repeat("f", 64)
			case "traversal":
				snapshot.Skills[0].Files[0].Path = "../escape"
			case "retention":
				snapshot.Memories[0].RetentionUntil = now
			case "foreign":
				snapshot.ProjectRef = "proj_foreign1"
			case "revoked":
				snapshot.Skills[0].BindingVersion = 0
			}
			if kind != "digest" {
				snapshot.Digest, _ = snapshot.ComputeDigest()
			}
			if materializeAt(t.Context(), t.TempDir(), input, snapshot, source, now) == nil || source.calls != 0 {
				t.Fatal("invalid context reached file callback")
			}
		})
	}
}

// TestContextRejectsCorruptUnsafeAndAdditionalFiles checks ten content/mode/link/layout/expiry/read-only mutations reject the local tree, including FIFO without blocking.
// The writable-mount case requests the actual read-only flag check against a disposable directory.
// TestContextRejectsCorruptUnsafeAndAdditionalFiles проверяет отказ для десяти изменений содержимого, режима, ссылок, структуры, срока и read-only, включая FIFO без блокировки.
// Случай writable-mount запрашивает настоящую проверку флага read-only для одноразового каталога.
func TestContextRejectsCorruptUnsafeAndAdditionalFiles(t *testing.T) {
	for _, kind := range []string{"content", "mode", "directory group inheritance", "symlink", "hardlink", "directory symlink", "extra file", "fifo", "expiry", "writable mount"} {
		t.Run(kind, func(t *testing.T) {
			input, snapshot, source, now := fixture()
			root := t.TempDir()
			if err := materializeAt(t.Context(), root, input, snapshot, source, now); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(root, "skills/sklb_abcdefgh/SKILL.md")
			foreign := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(foreign, source.body, 0o440); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "content":
				if err := os.Chmod(file, 0o640); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(strings.Repeat("x", len(source.body))), 0o440); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(file, 0o440); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(file, 0o640); err != nil {
					t.Fatal(err)
				}
			case "directory group inheritance":
				if err := os.Chmod(filepath.Dir(file), 0o750); err != nil {
					t.Fatal(err)
				}
			case "symlink", "hardlink", "fifo":
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
				var err error
				if kind == "symlink" {
					err = os.Symlink(foreign, file)
				} else if kind == "hardlink" {
					err = os.Link(foreign, file)
				} else {
					err = unix.Mkfifo(file, 0o440)
				}
				if err != nil {
					t.Fatal(err)
				}
			case "directory symlink":
				if err := os.RemoveAll(filepath.Dir(file)); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Dir(foreign), filepath.Dir(file)); err != nil {
					t.Fatal(err)
				}
			case "extra file":
				if err := os.WriteFile(filepath.Join(root, "unadvertised"), source.body, 0o440); err != nil {
					t.Fatal(err)
				}
			case "expiry":
				now = now.Add(time.Hour)
			}
			if verifyAt(root, input, snapshot, now, kind == "writable mount") == nil {
				t.Fatal("unsafe context passed verification")
			}
		})
	}
}

// TestPartialAndOverBudgetFetchNeverPublishManifest checks short, oversized, wrong-hash, failed-source and mismatched-frontmatter fetches leave no published manifest.
// TestPartialAndOverBudgetFetchNeverPublishManifest проверяет отсутствие опубликованного манифеста при короткой, слишком большой, неверно хешированной загрузке, отказе источника и несовпадении frontmatter.
func TestPartialAndOverBudgetFetchNeverPublishManifest(t *testing.T) {
	for _, kind := range []string{"short", "long", "wrong digest", "network", "manifest mismatch"} {
		t.Run(kind, func(t *testing.T) {
			input, snapshot, source, now := fixture()
			switch kind {
			case "short":
				source.body = source.body[:len(source.body)-1]
			case "long":
				source.body = append(source.body, 'x')
			case "wrong digest":
				source.body[0] = 'x'
			case "network":
				source.fail = true
			case "manifest mismatch":
				snapshot.Skills[0].Name = "different"
				snapshot.Digest, _ = snapshot.ComputeDigest()
			}
			root := t.TempDir()
			if materializeAt(t.Context(), root, input, snapshot, source, now) == nil {
				t.Fatal("invalid body accepted")
			}
			if _, err := os.Stat(filepath.Join(root, "manifest.json")); !os.IsNotExist(err) {
				t.Fatal("partial materialization published manifest")
			}
		})
	}
}

// TestMaterializerDoesNotFollowOldSymlinks checks clearing an old skills symlink preserves the foreign target's sentinel while rebuilding only the owned context tree.
// TestMaterializerDoesNotFollowOldSymlinks проверяет сохранение контрольного файла чужой цели при очистке прежней ссылки skills и перестроении только собственного дерева контекста.
func TestMaterializerDoesNotFollowOldSymlinks(t *testing.T) {
	input, snapshot, _, now := fixture()
	snapshot.Skills, snapshot.Memories = nil, nil
	snapshot.Digest, _ = snapshot.ComputeDigest()
	root, foreign := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(foreign, "sentinel"), []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	if err := materializeAt(t.Context(), root, input, snapshot, nil, now); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(foreign, "sentinel")); err != nil || string(raw) != "preserve" {
		t.Fatal("cleanup followed old symlink")
	}
}
