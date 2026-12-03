package integrationpackage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
)

// errExecutableRevision rejects a managed package that expands its shipped executable adapter contract.
// errExecutableRevision отклоняет управляемый пакет, расширяющий поставленный исполняемый контракт адаптера.
var errExecutableRevision = errors.New("integration package exceeds executable adapter contract")

// NormalizeManagedRevision assigns origin from owner lineage, validates the narrowed shipped contract,
// and returns canonical bytes rather than trusting the origin embedded in the submitted package.
// NormalizeManagedRevision назначает origin из owner lineage и возвращает
// канонические bytes. Исходный origin не используется как источник полномочий.
func NormalizeManagedRevision(raw []byte, managedBy string, shipped map[string]Package) (Package, []byte, error) {
	if managedBy != OriginUI && managedBy != OriginGit {
		return Package{}, nil, errExecutableRevision
	}
	candidate, err := Parse(raw)
	if err != nil {
		return Package{}, nil, err
	}
	candidate.Metadata.Origin = managedBy
	canonical, err := json.Marshal(candidate)
	if err != nil {
		return Package{}, nil, errExecutableRevision
	}
	candidate, err = Parse(canonical)
	if err != nil {
		return Package{}, nil, err
	}
	baseline, ok := shipped[candidate.Metadata.Key]
	if !ok || ValidateExecutableRevision(candidate, baseline) != nil {
		return Package{}, nil, errExecutableRevision
	}
	return candidate, canonical, nil
}

// ValidateExecutableRevision permits a managed revision only when it narrows the shipped adapter contract;
// each worker checks its request-local package without mutating the global registry.
// ValidateExecutableRevision разрешает сужение поставленного adapter contract.
// Каждый worker проверяет request-local package; глобальный registry неизменяем.
func ValidateExecutableRevision(candidate, shipped Package) error {
	if !canonicalPackage(candidate) || !canonicalPackage(shipped) || shipped.Metadata.Origin != Origin ||
		candidate.Metadata.Key != shipped.Metadata.Key {
		return errExecutableRevision
	}
	if candidate.Metadata.Origin == Origin {
		if !matchesShippedRevision(shipped, candidate.Metadata.Version, candidate.Digest) {
			return errExecutableRevision
		}
		return nil
	}
	if shipped.Spec.Adapter == string(AdapterOpenAPIMCP) {
		return validateOpenAPIManagedRevision(candidate, shipped)
	}
	if err := validateManagedAdapterRevision(candidate, shipped); err == nil {
		return nil
	}
	for _, previous := range trustedHistoricalPolicyPackages(shipped) {
		if validateManagedAdapterRevision(candidate, previous) == nil {
			return nil
		}
	}
	return errExecutableRevision
}

// validateManagedAdapterRevision checks one complete trusted baseline; fields, identities and policies from different historical releases cannot be mixed.
// validateManagedAdapterRevision проверяет один полный trusted baseline; поля, identities и policies разных historical releases нельзя смешивать.
func validateManagedAdapterRevision(candidate, shipped Package) error {
	c, s := candidate.Spec, shipped.Spec
	if c.Adapter != s.Adapter || c.AdapterOwner != s.AdapterOwner || c.ExecutionRoute != s.ExecutionRoute ||
		c.Readiness != s.Readiness || !sameCredentialContract(c.Credential, s.Credential) ||
		!narrowNetworkDestinations(c.NetworkDestinations, s.NetworkDestinations) || !narrowFields(c.ConfigurationFields, s.ConfigurationFields) ||
		c.HealthCheck.Operation != s.HealthCheck.Operation || c.HealthCheck.TimeoutSeconds > s.HealthCheck.TimeoutSeconds ||
		c.HealthCheck.MaxAttempts > s.HealthCheck.MaxAttempts {
		return errExecutableRevision
	}
	for _, capability := range c.Capabilities {
		base, exists := shipped.Capability(capability.Key)
		if !exists || capability.Operation != base.Operation || capability.Risk != base.Risk ||
			!narrowApprovalPolicies(capability.AllowedApprovalPolicies, base.AllowedApprovalPolicies) ||
			!reflect.DeepEqual(capability.ResourceScope, base.ResourceScope) ||
			!narrowApprovalScopeContract(capability, base) ||
			!narrowFields(capability.InputFields, base.InputFields) || !reflect.DeepEqual(capability.OutputFields, base.OutputFields) ||
			capability.Execution.Idempotency != base.Execution.Idempotency ||
			capability.Execution.LeaseProfile != base.Execution.LeaseProfile ||
			capability.Execution.TimeoutSeconds > base.Execution.TimeoutSeconds ||
			capability.Execution.MaxAttempts > base.Execution.MaxAttempts ||
			capability.Execution.RetryBackoffMilliseconds < base.Execution.RetryBackoffMilliseconds {
			return errExecutableRevision
		}
	}
	return nil
}

// validateOpenAPIManagedRevision allows new operations only within the shipped typed HTTP adapter,
// while preserving its destination, execution route, readiness and bounded retry contract.
// В отличие от поставленных adapters, OpenAPI-managed revision может задавать
// новые операции. Расширяется только проверенный типизированный HTTP-контракт,
// а не право исполнять произвольный код или выбирать destination из вызова.
func validateOpenAPIManagedRevision(candidate, baseline Package) error {
	c, s := candidate.Spec, baseline.Spec
	if c.Adapter != s.Adapter || c.AdapterOwner != s.AdapterOwner || c.ExecutionRoute != s.ExecutionRoute ||
		c.Readiness != s.Readiness || !sameOpenAPIConfigurationFields(c.ConfigurationFields, s.ConfigurationFields) ||
		!reflect.DeepEqual(c.NetworkDestinations, s.NetworkDestinations) ||
		c.HealthCheck.TimeoutSeconds > s.HealthCheck.TimeoutSeconds || c.HealthCheck.MaxAttempts > s.HealthCheck.MaxAttempts {
		return errExecutableRevision
	}
	if c.Credential != nil && (c.Credential.SecretKey != "token" || c.Credential.Kind != "TOKEN") {
		return errExecutableRevision
	}
	for _, capability := range c.Capabilities {
		if capability.OpenAPI == nil || capability.ResourceScope.Kind != "HTTPS_RESOURCE" ||
			len(capability.ResourceScope.ConnectionFields) != 1 || capability.ResourceScope.ConnectionFields[0] != "base_url" {
			return errExecutableRevision
		}
	}
	return nil
}

// sameCredentialContract compares the exact execution fields independently of labels shown in a form.
// sameCredentialContract сравнивает точные поля исполнения независимо от подписей в форме.
func sameCredentialContract(first, second *Credential) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}
	return first.Kind == second.Kind && first.SecretKey == second.SecretKey && first.BrokerPurpose == second.BrokerPurpose
}

// sameOpenAPIConfigurationFields allows localized form copy while all field constraints stay exact.
// sameOpenAPIConfigurationFields допускает локализованные тексты при неизменных ограничениях полей.
func sameOpenAPIConfigurationFields(first, second []Field) bool {
	if len(first) != len(second) || (first == nil) != (second == nil) {
		return false
	}
	for index, left := range first {
		right := second[index]
		left.Localized, right.Localized = nil, nil
		if !reflect.DeepEqual(left, right) {
			return false
		}
	}
	return true
}

// canonicalPackage verifies that a valid, size-bounded package hashes to its declared canonical digest.
// canonicalPackage проверяет, что допустимый пакет ограниченного размера имеет заявленный канонический дайджест.
func canonicalPackage(value Package) bool {
	if validate(&value) != nil {
		return false
	}
	raw, err := json.Marshal(value)
	if err != nil || len(raw) == 0 || len(raw) > maxBytes {
		return false
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]) == value.Digest
}

// narrowNetworkDestinations permits removing shipped destinations but never changing or duplicating a tuple.
// narrowNetworkDestinations допускает удаление поставленных назначений, но не изменение или повтор полного tuple.
// Каждый destination сохраняет полный поставленный tuple; допускается только удаление.
func narrowNetworkDestinations(candidate, baseline []NetworkDestination) bool {
	allowed := make(map[NetworkDestination]bool, len(baseline))
	for _, destination := range baseline {
		allowed[destination] = true
	}
	seen := make(map[NetworkDestination]bool, len(candidate))
	for _, destination := range candidate {
		if !allowed[destination] || seen[destination] {
			return false
		}
		seen[destination] = true
	}
	return true
}

// HasNetworkDestination checks the effective request-local package rather than the shipped registry.
// HasNetworkDestination проверяет фактический request-local package, а не shipped registry.
func (value Package) HasNetworkDestination(expected NetworkDestination) bool {
	for _, destination := range value.Spec.NetworkDestinations {
		if destination == expected {
			return true
		}
	}
	return false
}

// narrowFields preserves every shipped field and permits only tighter validation constraints;
// an adapter can read optional fields, so removing or retyping one is not a safe narrowing.
// narrowFields сохраняет каждое поставленное поле и допускает лишь усиление ограничений;
// Набор полей сохраняется: adapter может читать даже необязательное поле.
// Ограничения разрешено только усиливать, без изменения формата или типов.
func narrowFields(candidate, baseline []Field) bool {
	if len(candidate) != len(baseline) {
		return false
	}
	byKey := make(map[string]Field, len(baseline))
	for _, field := range baseline {
		byKey[field.Key] = field
	}
	for _, field := range candidate {
		base, ok := byKey[field.Key]
		if !ok || field.Type != base.Type || field.Format != base.Format ||
			(base.Required && !field.Required) || (!base.AllowEmpty && field.AllowEmpty) ||
			field.MaximumLength > base.MaximumLength || field.Minimum < base.Minimum ||
			(base.Maximum > 0 && (field.Maximum == 0 || field.Maximum > base.Maximum)) {
			return false
		}
		if len(base.AllowedValues) > 0 {
			if len(field.AllowedValues) == 0 {
				return false
			}
			allowed := make(map[string]bool, len(base.AllowedValues))
			for _, value := range base.AllowedValues {
				allowed[value] = true
			}
			for _, value := range field.AllowedValues {
				if !allowed[value] {
					return false
				}
			}
		}
	}
	return true
}
