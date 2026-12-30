package integrationpackage

import (
	"strings"
	"testing"
)

// TestSSHComposeLeaseCannotWidenOtherAdapters checks exact operation and approval bounds.
// TestSSHComposeLeaseCannotWidenOtherAdapters проверяет границы операции и owner gate.
func TestSSHComposeLeaseCannotWidenOtherAdapters(t *testing.T) {
	definitions, err := LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	deploy, _ := definitions["ssh-compose"].Capability("ssh.compose.deploy")
	if !validExecutionProfile("SSH_COMPOSE", deploy) {
		t.Fatal("closed SSH profile rejected")
	}
	for _, adapter := range []string{"GITHUB", "OPENAPI_MCP", "SYNTHETIC_HTTP"} {
		if validExecutionProfile(adapter, deploy) {
			t.Fatal("extended lease escaped SSH adapter")
		}
	}
	for _, change := range []func(*Capability){
		func(c *Capability) { c.Operation = "ssh.arbitrary" },
		func(c *Capability) { c.ApprovalPolicy = "NONE" },
		func(c *Capability) { c.Execution.MaxAttempts = 2 },
		func(c *Capability) { c.Execution.TimeoutSeconds = 601 },
	} {
		changed := deploy
		change(&changed)
		if validExecutionProfile("SSH_COMPOSE", changed) {
			t.Fatal("unsafe SSH profile accepted")
		}
	}
}

// TestSSHDestinationIsExactPublicIP rejects DNS, CIDR, private and mapped addresses.
// TestSSHDestinationIsExactPublicIP отклоняет DNS, CIDR, private и mapped адреса.
func TestSSHDestinationIsExactPublicIP(t *testing.T) {
	field := Field{Type: "STRING", Format: "PUBLIC_IP", MaximumLength: 45}
	for _, address := range []string{"192.0.2.10", "2001:db8::10"} {
		if validateStringValue(field, address, false) != nil {
			t.Fatal("literal public destination rejected")
		}
	}
	for _, address := range []string{"example.com", "192.0.2.10/32", "10.0.0.1", "127.0.0.1", "::ffff:192.0.2.10", "fe80::1%eth0"} {
		if validateStringValue(field, address, false) == nil {
			t.Fatal("nonexact destination accepted")
		}
	}
	if _, err := Parse([]byte(strings.Replace(shippedYAML["github.yaml"], "tls: REQUIRED", "tls: SSH_PINNED", 1))); err == nil {
		t.Fatal("SSH network mode escaped adapter")
	}
}

// TestSSHComposeReferenceInputs checks predecessor references independently of the managed SSH command decoder.
// TestSSHComposeReferenceInputs проверяет ссылки на предыдущие вызовы отдельно от декодера команд управляемого SSH.
func TestSSHComposeReferenceInputs(t *testing.T) {
	definitions, err := LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	for operation, raw := range map[string]string{
		"ssh.compose.inspect": `{"merge_invocation_ref":"inv_merged"}`,
		"ssh.compose.deploy":  `{"inspect_invocation_ref":"inv_checked"}`,
		"ssh.compose.status":  `{"deployment_invocation_ref":"inv_applied"}`,
	} {
		capability, ok := definitions["ssh-compose"].Capability(operation)
		if !ok {
			t.Fatalf("missing shipped operation %s", operation)
		}
		if canonical, err := capability.ValidateInput([]byte(raw)); err != nil || string(canonical) != raw {
			t.Errorf("%s rejected a valid reference: %v", operation, err)
		}
		if _, err := capability.ValidateInput([]byte(`{"command":"invalid"}`)); err == nil {
			t.Errorf("%s accepted a command", operation)
		}
		if _, err := capability.ValidateInput([]byte("{}")); (err == nil) != (operation == "ssh.compose.inspect") {
			t.Errorf("%s changed predecessor requirements", operation)
		}
		for _, change := range []func(*Capability){
			func(c *Capability) { c.Key = "ssh.compose.unknown" },
			func(c *Capability) { c.Execution.MaxAttempts = 2 },
			func(c *Capability) { c.InputFields[0].Required = !c.InputFields[0].Required },
			func(c *Capability) { c.InputFields[0].Format = "PLAIN" },
			func(c *Capability) { c.InputFields = append(c.InputFields, Field{Key: "command", Type: "STRING"}) },
		} {
			changed := capability
			changed.InputFields = append([]Field(nil), capability.InputFields...)
			change(&changed)
			if _, err := changed.ValidateInput([]byte(raw)); err == nil {
				t.Fatalf("%s accepted a changed input or execution contract", operation)
			}
		}
		capability.Operation = "ssh.compose.unknown"
		if _, err := capability.ValidateInput([]byte(raw)); err == nil {
			t.Fatal("unknown target operation accepted")
		}
	}
}

// TestApplicationReleaseInput rejects caller-supplied image, target and grant selectors.
// TestApplicationReleaseInput запрещает передавать через вход образ, цель и ссылки на разрешения.
func TestApplicationReleaseInput(t *testing.T) {
	packages, err := LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	for operation, field := range map[string]string{"application.build": "merge_invocation_ref", "application.status": "release_ref"} {
		cap, ok := packages["ssh-compose"].Capability(operation)
		if !ok {
			t.Fatal("missing operation", operation)
		}
		valid := "{\"" + field + "\":\"inv_source\"}"
		if _, err := cap.ValidateInput([]byte(valid)); err != nil {
			t.Fatal("valid release input rejected", operation, err)
		}
		for _, invalid := range []string{"{}", valid[:len(valid)-1] + `,"target_ref":"another"}`, valid[:len(valid)-1] + `,"grant_ref":"another"}`, valid[:len(valid)-1] + `,"image":"mutable:latest"}`} {
			if _, err := cap.ValidateInput([]byte(invalid)); err == nil {
				t.Fatal("invalid release input accepted", operation)
			}
		}
	}
}
