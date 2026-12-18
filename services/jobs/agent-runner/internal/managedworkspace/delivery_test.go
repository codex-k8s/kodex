package managedworkspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// deliveryFixture binds two synthetic originals to the tool fixture without opening a network connection.
// deliveryFixture связывает два синтетических оригинала с тестовыми инструментами без сетевых вызовов.
func deliveryFixture(t *testing.T) (*Handler, runtimecontract.SessionDeliveryIntent) {
	t.Helper()
	handler, _ := handlerFixture(t)
	handler.store.input.SessionRef = "ses_fixture"
	intent := runtimecontract.SessionDeliveryIntent{SessionRef: "ses_fixture", NativeID: "msg_" + strings.Repeat("a", 64), Mode: "QUEUE", NativeMode: "QUEUE",
		Attachments: []runtimecontract.SessionDeliveryAttachment{
			{Ref: "art_note1", Name: "заметка.md", MediaType: "text/markdown", Content: []byte("Синтетическое вложение\n")},
			{Ref: "art_xls01", Name: "лист.xls", MediaType: "application/vnd.ms-excel", Content: append([]byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}, make([]byte, 504)...)},
		}}
	for i := range intent.Attachments {
		file := &intent.Attachments[i]
		digest := sha256.Sum256(file.Content)
		file.SHA256 = hex.EncodeToString(digest[:])
		file.SizeBytes = int64(len(file.Content))
	}
	return handler, intent
}

// allowDelivery admits only the test session and one exact identity with MODEL authority.
// allowDelivery допускает только тестовую сессию и один точный идентификатор с правом MODEL.
func allowDelivery(_ context.Context, input runtimecontract.RunnerInput, check runtimecontract.SessionDeliveryAccessRequest) (bool, error) {
	return input.SessionRef == "ses_fixture" && check.Purpose == "MODEL" && len(check.NativeIDs) == 1 && check.NativeIDs[0] == "msg_"+strings.Repeat("a", 64), nil
}

// TestDeliveryWorkspaceOriginals verifies MCP reading, binary identity, read-only group
// access and replay without replacing the file or preparing an extra copy.
// TestDeliveryWorkspaceOriginals проверяет чтение MCP, точные двоичные данные, чтение
// группой и повтор без замены файла и создания новой копии.
func TestDeliveryWorkspaceOriginals(t *testing.T) {
	handler, intent := deliveryFixture(t)
	files, err := DeliveryManifest(intent)
	if err != nil {
		t.Fatal(err)
	}
	if reason, err := handler.PrepareSessionDelivery(t.Context(), intent, allowDelivery); reason != "" || err != nil {
		t.Fatal(reason, err)
	}
	for i, file := range files {
		path := filepath.Join(handler.store.root, file.Path)
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, intent.Attachments[i].Content) {
			t.Fatal("original changed", err)
		}
		before, err := os.Stat(path)
		if err != nil || before.Mode().Perm() != 0o640 {
			t.Fatal("unexpected file access", err)
		}
		intent.ReadbackOnly = true
		if reason, err := handler.PrepareSessionDelivery(t.Context(), intent, allowDelivery); reason != "" || err != nil {
			t.Fatal(reason, err)
		}
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(before, after) {
			t.Fatal("replay overwrote a file", err)
		}
	}
	args, err := json.Marshal(map[string]string{"path": files[0].Path})
	if err != nil {
		t.Fatal(err)
	}
	value, err := handler.call(t.Context(), "workspace-read-delivery", runtimecontract.WorkspaceToolRead, args)
	read, ok := value.(FileRead)
	if err != nil || !ok || read.SHA256 != files[0].SHA256 || read.Text != string(intent.Attachments[0].Content) {
		t.Fatal("tool could not read delivered file", err)
	}
}

// TestDeliveryWorkspaceGuards checks the whole batch before publication and refuses missing,
// revoked or uncertain rights, changed identities, limits and path confusion.
// TestDeliveryWorkspaceGuards проверяет всю партию до размещения и отказ при отзыве,
// неопределённости полномочий, подмене файла, превышении квот и недопустимых путях.
func TestDeliveryWorkspaceGuards(t *testing.T) {
	for _, scenario := range []string{"revoked", "unknown", "profile", "foreign session", "replaced bytes", "bad length", "bad digest", "duplicate ref", "duplicate name", "traversal", "control", "missing readback", "quota"} {
		t.Run(scenario, func(t *testing.T) {
			handler, intent := deliveryFixture(t)
			authorize := allowDelivery
			last := &intent.Attachments[1]
			switch scenario {
			case "revoked":
				authorize = func(context.Context, runtimecontract.RunnerInput, runtimecontract.SessionDeliveryAccessRequest) (bool, error) {
					return false, nil
				}
			case "unknown":
				authorize = func(context.Context, runtimecontract.RunnerInput, runtimecontract.SessionDeliveryAccessRequest) (bool, error) {
					return false, errors.New("unavailable")
				}
			case "profile":
				handler.store.input.Capabilities = nil
			case "foreign session":
				intent.SessionRef = "ses_other"
			case "replaced bytes":
				last.Content[0] ^= 1
			case "bad length":
				last.SizeBytes++
			case "bad digest":
				last.SHA256 = "invalid"
			case "duplicate ref":
				last.Ref = intent.Attachments[0].Ref
			case "duplicate name":
				last.Name = "ЗАМЕТКА.MD"
				last.MediaType = "text/markdown"
			case "traversal":
				last.Name = "../escape.xls"
			case "control":
				last.Name = "hidden\t.xls"
			case "missing readback":
				intent.ReadbackOnly = true
			case "quota":
				file, err := os.Create(filepath.Join(handler.store.root, "work", "used"))
				if err != nil {
					t.Fatal(err)
				}
				if file.Truncate(handler.store.input.WorkspacePolicy.MaximumWritableBytes) != nil || file.Close() != nil {
					t.Fatal("set quota fixture")
				}
			}
			reason, err := handler.PrepareSessionDelivery(t.Context(), intent, authorize)
			if scenario == "unknown" {
				if err == nil || reason != "" {
					t.Fatal("uncertainty was settled")
				}
			} else if err != nil || reason == "" || (reason == "ATTACHMENT_ACCESS_DENIED") != (scenario == "revoked") {
				t.Fatal(reason, err)
			}
			entries, err := os.ReadDir(filepath.Join(handler.store.root, "work"))
			if err != nil || len(entries) != 0 && (scenario != "quota" || len(entries) != 1 || entries[0].Name() != "used") {
				t.Fatal("partially released a denied batch", err)
			}
		})
	}
}

// TestDeliveryWorkspaceReplay rejects aliases and unexpected entries without modifying the
// existing target or following its links, including recovery under a replacement lease.
// TestDeliveryWorkspaceReplay отвергает ссылки и посторонние записи при повторе без изменения
// прежней цели и перехода по ссылкам, в том числе при восстановлении новой арендой.
func TestDeliveryWorkspaceReplay(t *testing.T) {
	for _, scenario := range []string{"file link", "directory link", "hard link", "edited", "extra", "missing"} {
		t.Run(scenario, func(t *testing.T) {
			handler, intent := deliveryFixture(t)
			handler.store.input.WorkMessagePump = true
			intent.ReadbackOnly = true
			foreign := filepath.Join(t.TempDir(), "foreign")
			if err := os.WriteFile(foreign, []byte("untouched"), 0o600); err != nil {
				t.Fatal(err)
			}
			directory := filepath.Join(handler.store.root, "work", deliveryDirectory(intent.NativeID))
			path := filepath.Join(directory, intent.Attachments[0].Name)
			if scenario == "directory link" {
				if err := os.Symlink(filepath.Dir(foreign), directory); err != nil {
					t.Fatal(err)
				}
			} else {
				if reason, err := handler.PrepareSessionDelivery(t.Context(), intent, allowDelivery); reason != "" || err != nil {
					t.Fatal(reason, err)
				}
				var err error
				switch scenario {
				case "file link", "missing":
					if err = os.Remove(path); err == nil && scenario == "file link" {
						err = os.Symlink(foreign, path)
					}
				case "hard link":
					err = os.Link(path, filepath.Join(filepath.Dir(foreign), "alias"))
				case "edited":
					err = os.WriteFile(path, bytes.Repeat([]byte("!"), len(intent.Attachments[0].Content)), 0o640)
				case "extra":
					err = os.WriteFile(filepath.Join(directory, "extra"), []byte("extra"), 0o640)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if reason, err := handler.PrepareSessionDelivery(t.Context(), intent, allowDelivery); reason != "ATTACHMENT_UNAVAILABLE" || err != nil {
				t.Fatal("unsafe replay", reason, err)
			}
			if data, err := os.ReadFile(foreign); err != nil || string(data) != "untouched" {
				t.Fatal("foreign file changed", err)
			}
		})
	}
}
