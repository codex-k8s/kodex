package modelmeasurementwire

import (
	"bytes"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// InputToProto copies diagnostic bytes into one bounded controller-to-owner command.
// InputToProto копирует диагностические байты в одну ограниченную команду контроллера к владельцу.
func InputToProto(value *runtimecontract.ModelInputChunk) *cp.ModelInputChunk {
	if value == nil {
		return nil
	}
	return &cp.ModelInputChunk{RequestRef: value.RequestRef, Phase: value.Phase, Kind: value.Kind,
		OccurredAtMs: value.OccurredAtMS, Status: value.Status, TotalBytes: value.TotalBytes, Sha256: value.SHA256,
		Index: value.Index, Count: value.Count, Content: bytes.Clone(value.Content)}
}

// InputFromProto retains the exact manifest and copies bytes for independent owner validation.
// InputFromProto сохраняет точный манифест и копирует байты для независимой проверки владельцем.
func InputFromProto(value *cp.ModelInputChunk) *runtimecontract.ModelInputChunk {
	if value == nil {
		return nil
	}
	return &runtimecontract.ModelInputChunk{RequestRef: value.RequestRef, Phase: value.Phase, Kind: value.Kind,
		OccurredAtMS: value.OccurredAtMs, Status: value.Status, TotalBytes: value.TotalBytes, SHA256: value.Sha256,
		Index: value.Index, Count: value.Count, Content: bytes.Clone(value.Content)}
}
