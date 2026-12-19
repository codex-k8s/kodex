package roleimagebuild

import (
	"strings"
	"testing"
)

// TestPinnedOwnerStages checks exact source preservation and that stage aliases cannot change
// the external build base or shadow platform stages.
// TestPinnedOwnerStages проверяет сохранение исходника и запрет менять внешнюю базу или перекрывать
// имена стадий платформы через псевдонимы.
func TestPinnedOwnerStages(t *testing.T) {
	pin := "registry.invalid/role-base@sha256:" + strings.Repeat("a", 64)
	lines := []string{
		"# source comment",
		"FROM " + pin + " AS build",
		"RUN <<'EOF'",
		"printf '%s\n' 'FROM a comment within the script'",
		"EOF",
		"FROM build",
		"COPY --from=0 /etc/hostname /tmp/hostname",
		"",
	}
	source := strings.Join(lines, "\n")
	parsed, err := ParseSource(source, pin)
	if err != nil {
		t.Fatal(err)
	}
	rendered, alias, multi := parsed.FinalStage()
	if rendered != strings.Replace(source, "FROM build\n", "FROM build AS kodex-user-rootfs\n", 1) ||
		alias != "kodex-user-rootfs" || !multi || parsed.text != source {
		t.Fatal("source or final-stage identity changed")
	}
	for _, invalid := range []string{
		"FROM latest\n",
		"FROM " + pin + "\nFROM registry.invalid/foreign:latest\n",
		"FROM " + pin + " AS build\nFROM build AS BUILD\n",
		"FROM " + pin + " AS trusted-runtime\n",
		"FROM " + pin + " AS kodex-final-rootfs\n",
		"# syntax = foreign.invalid/frontend:latest\nFROM " + pin + "\n",
		"FROM " + pin + "\nRUN printf unfinished \\",
	} {
		if _, err := ParseSource(invalid, pin); err == nil {
			t.Fatal("invalid source entered a pinned build")
		}
	}
}

// TestPlatformTemplateIsOnlyAPreview verifies protected instructions come from the builder
// while an owner cannot submit this template as the editable source.
// TestPlatformTemplateIsOnlyAPreview проверяет единое происхождение защитных инструкций
// и невозможность передать этот шаблон вместо редактируемого исходника.
func TestPlatformTemplateIsOnlyAPreview(t *testing.T) {
	source := PlatformTemplate()
	if _, err := ParseSource(source, "registry.invalid/base@sha256:"+strings.Repeat("a", 64)); err == nil {
		t.Fatal("preview was accepted as an editable source")
	}
	for _, step := range []string{"<USER_DOCKERFILE>", "COPY --from=trusted-runtime", "USER 10001:10001", "RUN --network=none", "image-tool-inventory", "<BUILD_SHA256>"} {
		if !strings.Contains(source, step) {
			t.Fatalf("missing platform step %q", step)
		}
	}
}
