package sshcompose

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// localFixture encodes one synthetic operator document without reading machine configuration.
// localFixture кодирует один синтетический документ оператора без чтения конфигурации машины.
func localFixture(t *testing.T, image string) (map[string]string, Admission, Target) {
	t.Helper()
	fields := map[string]string{"project_ref": "project_fixture", "owner": "example", "repository": "project", "address": "172.23.1.40", "port": "22", "user": "deployer", "host_key": fixtureTarget().HostKey, "published_port": "8080", "runtime_image": image}
	raw, _ := json.Marshal(fields)
	admission, err := LocalAdmission(string(raw), Digest(raw))
	if err != nil {
		t.Fatal(err)
	}
	delete(fields, "port")
	fields["ssh_secret_ref"] = "secret_fixture"
	target, err := admission.TargetFromConfiguration(fields)
	if err != nil {
		t.Fatal(err)
	}
	return fields, admission, target
}

// TestLocalAdmission binds both protocols to one literal guest, host key and complete project scope.
// TestLocalAdmission привязывает оба протокола к одному гостю, ключу сервера и полной области проекта.
func TestLocalAdmission(t *testing.T) {
	for _, image := range []string{ApplicationTarget, fixtureTarget().RuntimeImage} {
		fields, a, target := localFixture(t, image)
		if _, err := TargetFromConfiguration(fields); err == nil || target.Validate() == nil || a.ValidateTarget(fixtureTarget()) != nil {
			t.Fatal("public profile changed")
		}
		delete(fields, "ssh_secret_ref")
		fields["target_ref"] = target.Ref
		if _, err := a.TargetFromResourceScope(fields); err != nil {
			t.Fatal(err)
		}
		if _, err := TargetFromResourceScope(fields); err == nil {
			t.Fatal("missing admission accepted")
		}
		delete(fields, "target_ref")
		fields["port"] = "22"
		raw, _ := json.Marshal(fields)
		helper, helperErr := HelperAdmission(target, Digest(raw))
		if helperErr != nil || !helper.IsLocal(target) {
			t.Fatal("helper binding rejected")
		}
		if _, err := HelperAdmission(target, ""); err == nil {
			t.Fatal("missing helper binding accepted")
		}
		if _, err := HelperAdmission(target, strings.Repeat("0", 64)); err == nil {
			t.Fatal("substituted helper binding accepted")
		}
		if _, err := LocalAdmission("", ""); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"", string(raw) + " ", strings.Repeat("x", 5000)} {
			if _, err := LocalAdmission(bad, Digest(raw)); err == nil {
				t.Fatal("document mismatch accepted")
			}
		}
		for _, formatted := range []string{string(raw) + "\n", strings.Replace(string(raw), ":", ": ", 1)} {
			if _, err := LocalAdmission(formatted, Digest([]byte(formatted))); err == nil {
				t.Fatal("non-canonical local admission accepted")
			}
		}
		for _, change := range []struct{ k, v string }{{"address", "127.0.0.1"}, {"address", "8.8.8.8"}, {"address", "169.254.169.254"}, {"address", "::ffff:172.23.1.40"}, {"address", "fd00::1"}, {"address", "172.23.1.40/32"}, {"address", "host.test"}, {"address", "172.23.1.040"}, {"port", "2222"}, {"port", "022"}, {"user", "root"}, {"host_key", target.HostKey + " "}, {"host_key", target.HostKey + " extra"}, {"ssh_secret_ref", "secret_fixture"}} {
			old, ok := fields[change.k]
			fields[change.k] = change.v
			invalid, _ := json.Marshal(fields)
			if _, err := LocalAdmission(string(invalid), Digest(invalid)); err == nil {
				t.Fatalf("invalid %s accepted", change.k)
			}
			if ok {
				fields[change.k] = old
			} else {
				delete(fields, change.k)
			}
		}
		duplicate := strings.Replace(string(raw), "{", `{"port":"22",`, 1)
		if _, err := LocalAdmission(duplicate, Digest([]byte(duplicate))); err == nil {
			t.Fatal("duplicate pin")
		}
		for _, mutate := range []func(*Target){
			func(v *Target) { v.Address = "192.0.2.1" }, func(v *Target) { v.Address = "172.23.1.41" }, func(v *Target) { v.Port = 2222 }, func(v *Target) { v.Ref = "another_target" },
			func(v *Target) { v.ProjectRef = "another_project" }, func(v *Target) { v.Repository = "other/project" }, func(v *Target) { v.User = "another" },
			func(v *Target) { v.HostKey = v.HostKey[:len(v.HostKey)-1] + "C" }, func(v *Target) { v.PublishedPort++ }, func(v *Target) { v.RuntimeImage = "other@sha256:" + strings.Repeat("b", 64) },
		} {
			other := target
			mutate(&other)
			if a.ValidateTarget(other) == nil {
				t.Fatal("unapproved target")
			}
		}
	}
}

// TestLocalPermit checks exact controller and helper admission in addition to the signed lease.
// TestLocalPermit проверяет совпадение допуска контроллера и helper в дополнение к подписанной аренде.
func TestLocalPermit(t *testing.T) {
	_, a, target := localFixture(t, fixtureTarget().RuntimeImage)
	permit := fixturePermit(t, fixtureBundle(t))
	permit.Target = target
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := Sign(permit, priv, now); err == nil {
		t.Fatal("missing controller admission")
	}
	signed, err := a.Sign(permit, priv, now)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]ed25519.PublicKey{Digest(pub): pub}
	if _, err := Verify(signed, keys, now); err == nil {
		t.Fatal("missing helper admission")
	}
	if _, err := a.Verify(signed, keys, now); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Verify(signed, keys, now.Add(time.Minute)); err == nil {
		t.Fatal("expired permit")
	}
}
