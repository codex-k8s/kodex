package entity

import (
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// ApplicationReleaseReceipt exposes verified release pins without protected bytes or worker grants.
// ApplicationReleaseReceipt открывает проверенные параметры выпуска без исходников и прав исполнителя.
type ApplicationReleaseReceipt struct {
	Ref, State, TargetRef, Repository, MergedSHA, TreeSHA string
	Version                                               int64
	SourceSHA256, RecipeSHA256, InputSHA256, Platform     string
	ManifestDigest, ProvenanceSHA256, SBOMSHA256          string
	VulnerabilitySHA256, SignatureSHA256, AdmissionSHA256 string
	AdmissionManifestDigest, PromotedReference            string
	PromotionReadbackSHA256, Code                         string
	TransferExpiresAt                                     time.Time
}

// ApplicationWork separates owner-selected paths from the immutable receipt and leased source.
// ApplicationWork отделяет назначенные владельцем пути от неизменяемой квитанции и арендованных исходников.
type ApplicationWork struct {
	Attempt                                 value.ApplicationAttempt
	Receipt                                 ApplicationReleaseReceipt
	StagingReference, DestinationRepository string
	BuilderImage, PolicySHA256              string
	PolicyRevision                          int64
	Source                                  []byte
}
