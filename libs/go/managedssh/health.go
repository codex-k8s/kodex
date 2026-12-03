package managedssh

import "time"

// HealthAdmission is the private finite owner-to-broker protocol; locators establish no authority independently of the original live claim.
// HealthAdmission является private finite owner-to-broker protocol; locators не устанавливают authority отдельно от original live claim.
type HealthAdmission struct {
	AttemptRef, SnapshotDigest string
	Identity                   IdentityLocator
	Mode                       TransportMode
	ExpiresAt                  time.Time
}

// HealthObservation contains a joined fixed-read authentication fact without command output, key material or resource permission.
// HealthObservation содержит joined fixed-read authentication fact без command output, key material либо resource permission.
type HealthObservation struct {
	ObservedSubjectDigest string
	QualifiedUntil        time.Time
	TargetDisplay         HealthTargetDisplay
}

// HealthTargetDisplay holds only the address and non-root account from an authenticated operator profile.
// HealthTargetDisplay хранит только адрес и непривилегированную учётную запись из подтверждённого профиля оператора.
type HealthTargetDisplay struct {
	Host  string
	Login string
}

// Valid validates the literal display values without consulting a network or credential.
// Valid проверяет буквальные значения для показа без доступа к сети или учётным данным.
func (display HealthTargetDisplay) Valid() bool {
	return qualificationAddress(display.Host) && qualificationUser(display.Login)
}

// HealthReceipt acknowledges the original owner test only; a discarded fact cannot become credential or resource authority.
// HealthReceipt подтверждает лишь original owner test; discarded fact не становится credential либо resource authority.
type HealthReceipt struct {
	TestRef, State string
	Applied        bool
}
