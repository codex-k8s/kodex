package platform

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// TestAutomationFileSelection rejects ambiguous folders, missing mandatory files, expired links and unrelated receivers.
// TestAutomationFileSelection исключает неоднозначность папок, пропуск обязательных файлов, просроченные ссылки и чужих получателей.
func TestAutomationFileSelection(t *testing.T) {
	pin := automationPin{Path: "reports/year/report.md", Origin: "https://hooks.example.test", Link: "automation_file", Expires: time.Now().Add(time.Hour).Unix()}
	items := []automationSelection{{pin: pin}}
	folder := automation.File{Path: "reports", Mode: "LINK", Required: true}
	exact := automation.File{Path: pin.Path, Mode: "INLINE"}
	if _, err := selectAutomationModes([]automation.File{folder, exact}, items); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("overlapping folder")
	}
	similar := automation.File{Path: "report", Mode: "LINK", Required: true}
	if _, err := selectAutomationModes([]automation.File{similar}, items); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("sibling path")
	}
	similar.Required = false
	if modes, err := selectAutomationModes([]automation.File{similar, folder}, items); err != nil || len(modes) != 1 || modes[0] != "LINK" {
		t.Fatal("optional selection")
	}
	target := automation.Target{Kind: "WEBHOOK", Key: "branch", Files: []automation.File{folder}, ConnectionRef: "receiver", ConnectionVersion: 1}
	scope := automationDeliveryScope{receiver: "receiver", receiverVersion: 1, branch: "branch", pins: []automationPin{pin}, rule: automation.Definition{Targets: []automation.Target{target}}}
	req := value.AutomationFileRequest{FileRef: pin.Link, Signature: value.AutomationSignature{Origin: pin.Origin}}
	if _, err := scope.file(req); err != nil {
		t.Fatal("valid selection", err)
	}
	for _, change := range []func(*automationDeliveryScope){
		func(s *automationDeliveryScope) { s.branch = "else" },
		func(s *automationDeliveryScope) { s.receiver = "other" },
		func(s *automationDeliveryScope) { s.receiverVersion++ },
		func(s *automationDeliveryScope) { s.pins[0].Expires = time.Now().Unix() },
		func(s *automationDeliveryScope) { s.pins[0].Path = "reports-old/a.md" },
		func(s *automationDeliveryScope) { s.pins[0].Origin = "https://other.example.test" },
		func(s *automationDeliveryScope) { s.pins[0].Purpose = "RUN_INPUT" },
		func(s *automationDeliveryScope) { s.rule.Targets[0].Files = []automation.File{exact} },
	} {
		changed := scope
		changed.pins = []automationPin{pin}
		changed.rule.Targets = []automation.Target{target}
		change(&changed)
		if _, err := changed.file(req); !errors.Is(err, errs.ErrForbidden) {
			t.Fatal("invalid selection accepted")
		}
	}
}

// TestAutomationFileParts pins the older version, rejects overflow and drops the entire range if either part is corrupt.
// TestAutomationFileParts закрепляет прежнюю версию, исключает переполнение и отвергает весь диапазон при повреждении любой части.
func TestAutomationFileParts(t *testing.T) {
	store := objectstoragetest.NewVersioned()
	r := &Repository{objects: store}
	const size = value.AutomationPartLimit
	original := append(bytes.Repeat([]byte("A"), size), []byte("tail")...)
	put := func(data []byte) objectstorage.Receipt {
		t.Helper()
		digest := sha256.Sum256(data)
		obj, err := store.Put(t.Context(), objectstorage.PutInput{Key: "fixture/automation", MediaType: "application/octet-stream", Digest: "sha256:" + hex.EncodeToString(digest[:]), SizeBytes: int64(len(data)), Body: bytes.NewReader(data)})
		if err != nil {
			t.Fatal(err)
		}
		return obj
	}
	obj := put(original)
	put([]byte("new"))
	content, parts, err := r.prepareAutomationContent(t.Context(), obj, false)
	if err != nil || content != nil || len(parts) != 2 {
		t.Fatal("link preparation", err)
	}
	pin := automationPin{Parts: parts}
	data, err := r.readAutomationContent(t.Context(), obj, pin, size-1, size)
	if err != nil || !bytes.Equal(data, []byte("Atail")) {
		t.Fatal("unaligned range", err)
	}
	for _, c := range []struct {
		offset int64
		limit  int32
		hashes []string
	}{
		{-1, 1, parts}, {1<<63 - 1, 2, parts}, {0, 0, parts}, {0, size + 1, parts}, {0, 1, parts[:1]},
		{size - 1, 2, []string{parts[0], parts[0]}}, {size - 1, 2, []string{parts[1], parts[1]}},
	} {
		if b, e := r.readAutomationContent(t.Context(), obj, automationPin{Parts: c.hashes}, c.offset, c.limit); e == nil || len(b) != 0 {
			t.Fatal("invalid range returned bytes")
		}
	}
	obj.ETag = "wrong"
	if content, parts, e := r.prepareAutomationContent(t.Context(), obj, true); e == nil || content != nil || len(parts) != 0 {
		t.Fatal("metadata mismatch")
	}
	obj.SizeBytes = 3<<19 + 1
	if _, _, e := r.prepareAutomationContent(t.Context(), obj, true); !errors.Is(e, errs.ErrInvalid) {
		t.Fatal("inline overflow")
	}
}
