package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"google.golang.org/protobuf/proto"
)

// sessionReadinessWireFixture adds synthetic storage-not-live readiness and a dead-letter snapshot
// task at its attempt limit to the shared run fixture.
// sessionReadinessWireFixture добавляет к общему тестовому выполнению синтетическую готовность
// storage not live и snapshot-задачу dead letter с исчерпанным пределом попыток.
func sessionReadinessWireFixture() *cp.Run {
	run := systemRunIdentityFixture()
	run.SessionRef = "ses_fixture01"
	run.SessionReadiness = &cp.RunSessionReadiness{SessionRef: "ses_fixture01", StorageState: cp.RunSessionStorageState_RUN_SESSION_STORAGE_STATE_ERROR, Reason: cp.RunSessionReadinessReason_RUN_SESSION_READINESS_REASON_STORAGE_NOT_LIVE,
		LatestArchiveTask: &cp.RunSessionArchiveTask{Ref: "sat_fixture01", Kind: cp.SessionArchiveTaskKind_SESSION_ARCHIVE_TASK_KIND_SNAPSHOT, State: cp.RunSessionArchiveTaskState_RUN_SESSION_ARCHIVE_TASK_STATE_DEAD_LETTER, Attempt: 5, MaximumAttempts: 5, SafeErrorCode: "SESSION_ARCHIVE_SOURCE_INVALID"}}
	return run
}

// TestRunSessionReadinessWireClosed checks canonical session/task enums and exact session/attempt
// projection, accepting a READY archive task with attempt zero.
// TestRunSessionReadinessWireClosed проверяет канонические enum сессии и задачи и точную проекцию
// сессии и попытки, допуская архивную задачу READY с нулевой попыткой.
func TestRunSessionReadinessWireClosed(t *testing.T) {
	t.Parallel()
	value, err := messageMap(&cp.GetRunResponse{Run: sessionReadinessWireFixture()})
	if err != nil {
		t.Fatal(err)
	}
	run := value["run"].(map[string]any)
	read := run["sessionReadiness"].(map[string]any)
	task := read["latestArchiveTask"].(map[string]any)
	if read["sessionRef"] != "ses_fixture01" || read["storageState"] != "ERROR" || read["reason"] != "STORAGE_NOT_LIVE" || task["state"] != "DEAD_LETTER" || task["kind"] != "SNAPSHOT" || task["attempt"] != float64(5) {
		t.Fatal("session proof not preserved")
	}
	// Нулевая attempt штатной READY-задачи присутствует явно, а не теряется в proto JSON.
	runFixture := sessionReadinessWireFixture()
	runFixture.SessionReadiness.LatestArchiveTask.Attempt = 0
	runFixture.SessionReadiness.LatestArchiveTask.State = cp.RunSessionArchiveTaskState_RUN_SESSION_ARCHIVE_TASK_STATE_READY
	if _, err := messageMap(&cp.GetRunResponse{Run: runFixture}); err != nil {
		t.Fatal(err)
	}
	runFixture.SessionReadiness.LatestArchiveTask = nil
	runFixture.SessionReadiness.StorageState = cp.RunSessionStorageState_RUN_SESSION_STORAGE_STATE_LIVE
	runFixture.SessionReadiness.Reason = cp.RunSessionReadinessReason_RUN_SESSION_READINESS_REASON_DEFAULT_ROLE_IMAGE_STALE
	value, err = messageMap(&cp.GetRunResponse{Run: runFixture})
	if err != nil {
		t.Fatal(err)
	}
	read = value["run"].(map[string]any)["sessionReadiness"].(map[string]any)
	if read["sessionRef"] != runFixture.SessionRef || read["reason"] != "DEFAULT_ROLE_IMAGE_STALE" {
		t.Fatal("run diagnostic lost its session binding")
	}
	runFixture.SessionReadiness.Reason = cp.RunSessionReadinessReason_RUN_SESSION_READINESS_REASON_ROLE_RUNTIME_CONTRACT_STALE
	value, err = messageMap(&cp.GetRunResponse{Run: runFixture})
	if err != nil {
		t.Fatal(err)
	}
	read = value["run"].(map[string]any)["sessionReadiness"].(map[string]any)
	if read["sessionRef"] != runFixture.SessionRef || read["reason"] != "ROLE_RUNTIME_CONTRACT_STALE" {
		t.Fatal("custom image diagnostic lost its session binding")
	}
	// Отказ снимка рабочей области сохраняет LIVE для истории, даже когда последний
	// общий таск архива отсутствует в проекции.
	runFixture.SessionReadiness.Reason = cp.RunSessionReadinessReason_RUN_SESSION_READINESS_REASON_WORKSPACE_SNAPSHOT_FAILED
	value, err = messageMap(&cp.GetRunResponse{Run: runFixture})
	if err != nil {
		t.Fatal(err)
	}
	read = value["run"].(map[string]any)["sessionReadiness"].(map[string]any)
	if read["storageState"] != "LIVE" || read["reason"] != workspaceSnapshotFailedReason {
		t.Fatal("workspace snapshot failure incorrectly changed native storage readiness")
	}
	for reason, want := range map[cp.RunSessionReadinessReason]string{
		cp.RunSessionReadinessReason_RUN_SESSION_READINESS_REASON_WORKSPACE_WRITER_UNCONFIRMED: "WORKSPACE_WRITER_UNCONFIRMED",
		cp.RunSessionReadinessReason_RUN_SESSION_READINESS_REASON_SESSION_EFFECT_PENDING:       "SESSION_EFFECT_PENDING",
	} {
		runFixture.SessionReadiness.Reason = reason
		value, err = messageMap(&cp.GetRunResponse{Run: runFixture})
		if err != nil {
			t.Fatal(err)
		}
		read = value["run"].(map[string]any)["sessionReadiness"].(map[string]any)
		if read["storageState"] != "LIVE" || read["reason"] != want || read["sessionRef"] != runFixture.SessionRef {
			t.Fatal("recovery blocker lost its storage or session binding")
		}
	}
}

// TestRunSessionReadinessWireRejectsUnknownAndLeak checks foreign sessions, unknown states,
// contradictory readiness, unsupported task kinds, attempt overflow and private error codes are
// rejected without disclosure.
// TestRunSessionReadinessWireRejectsUnknownAndLeak проверяет отказ чужим сессиям, неизвестным
// состояниям, противоречивой готовности, неподдерживаемым видам задач, переполнению попыток и
// внутренним кодам ошибки без раскрытия.
func TestRunSessionReadinessWireRejectsUnknownAndLeak(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*cp.Run){
		"foreign session":     func(r *cp.Run) { r.SessionReadiness.SessionRef = "ses_foreign01" },
		"unknown storage":     func(r *cp.Run) { r.SessionReadiness.StorageState = cp.RunSessionStorageState(999) },
		"unspecified storage": func(r *cp.Run) { r.SessionReadiness.StorageState = 0 },
		"unspecified reason":  func(r *cp.Run) { r.SessionReadiness.Reason = 0 },
		"false readiness": func(r *cp.Run) {
			r.SessionReadiness.Reason = cp.RunSessionReadinessReason_RUN_SESSION_READINESS_REASON_NO_SESSION_BLOCKER
		},
		"stale image masks storage": func(r *cp.Run) {
			r.SessionReadiness.Reason = cp.RunSessionReadinessReason_RUN_SESSION_READINESS_REASON_DEFAULT_ROLE_IMAGE_STALE
		},
		"workspace failure masks unavailable native history": func(r *cp.Run) {
			r.SessionReadiness.Reason = cp.RunSessionReadinessReason_RUN_SESSION_READINESS_REASON_WORKSPACE_SNAPSHOT_FAILED
		},
		"unknown state": func(r *cp.Run) { r.SessionReadiness.LatestArchiveTask.State = 999 },
		"cleanup mistaken for storage task": func(r *cp.Run) {
			r.SessionReadiness.LatestArchiveTask.Kind = cp.SessionArchiveTaskKind_SESSION_ARCHIVE_TASK_KIND_DELETE_OBJECT
		},
		"bounds": func(r *cp.Run) { r.SessionReadiness.LatestArchiveTask.Attempt = 6 },
		"private error": func(r *cp.Run) {
			r.SessionReadiness.LatestArchiveTask.SafeErrorCode = "private sentinel password=secret"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := proto.Clone(sessionReadinessWireFixture()).(*cp.Run)
			mutate(r)
			value, err := messageMap(&cp.GetRunResponse{Run: r})
			if err == nil {
				t.Fatal("invalid session proof accepted")
			}
			raw, _ := json.Marshal(value)
			if strings.Contains(err.Error(), "private sentinel") || strings.Contains(string(raw), "password") {
				t.Fatal("private diagnostic leaked")
			}
		})
	}
}

// TestRunSessionReadinessPurgedRemainsBlocked checks that purged session storage retains its
// storage-not-live reason instead of being projected as ready.
// TestRunSessionReadinessPurgedRemainsBlocked проверяет сохранение причины storage not live для
// удалённого хранения сессии без подмены готовностью.
func TestRunSessionReadinessPurgedRemainsBlocked(t *testing.T) {
	t.Parallel()
	run := sessionReadinessWireFixture()
	run.SessionReadiness.StorageState = cp.RunSessionStorageState_RUN_SESSION_STORAGE_STATE_PURGED
	value, err := messageMap(&cp.GetRunResponse{Run: run})
	if err != nil {
		t.Fatal(err)
	}
	read := value["run"].(map[string]any)["sessionReadiness"].(map[string]any)
	if read["storageState"] != "PURGED" || read["reason"] != "STORAGE_NOT_LIVE" {
		t.Fatal("purged session incorrectly reported as ready")
	}
}

// TestRunSessionReadinessEnumsPinned pins enum cardinalities and checks unknown diagnostic fields
// are rejected without returning their private values.
// TestRunSessionReadinessEnumsPinned фиксирует мощности enum и проверяет отказ неизвестным
// диагностическим полям без возврата их внутренних значений.
func TestRunSessionReadinessEnumsPinned(t *testing.T) {
	t.Parallel()
	for _, item := range []struct {
		count  int
		actual int
	}{
		{12, cp.RunSessionStorageState(0).Descriptor().Values().Len()},
		{11, cp.RunSessionReadinessReason(0).Descriptor().Values().Len()},
		{6, cp.RunSessionArchiveTaskState(0).Descriptor().Values().Len()},
		{5, cp.SessionArchiveTaskKind(0).Descriptor().Values().Len()},
	} {
		if item.count != item.actual {
			t.Fatal("session diagnostic enum cardinality changed")
		}
	}
	read := map[string]any{"sessionRef": "ses_fixture01", "storageState": "LIVE", "reason": "NO_SESSION_BLOCKER", "privatePayload": "private sentinel"}
	if err := validateRunSessionReadinessShape(read, (&cp.RunSessionReadiness{}).ProtoReflect().Descriptor()); err == nil || strings.Contains(err.Error(), "sentinel") {
		t.Fatal("unknown private diagnostic field accepted or leaked")
	}
}

// TestRunSessionReadinessLocalizationKeepsClosedWire checks ordinary run error localization while
// preserving the archive task code-only shape and avoiding undeclared error-message fields.
// TestRunSessionReadinessLocalizationKeepsClosedWire проверяет локализацию обычной ошибки
// выполнения с сохранением формы архивной задачи только с кодом и без незаявленного поля текста
// ошибки.
func TestRunSessionReadinessLocalizationKeepsClosedWire(t *testing.T) {
	t.Parallel()
	fixture := sessionReadinessWireFixture()
	fixture.SafeErrorCode = "PROVIDER_RESPONSE_INVALID"
	value, err := messageMap(&cp.GetRunResponse{Run: fixture})
	if err != nil {
		t.Fatal(err)
	}
	LocalizeSafeErrors(value, func(string) string { return "Безопасное сообщение об ошибке" })
	run := value["run"].(map[string]any)
	read := run["sessionReadiness"].(map[string]any)
	task := read["latestArchiveTask"].(map[string]any)
	if len(task) != 6 || task["safeErrorCode"] != "SESSION_ARCHIVE_SOURCE_INVALID" {
		t.Fatal("code-only archive task shape changed during localization")
	}
	if _, present := task["safeErrorMessage"]; present {
		t.Fatal("undeclared archive task error message injected")
	}
	if err := validateRunSessionReadinessShape(task, (&cp.RunSessionArchiveTask{}).ProtoReflect().Descriptor()); err != nil {
		t.Fatal(err)
	}
	if run["safeErrorMessage"] != "Безопасное сообщение об ошибке" {
		t.Fatal("ordinary Run error localization suppressed")
	}
}

// TestInitializingSessionReadbackPreservesBlocker exercises the public HTTP projection before
// the first checkpoint, including terminal runs, without manufacturing storage readiness.
// TestInitializingSessionReadbackPreservesBlocker проверяет HTTP-проекцию до первого checkpoint,
// включая terminal run, без выдуманной готовности хранилища.
func TestInitializingSessionReadbackPreservesBlocker(t *testing.T) {
	t.Parallel()
	for _, state := range []cp.RunState{cp.RunState_RUN_STATE_RUNNING, cp.RunState_RUN_STATE_FAILED, cp.RunState_RUN_STATE_CANCELLED} {
		run := sessionReadinessWireFixture()
		run.State = state
		run.SessionReadiness.StorageState = cp.RunSessionStorageState_RUN_SESSION_STORAGE_STATE_INITIALIZING
		run.SessionReadiness.LatestArchiveTask = nil
		writer := httptest.NewRecorder()
		writeMessage(writer, http.StatusOK, &cp.GetRunResponse{Run: run}, "run", "")
		if writer.Code != http.StatusOK {
			t.Fatalf("initializing read failed: %d", writer.Code)
		}
		var body struct {
			SessionReadiness struct {
				StorageState string
				Reason       string
			}
		}
		if err := json.Unmarshal(writer.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.SessionReadiness.StorageState != "INITIALIZING" || body.SessionReadiness.Reason != "STORAGE_NOT_LIVE" {
			t.Fatal("initializing blocker lost")
		}
		run.SessionReadiness.Reason = cp.RunSessionReadinessReason_RUN_SESSION_READINESS_REASON_NO_SESSION_BLOCKER
		if _, err := messageMap(&cp.GetRunResponse{Run: run}); err == nil {
			t.Fatal("unconfirmed native session accepted as ready")
		}
	}
}
