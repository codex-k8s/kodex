import { safeLoginReturnPath } from "./login-return";
import type { LoginCompletion } from "./store";

export function callbackReturnPath(
  completion: LoginCompletion,
  onboardingComplete?: boolean,
  matchesApplicationRoute?: (path: string) => boolean,
): string {
  if (completion.kind !== "login") {
    if (!completion.returnPath)
      throw new Error("OIDC re-auth return path is unavailable");
    return completion.returnPath;
  }
  if (!onboardingComplete) return "/onboarding";
  const path = safeLoginReturnPath(completion.returnPath);
  return path && matchesApplicationRoute?.(path) ? path : "/";
}
