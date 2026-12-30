package value

import "time"

// ApplicationStage identifies the only worker allowed to hold an application lease.
// ApplicationStage определяет единственного исполнителя, которому разрешена аренда выпуска.
type ApplicationStage string

const (
	// ApplicationBuild confines source access and staging writes to the off-host builder.
	// ApplicationBuild ограничивает выдачу исходников и запись в staging отдельным сборщиком.
	ApplicationBuild ApplicationStage = "role-image-builder"
	// ApplicationAdmission verifies evidence without making the image available to targets.
	// ApplicationAdmission проверяет доказательства без выдачи образа целям.
	ApplicationAdmission ApplicationStage = "image-admission"
	// ApplicationPromotion may publish only an admitted manifest after a separate permission.
	// ApplicationPromotion может опубликовать только допущенный манифест после отдельного разрешения.
	ApplicationPromotion ApplicationStage = "image-promotion"
)

// ApplicationAttempt binds a single authenticated worker instance to immutable inputs and a lease.
// ApplicationAttempt связывает экземпляр проверенного исполнителя с неизменяемым входом и арендой.
type ApplicationAttempt struct {
	ReleaseRef, InputSHA256, Instance, LeaseRef, Fence string
	Version, Attempt, Generation                       int64
	ExpiresAt                                          time.Time
}

// ApplicationResult carries the closed terminal evidence from one phase, never the source bytes.
// ApplicationResult содержит доказательства итога одного этапа без исходных байтов.
type ApplicationResult struct {
	Key, Outcome, Code, ManifestDigest                string
	ProvenanceSHA256, SBOMSHA256, VulnerabilitySHA256 string
	PolicySHA256, SignatureIdentity, SignatureSHA256  string
	PolicyRevision                                    int64
	AdmissionSHA256, AdmissionManifestDigest          string
	SignedReceipt                                     []byte
	PromotedReference, PromotionReadbackSHA256        string
}
