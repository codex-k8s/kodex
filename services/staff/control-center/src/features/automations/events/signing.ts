import { byteLength } from "./form";

export type SigningMode = "HMAC_SHA256" | "HMAC_SHA256_BEARER";
export interface Registration {
  name: string;
  origin: string;
  path: string;
  authScheme: SigningMode;
  idempotent: boolean;
}
export interface SigningMaterial {
  signingKey: string;
  bearerToken?: string;
}

export function validDestination(origin: string, path: string) {
  if (!origin.startsWith("https://") || origin.length > 256) return false;
  try {
    const target = new URL(origin);
    if (target.origin !== origin || !target.hostname || target.port)
      return false;
  } catch {
    return false;
  }
  return (
    /^\/[A-Za-z0-9._~/-]*$/.test(path) &&
    path.length <= 512 &&
    !path.includes("//") &&
    !path.split("/").some((part) => part === "." || part === "..")
  );
}

// Поля вводятся однократно и очищаются до отправки. Не включаем их
// в реактивную модель, журнал действий, события Vue или сообщения ошибок.
export function takeSigningMaterial(
  signing: HTMLInputElement,
  bearer?: HTMLInputElement,
): SigningMaterial | undefined {
  const signingKey = signing.value;
  const bearerToken = bearer?.value;
  signing.value = "";
  if (bearer) bearer.value = "";
  const size = byteLength(signingKey);
  if (signingKey.trim() !== signingKey || size < 32 || size > 4096) return;
  if (
    bearer &&
    (!bearerToken ||
      !/^[A-Za-z0-9._~+/-]+=*$/.test(bearerToken) ||
      byteLength(bearerToken) > 4096 ||
      signingKey === bearerToken)
  )
    return;
  return bearerToken ? { signingKey, bearerToken } : { signingKey };
}
