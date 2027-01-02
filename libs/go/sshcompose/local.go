package sshcompose

import (
	"encoding/json"
	"net/netip"
	"strconv"
	"strings"
)

// Admission retains at most one complete operator-pinned local target. Its zero value is public-only.
// Admission хранит не более одной локальной цели оператора. Нулевое значение допускает только публичные цели.
type Admission struct{ local Target }

// LocalAdmission loads a bounded, digest-pinned public document from deployment configuration only.
// LocalAdmission загружает ограниченный по размеру открытый документ только из конфигурации поставки и сверяет дайджест.
func LocalAdmission(document, expected string) (Admission, error) {
	if document == "" && expected == "" {
		return Admission{}, nil
	}
	fields := map[string]string{}
	if len(document) > 4096 || Digest([]byte(document)) != expected || Decode([]byte(document), &fields, 4096) != nil || len(fields) != 9 || fields["port"] != "22" {
		return Admission{}, ErrorInvalid
	}
	canonical, err := json.Marshal(fields)
	if err != nil || string(canonical) != document {
		return Admission{}, ErrorInvalid
	}
	target, err := targetFromPublicValues(fields)
	if err != nil || !target.localIPv4() {
		return Admission{}, ErrorInvalid
	}
	return Admission{local: target}, nil
}

// localIPv4 restricts the optional test path to canonical RFC 1918 IPv4 literals.
// localIPv4 ограничивает необязательный испытательный путь каноническими адресами IPv4 из RFC 1918.
func (target Target) localIPv4() bool {
	ip, err := netip.ParseAddr(target.Address)
	return err == nil && ip.Is4() && ip.IsPrivate() && ip.String() == target.Address
}

// HelperAdmission reconstructs the operator pins from root-owned configuration, never from SSH frames.
// HelperAdmission восстанавливает привязки оператора только из конфигурации root, исключая кадры SSH.
func HelperAdmission(target Target, expected string) (Admission, error) {
	if expected == "" {
		return Admission{}, target.Validate()
	}
	owner, repository, _ := strings.Cut(target.Repository, "/")
	data, err := json.Marshal(map[string]string{"project_ref": target.ProjectRef, "owner": owner, "repository": repository,
		"address": target.Address, "user": target.User, "host_key": target.HostKey, "published_port": strconv.Itoa(target.PublishedPort),
		"runtime_image": target.RuntimeImage, "port": strconv.Itoa(target.Port)})
	if err != nil {
		return Admission{}, ErrorInvalid
	}
	a, err := LocalAdmission(string(data), expected)
	if err != nil || target != a.local {
		return Admission{}, ErrorInvalid
	}
	return a, nil
}

// ValidateTarget requires the entire local target or the unchanged public protocol.
// ValidateTarget требует полного совпадения локальной цели либо соблюдения штатного публичного протокола.
func (a Admission) ValidateTarget(target Target) error {
	if a.local.Ref != "" && target.Ref == a.local.Ref {
		if target != a.local {
			return ErrorInvalid
		}
		return nil
	}
	return target.Validate()
}

// IsLocal reports an exact operator binding after shape validation, never bare address classification.
// IsLocal сообщает о точной привязке оператора после проверки формы, не по одному адресу.
func (a Admission) IsLocal(target Target) bool {
	return a.local.Ref != "" && target == a.local
}
