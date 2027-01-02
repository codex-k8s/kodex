package platform

import (
	"net/netip"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/mailpolicy"
	"github.com/codex-k8s/kodex/libs/go/sshcompose"
)

// ConfigureSSHComposeAdmission installs the startup-only operator binding before workers or API calls.
// ConfigureSSHComposeAdmission устанавливает привязку оператора до запуска обработчиков и API.
func (repository *Repository) ConfigureSSHComposeAdmission(admission sshcompose.Admission) {
	repository.sshComposeAdmission = admission
}

// recordedConnection distinguishes a removed deployment binding from a corrupt stored connection.
// Revocation and history remain available for the former. It cannot authorize a grant or invocation.
// recordedConnection отличает снятый допуск от испорченной записи. В первом случае доступны
// отзыв и история, но выдача права и исполнение запрещены.
func (repository *Repository) recordedConnection(definition integrationpackage.Package, configuration map[string]string) (bool, error) {
	if definition.Metadata.Key == "ssh-compose" {
		ip, err := netip.ParseAddr(configuration["address"])
		if err == nil && ip.Is4() && ip.IsPrivate() {
			current, exists := repository.integrationDefinitions["ssh-compose"]
			if !exists || current.Digest == "" || current.Digest != definition.Digest || current.Metadata.Version != definition.Metadata.Version || definition.ValidateRecordedLocalCompose(configuration) != nil {
				return false, sshcompose.ErrorInvalid
			}
			target, err := sshcompose.RecordedConfiguration(configuration)
			if err != nil {
				return false, err
			}
			return repository.sshComposeAdmission.ValidateTarget(target) == nil, nil
		}
	}
	err := definition.ValidateConfiguration(configuration)
	return err == nil, err
}

// checkConnectionConfiguration keeps the ordinary package validation and requires the complete local binding on write.
// checkConnectionConfiguration сохраняет проверку пакета и требует полный локальный допуск при записи.
func (repository *Repository) checkConnectionConfiguration(definition integrationpackage.Package, configuration map[string]string, bootstrap bool) error {
	if bootstrap && definition.Metadata.Key != "ssh-compose" {
		return definition.ValidateConnectionBootstrapConfiguration(configuration)
	}
	active, err := repository.recordedConnection(definition, configuration)
	if err != nil {
		return err
	}
	if !active {
		return sshcompose.ErrorInvalid
	}
	return nil
}

// sshComposeTarget preserves the mail policy's public address exclusions without changing other adapters.
// Local records must be pinned to the current installed package even on lease renewal or credential projection.
// sshComposeTarget сохраняет исключения почтовой политики для публичных адресов, не меняя другие адаптеры.
// Для локальной записи проверяет пакет и при продлении аренды или выдаче ключа.
func (repository *Repository) sshComposeTarget(configuration map[string]string, version, digest string) (sshcompose.Target, error) {
	target, err := repository.sshComposeAdmission.TargetFromConfiguration(configuration)
	if err != nil {
		return sshcompose.Target{}, err
	}
	address := netip.MustParseAddr(target.Address)
	if address.IsPrivate() {
		current, ok := repository.integrationDefinitions["ssh-compose"]
		if !ok || digest == "" || current.Digest != digest || current.Metadata.Version != version || current.ValidateRecordedLocalCompose(configuration) != nil {
			return sshcompose.Target{}, sshcompose.ErrorInvalid
		}
	} else if mailpolicy.ValidateAddresses([]netip.Addr{address}) != nil {
		return sshcompose.Target{}, sshcompose.ErrorInvalid
	}
	return target, nil
}
