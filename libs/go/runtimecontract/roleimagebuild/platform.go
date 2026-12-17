package roleimagebuild

import (
	"fmt"
	"strings"
)

// RenderDockerfile wraps validated owner stages with the trusted runtime and offline inventory.
// The caller supplies authoritative pins. Rendering neither validates a grant nor starts a build.
// RenderDockerfile оборачивает проверенные стадии владельца доверенной средой и автономной
// инвентаризацией. Привязки предоставляет вызывающий код. Рендеринг не даёт прав и не запускает сборку.
func RenderDockerfile(source Source, frontendRepository, frontendSHA, trustedRuntimeRepository, trustedRuntimeDigest, specSHA, contractSHA, immutableSHA string) []byte {
	mounts := []string{
		"--mount=type=bind,target=/workspace/source,readonly",
		"--mount=type=bind,from=kodex-install,source=install.sh,target=/run/kodex/install.sh,readonly",
	}
	ownerStage, rootfsAlias, multiStage := source.FinalStage()
	trustedStage := fmt.Sprintf("FROM %s@%s AS trusted-runtime\n", trustedRuntimeRepository, trustedRuntimeDigest)
	stages := trustedStage + strings.TrimSpace(ownerStage)
	if multiStage {
		// В многостадийном Dockerfile COPY --from использует исходные номера стадий владельца.
		stages = ownerStage + "\n" + trustedStage
	}
	return []byte(fmt.Sprintf("# syntax=%s@sha256:%s\n%s\nFROM %s AS kodex-final-rootfs\nUSER root\nRUN %s /bin/sh /run/kodex/install.sh\nCOPY --from=trusted-runtime /usr/local/bin/kodex-init /usr/local/bin/kodex-init\nCOPY --from=trusted-runtime /usr/local/bin/kodex-agent-runner /usr/local/bin/kodex-agent-runner\nUSER 10001:10001\nENTRYPOINT [\"/usr/local/bin/kodex-init\",\"entrypoint\",\"/usr/local/bin/kodex-agent-runner\"]\nCMD [\"runtime-session\"]\nLABEL kodex.dev/spec-sha256=%q kodex.dev/runtime-contract-sha256=%q\nFROM kodex-final-rootfs AS kodex-tool-probe\nUSER root\nRUN --network=none --mount=type=bind,from=kodex-final-rootfs,source=/,target=/image,readonly [\"/usr/local/bin/kodex-agent-runner\",\"image-tool-inventory\",%q,%q,%q]\nFROM kodex-final-rootfs\nCOPY --from=kodex-tool-probe /tmp/kodex-tool-inventory.json /usr/share/kodex/tool-inventory.json\n",
		frontendRepository, frontendSHA, stages, rootfsAlias, strings.Join(mounts, " "), specSHA,
		contractSHA, specSHA, immutableSHA, contractSHA))
}

// PlatformTemplate describes the builder's protective steps without a private repository,
// a recipe or a claim. It is only a preview and cannot pass pinned-source validation.
// PlatformTemplate показывает защитные шаги сборщика без внутренних адресов, рецепта и заявки.
// Шаблон предназначен для просмотра и не проходит проверку закреплённого исходника.
func PlatformTemplate() string {
	return string(RenderDockerfile(Source{text: "# <USER_DOCKERFILE>", alias: "<FINAL_USER_STAGE>", stageCount: 1},
		"<FRONTEND>", "<FRONTEND_SHA256>", "<TRUSTED_RUNTIME>", "sha256:<RUNTIME_SHA256>", "<SPEC_SHA256>", "<CONTRACT_SHA256>", "<BUILD_SHA256>"))
}
