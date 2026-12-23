import type { Router, RouteLocationNormalized } from "vue-router";

import type { SessionPhase } from "@/features/session/store";

interface SessionBoundary {
  readonly phase: SessionPhase;
  probe(mode?: "resume-service"): Promise<void>;
}

export function requiresSessionProbe(
  route: Pick<RouteLocationNormalized, "meta">,
  phase: SessionPhase,
): boolean {
  return (
    route.meta.public !== true &&
    (phase === "checking" || phase === "maintenance")
  );
}

export function installSessionGuard(
  router: Router,
  session: SessionBoundary,
): void {
  router.beforeEach(async (route) => {
    if (requiresSessionProbe(route, session.phase)) {
      if (route.name === "administration" && session.phase === "checking")
        await session.probe("resume-service");
      else await session.probe();
    }
    return true;
  });
}
