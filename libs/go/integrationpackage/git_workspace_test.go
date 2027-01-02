package integrationpackage

import (
	"reflect"
	"testing"
)

// TestGitWorkspaceSuccessors checks that a connection pinned before the CLI release has exactly its previous grants and never gains Git access.
// TestGitWorkspaceSuccessors проверяет сохранность точных прежних полномочий подключения без автоматической выдачи доступа к Git.
func TestGitWorkspaceSuccessors(t *testing.T) {
	catalog, err := LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	for _, pin := range []struct{ key, version, digest string }{
		{"github", "6.6.0", "7c8ccef130d80fb539456b278a8b891b569e4b8cd9858357066bdc75c6e5dbb0"},
		{"gitlab", "2.1.0", "ce4be39772c9051cedf9ec4f5ed41d38d0ded0e5352befa3e79576558ba07bbb"},
	} {
		current := catalog[pin.key]
		prior, ok := ResolveShippedRevision(current, pin.version, pin.digest)
		n := len(prior.Spec.Capabilities)
		if !ok || len(current.Spec.Capabilities) != n+3 || !reflect.DeepEqual(prior.Spec.Capabilities, current.Spec.Capabilities[:n]) {
			t.Fatalf("%s changed historical capabilities", pin.key)
		}
		for _, action := range []string{"fetch", "push", "propose"} {
			op := pin.key + ".git." + action
			if _, exists := prior.Capability(op); exists {
				t.Fatal("old connection may not use", op)
			}
			c, found := current.Capability(op)
			if !found || c.Operation != op || c.Execution.MaxAttempts != 1 || (c.Risk == "READ") != (action == "fetch") {
				t.Fatal("invalid transport", op)
			}
			if action != "fetch" && (c.ApprovalPolicy != "HUMAN_EACH_EFFECT" || c.ApprovalScope == nil || c.AllowsApprovalPolicy("NONE") && pin.key == "github") {
				t.Fatal("unsafe approval", op)
			}
		}
	}
}
