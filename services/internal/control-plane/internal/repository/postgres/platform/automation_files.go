package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"path"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
	"github.com/jackc/pgx/v5"
)

// automationFileResults resolves only terminal outputs with exact visibility and effective scan receipts.
// automationFileResults разрешает только итоговые файлы с проверкой видимости и действующих результатов сканирования.
//
//go:embed sql/automation_files__results.sql
var automationFileResults string

// automationPin stores no body, grant or object address. Every use requires a new owner lookup.
// automationPin не хранит содержимое, разрешение или адрес объекта. Каждое обращение требует новой проверки владельца.
type automationPin struct {
	Path        string   `json:"path"`
	Ref         string   `json:"ref"`
	Revision    int64    `json:"revision"`
	RevisionRef string   `json:"revisionRef"`
	ObjectHash  string   `json:"objectHash"`
	Purpose     string   `json:"purpose,omitempty"`
	Link        string   `json:"link,omitempty"`
	Origin      string   `json:"origin,omitempty"`
	Expires     int64    `json:"expires,omitempty"`
	Parts       []string `json:"parts,omitempty"`
}

// automationSelection exists only in the owner transaction and keeps storage locators private.
// automationSelection существует только в транзакции владельца и не выдаёт адреса хранилища.
type automationSelection struct {
	pin    automationPin
	item   attachmentSetItem
	object objectstorage.Receipt
}

// automationOutput is the closed public projection for one file, with mutually exclusive link and inline content.
// automationOutput задаёт публичные сведения о файле с взаимоисключающими ссылкой и вложенным содержимым.
type automationOutput struct {
	Path      string  `json:"path"`
	Revision  int64   `json:"revision"`
	Size      int64   `json:"size"`
	SHA256    string  `json:"sha256"`
	MediaType string  `json:"mediaType"`
	Mode      string  `json:"mode"`
	Content   *string `json:"contentBase64,omitempty"`
	URL       string  `json:"url,omitempty"`
	ExpiresAt string  `json:"expiresAt,omitempty"`
}

// readAutomationSelections enforces the project, run, unambiguous relative paths and aggregate attachment limit.
// readAutomationSelections проверяет проект, запуск, однозначность относительных путей и общий размер вложений.
func readAutomationSelections(ctx context.Context, tx pgx.Tx, s scope, project, run string, selectors []byte, bind bool) ([]automationSelection, error) {
	if project == "" || run == "" || s.authorityProjectID == "" {
		return nil, errs.ErrInvalid
	}
	steps, err := automationStepFiles(ctx, tx, s, run)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, automationFileResults, pgx.StrictNamedArgs{"step_files": asJSON(steps), "organization_id": s.organizationID, "actor_id": s.actorID, "project_id": s.authorityProjectID, "project_ref": project, "run_ref": run, "selectors": selectors, "bind": bind})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	var items []automationSelection
	var total int64
	for rows.Next() {
		var selected automationSelection
		var allowed bool
		item, pin, obj := &selected.item, &selected.pin, &selected.object
		if rows.Scan(&item.ArtifactID, &item.Ref, &item.Revision, &item.Version, &item.FileName, &item.MediaType, &item.SizeBytes, &item.Digest, &item.Source, &pin.Path, &pin.RevisionRef, &obj.Key, &obj.VersionID, &obj.ETag, &allowed) != nil {
			return nil, errs.ErrUnavailable
		}
		if !allowed {
			return nil, errs.ErrForbidden
		}
		if len(items) >= 200 || item.SizeBytes < 0 || total > maximumAttachmentSetBytes-item.SizeBytes || !objectstorage.ValidDigest(item.Digest) ||
			!objectstorage.ValidKey(obj.Key) || obj.VersionID == "" || obj.VersionID == "null" || obj.ETag == "" ||
			path.Clean(pin.Path) != pin.Path || path.IsAbs(pin.Path) || pin.Path == "." || pin.Path == ".." || strings.HasPrefix(pin.Path, "../") || strings.ContainsAny(pin.Path, "\\\x00\r\n") ||
			len(items) > 0 && items[len(items)-1].pin.Path == pin.Path {
			return nil, errs.ErrConflict
		}
		total += item.SizeBytes
		obj.SizeBytes, obj.Digest = item.SizeBytes, item.Digest
		pin.Ref, pin.Revision = item.Ref, item.Revision
		hash := sha256.Sum256(asJSON(obj))
		pin.ObjectHash = hex.EncodeToString(hash[:])
		item.Scope, item.Position = runtimecontract.AttachmentScopeInput, int64(len(items)+1)
		items = append(items, selected)
	}
	if rows.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	return items, nil
}

// selectAutomationModes expands a folder only at segment boundaries and rejects overlapping rules or missing required files.
// selectAutomationModes раскрывает папку по границам сегментов и отклоняет пересечения и отсутствие обязательных файлов.
func selectAutomationModes(files []automation.File, items []automationSelection) ([]string, error) {
	modes := make([]string, len(items))
	for _, f := range files {
		found := false
		for i, v := range items {
			if v.pin.Path == f.Path || strings.HasPrefix(v.pin.Path, f.Path+"/") {
				if modes[i] != "" || f.Mode != "LINK" && f.Mode != "INLINE" {
					return nil, errs.ErrInvalid
				}
				modes[i] = f.Mode
				found = true
			}
		}
		if !found && f.Required {
			return nil, errs.ErrNotFound
		}
	}
	return modes, nil
}

// prepareAutomationFiles pins a terminal publication. Local runs receive a sealed set later, external bodies contain only selected fields.
// prepareAutomationFiles закрепляет итоговые результаты. Местный запуск получит набор позже, внешнее тело содержит только выбранные поля.
func (r *Repository) prepareAutomationFiles(ctx context.Context, tx pgx.Tx, s scope, projectRef, sourceRunRef, deliveryID string, t automation.Target, input []byte) (body, files []byte, err error) {
	files = []byte("[]")
	if len(t.Files) == 0 {
		return input, files, nil
	}
	purpose := ""
	switch t.Kind {
	case "WORKFLOW":
		purpose = "WORKFLOW_INPUT"
	case "AGENT":
		purpose = "RUN_INPUT"
	case "WEBHOOK":
		if deliveryID == "" {
			return nil, files, errs.ErrInvalid
		}
	default:
		return nil, files, errs.ErrInvalid
	}
	items, err := readAutomationSelections(ctx, tx, s, projectRef, sourceRunRef, asJSON(t.Files), purpose != "")
	if err != nil {
		return nil, files, err
	}
	modes, err := selectAutomationModes(t.Files, items)
	if err != nil {
		return nil, files, err
	}
	pins := make([]automationPin, 0, len(items))
	outputs := make([]automationOutput, 0, len(items))
	var created time.Time
	if purpose == "" && tx.QueryRow(ctx, queryCatalogSnapshotTime).Scan(&created) != nil {
		return nil, files, errs.ErrUnavailable
	}
	expires := created.UTC().Add(24 * time.Hour).Truncate(time.Second)
	var inline int64
	for i, selected := range items {
		pin, item := selected.pin, selected.item
		pin.Purpose = purpose
		if purpose == "" {
			export := automationOutput{Path: pin.Path, Revision: pin.Revision, Size: item.SizeBytes, SHA256: strings.TrimPrefix(item.Digest, "sha256:"), MediaType: item.MediaType, Mode: modes[i]}
			switch export.Mode {
			case "LINK":
				if integrationpackage.ValidateTelegramPublicOrigin(r.interactionPublicOrigin) != nil {
					return nil, files, errs.ErrConflict
				}
				pin.Link, err = newRef("alf")
				if err != nil {
					return nil, files, errs.ErrUnavailable
				}
				pin.Expires, pin.Origin = expires.Unix(), r.interactionPublicOrigin
				export.URL = pin.Origin + "/api/v1/hooks/files/" + deliveryID + "/" + pin.Link
				export.ExpiresAt = expires.Format(time.RFC3339)
			case "INLINE":
				inline += item.SizeBytes
				if inline > 3<<19 {
					return nil, files, errs.ErrInvalid
				}
			default:
				return nil, files, errs.ErrInvalid
			}
			export.Content, pin.Parts, err = r.prepareAutomationContent(ctx, selected.object, export.Mode == "INLINE")
			if err != nil {
				return nil, files, err
			}
			outputs = append(outputs, export)
		}
		pins = append(pins, pin)
	}
	// Компенсируем пробелы, добавляемые PostgreSQL при преобразовании jsonb в текст.
	encoded := asJSON(pins)
	if len(encoded) > 240<<10 {
		return nil, files, errs.ErrInvalid
	}
	if purpose != "" {
		return input, encoded, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) != nil || fields == nil || fields["files"] != nil {
		return nil, files, errs.ErrInvalid
	}
	fields["files"] = asJSON(outputs)
	body = asJSON(fields)
	if len(body) > 2<<20 {
		return nil, files, errs.ErrInvalid
	}
	return body, encoded, nil
}

// pinnedAutomationFiles rechecks every immutable revision, object identity and permission at execution time.
// pinnedAutomationFiles повторно проверяет ревизии, объекты и полномочия при исполнении.
func (r *Repository) pinnedAutomationFiles(ctx context.Context, tx pgx.Tx, s scope, project, run string, pins []automationPin, bind bool) ([]attachmentSetItem, error) {
	if len(pins) == 0 {
		return nil, nil
	}
	selected, err := readAutomationSelections(ctx, tx, s, project, run, asJSON(pins), bind)
	if err != nil {
		return nil, err
	}
	if len(selected) != len(pins) {
		return nil, errs.ErrNotFound
	}
	items := make([]attachmentSetItem, len(pins))
	for i, pin := range pins {
		v := selected[i]
		if !pin.matches(v.pin) || bind != (pin.Purpose != "") || bind && pin.Purpose != pins[0].Purpose || pin.Link != "" && (pin.Expires <= time.Now().Unix() || pin.Origin != r.interactionPublicOrigin) {
			return nil, errs.ErrConflict
		}
		if r.objects == nil {
			return nil, errs.ErrUnavailable
		}
		actual, err := r.objects.Head(ctx, v.object.Key, v.object.VersionID)
		if err != nil {
			return nil, mapObjectStorageError(err)
		}
		if actual != v.object {
			return nil, errs.ErrConflict
		}
		items[i] = v.item
	}
	return items, nil
}

// matches compares exact publication and immutable object identity, independent of the current aggregate version.
// matches сверяет точную публикацию и объект независимо от текущей версии агрегата.
func (p automationPin) matches(v automationPin) bool {
	return p.Path == v.Path && p.Ref == v.Ref && p.Revision == v.Revision && p.RevisionRef == v.RevisionRef && p.ObjectHash == v.ObjectHash
}

// checkAutomationFiles refreshes all delivery permissions before the owner can issue a send permit.
// checkAutomationFiles перепроверяет все права доставки до выдачи разрешения на отправку.
func (r *Repository) checkAutomationFiles(ctx context.Context, tx pgx.Tx, s scope, projectRef, sourceRunRef string, files []byte) error {
	var pins []automationPin
	if json.Unmarshal(files, &pins) != nil || pins == nil {
		return errs.ErrInvalid
	}
	_, err := r.pinnedAutomationFiles(ctx, tx, s, projectRef, sourceRunRef, pins, false)
	return err
}

// automationAttachmentSet creates one immutable set inside the target launch transaction after renewed eligibility checks.
// automationAttachmentSet создаёт один неизменяемый набор в транзакции запуска цели после повторной проверки доступа.
func (r *Repository) automationAttachmentSet(ctx context.Context, tx pgx.Tx, s scope, projectRef, sourceRunRef string, files []byte) (string, error) {
	var pins []automationPin
	if json.Unmarshal(files, &pins) != nil || pins == nil {
		return "", errs.ErrInvalid
	}
	if len(pins) == 0 {
		return "", nil
	}
	purpose := pins[0].Purpose
	if purpose != "WORKFLOW_INPUT" && purpose != "RUN_INPUT" {
		return "", errs.ErrInvalid
	}
	items, err := r.pinnedAutomationFiles(ctx, tx, s, projectRef, sourceRunRef, pins, true)
	if err != nil {
		return "", err
	}
	total, err := attachmentItemsTotal(items)
	if err != nil {
		return "", err
	}
	inputs := make([]runtimecontract.RunnerInputArtifact, len(items))
	for i, v := range items {
		inputs[i] = v.RunnerInputArtifact
	}
	ref, err := newRef("aset")
	if err != nil {
		return "", errs.ErrUnavailable
	}
	family, err := newRef("asetf")
	if err != nil {
		return "", errs.ErrUnavailable
	}
	manifest, err := runtimecontract.BuildAttachmentManifest(ref, purpose, inputs)
	if err != nil {
		return "", errs.ErrInvalid
	}
	_, err = r.insertAttachmentSetRevisionWithRef(ctx, tx, s, s.authorityProjectID, projectRef, ref, family, 1, "FINALIZED", purpose, "RUNTIME", items, total, &manifest, nil)
	if err != nil {
		return "", err
	}
	return ref, nil
}
