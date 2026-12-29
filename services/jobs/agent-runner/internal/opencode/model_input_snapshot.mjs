import { createHash } from "node:crypto";

const redacted = "[REDACTED]";
const maximumDepth = 48;
const maximumNodes = 100_000;
const maximumCaptureBytes = 2 * 1024 * 1024;
const chunkBytes = 32 * 1024;
const sensitiveName = /^(?:authorization|proxyauthorization|cookie|setcookie|apikey|xapikey|token|bottoken|accesstoken|refreshtoken|sessiontoken|idtoken|password|passwd|secret|clientsecret|privatekey|credentials?|signature|kodexdiagnosticsecret)$/;
const sensitivePart = /\b(?:Bearer|Basic)\s+[A-Za-z0-9._~+\/=:-]+|\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{12,})\b/giu;
const privateKeyBlock = /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)/giu;
// Параметры ссылок обрабатываются отдельно, чтобы сохранить соседние открытые поля.
const credentialName = /(?:[a-z][a-z0-9_]{0,62}_)?(?:authorization|proxy[ ._-]?authorization|cookie|set[ ._-]?cookie|(?:x[ ._-]?)?api[ ._-]?key|(?:(?:access|refresh|bot|session|id)[ ._-]?)?token|password|passwd|(?:client[ ._-]?)?secret|secret[ ._-]?access[ ._-]?key|private[ ._-]?key|credentials?|signature|kodex[ ._-]?diagnostic[ ._-]?secret)/.source;
const credentialField = new RegExp("^" + credentialName + "$", "iu");
// Незакрытая кавычка означает обрыв ответа. Скрываем весь остаток поля, включая последний обратный слеш.
const quotedCredential = /(?:"(?:[^"\\]|\\[\s\S])*(?:"|\\?$)|'(?:[^'\\]|\\[\s\S])*(?:'|\\?$))/.source;
const secretAssignment = new RegExp(/(^|[^?&\w])/.source + credentialName +
  /\s*[:=]\s*(?:(?:Bearer|Basic)\s+)?/.source + "(?:" + quotedCredential + "|(?:\\[REDACTED\\]|[^\\s,;}\\]]+))", "giu");
const quotedValue = new RegExp("([\"']" + credentialName + "[\"']\\s*:\\s*)" + quotedCredential, "giu");
const inlineData = /\bdata:([^;,\s]+)(?:;[^,\s]+)?,[^\s"'<>]+/giu;
const cookieLine = new RegExp(/\b(?:cookie|set[-_ ]cookie)\s*:[ \t]*/.source +
  "(?:" + quotedCredential + ")?[^\\r\\n]*", "giu");
const jwt = /\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b/gu;
const binaryFields = new Set(["data", "b64_json", "file_data", "base64", "bytes_base64"]);
const signedQuery = /([?&][^\s&=#]*(?:signature|credential|token|private[._-]?key|api[._-]?key|passw(?:or)?d|secret|authorization|cookie)[^\s&=#]*=)[^\s&#"'<>]+/giu;

function normalizedName(name) {
  return name.toLowerCase().replace(/[^a-z0-9]/g, "");
}

function isSensitiveName(name) {
  return sensitiveName.test(normalizedName(name)) || credentialField.test(name);
}

function digest(value) {
  return createHash("sha256").update(value).digest("hex");
}

// В снимок попадает только санитаризованное тело. Заголовки читаются лишь для маскирования
// совпадающих значений, если инструмент или текст включил те же байты.
export function sanitizeModelInput(body, headers, knownValues = []) {
  const protectedValues = new Set(knownValues.filter(value => typeof value === "string" && value.length >= 8));
  for (const [name, value] of new Headers(headers)) {
    if (!isSensitiveName(name)) continue;
    if (value.length >= 8) protectedValues.add(value);
    for (const part of value.split(/[\s;=,]+/)) {
      if (part.length >= 8 && part.toLowerCase() !== "authorization") protectedValues.add(part);
    }
  }
  const secrets = [...protectedValues].sort((a, b) => b.length - a.length);
  let nodes = 0;
  const cleanText = value => {
    let clean = value;
    for (const secret of secrets) clean = clean.replaceAll(secret, redacted);
    return clean.replace(privateKeyBlock, redacted).replace(quotedValue, '$1"[REDACTED]"')
      .replace(cookieLine, redacted).replace(secretAssignment, `$1${redacted}`)
      .replace(sensitivePart, redacted).replace(jwt, redacted)
      .replace(signedQuery, `$1${redacted}`)
      .replace(inlineData, (data) => `[INLINE_DATA ${Buffer.byteLength(data)} bytes sha256:${digest(data)}]`);
  };

  const visit = (value, depth, name) => {
    if (++nodes > maximumNodes || depth > maximumDepth) throw new RangeError("model input structure limit");
    if (isSensitiveName(name)) return redacted;
    if (typeof value === "string") {
      const binary = /^data:([^;,]+)(?:;[^,]+)?,/i.exec(value);
      if (binary) {
        return { omitted: "INLINE_DATA", media_type: cleanText(binary[1]), encoded_bytes: Buffer.byteLength(value), sha256: digest(value) };
      }
      if (binaryFields.has(name) && value.length > 0 && /^[A-Za-z0-9+/_=-]+$/.test(value)) {
        return { omitted: "INLINE_DATA", encoded_bytes: Buffer.byteLength(value), sha256: digest(value) };
      }
      if ((value.startsWith("{") || value.startsWith("[")) && value.length < maximumCaptureBytes) {
        let nested;
        try { nested = JSON.parse(value); } catch { return cleanText(value); }
        return JSON.stringify(visit(nested, depth + 1, ""));
      }
      return cleanText(value);
    }
    if (Array.isArray(value)) return value.map(item => visit(item, depth + 1, ""));
    if (value && typeof value === "object") {
      return Object.fromEntries(Object.entries(value).map(([field, item]) => [cleanText(field), visit(item, depth + 1, field)]));
    }
    return value;
  };

  try {
    const json = JSON.stringify(visit(body, 0, ""));
    const bytes = Buffer.byteLength(json);
    if (bytes > maximumCaptureBytes) return { status: "SIZE_LIMIT", bytes };
    return { status: "CAPTURED", bytes, sha256: digest(json), json };
  } catch {
    return { status: "STRUCTURE_LIMIT" };
  }
}

// Приватная запись использует уже проверенный loopback измерения и ту же привязку исполнения.
// Ошибка записи оставляет недоступный снимок, не меняя результат обращения к модели.
export async function publishModelInputSnapshot(measurementsURL, key, revision, requestRef, phase, kind, occurredAt, body, headers) {
  if (!body || typeof body !== "object") return;
  const origin = new URL(measurementsURL);
  origin.pathname = "/model-inputs";
  const snapshot = sanitizeModelInput(body, headers, [key]);
  const content = snapshot.json === undefined ? Buffer.alloc(0) : Buffer.from(snapshot.json);
  const count = Math.max(1, Math.ceil(content.length / chunkBytes));
  const signal = AbortSignal.timeout(6000);
  for (let index = 0; index < count; index++) {
    const response = await globalThis.fetch(origin, { method: "POST", redirect: "error", signal,
      headers: { "Content-Type": "application/json", Authorization: "Bearer " + key, "X-Kodex-Runtime-Revision": revision },
      body: JSON.stringify({ request_ref: requestRef, phase, kind, occurred_at_ms: occurredAt,
        status: snapshot.status, total_bytes: snapshot.bytes ?? 0, sha256: snapshot.sha256 ?? "",
        index, count, content: content.subarray(index * chunkBytes, (index + 1) * chunkBytes).toString("base64") }) });
    await response.body?.cancel();
    if (response.status !== 204) throw new Error("Managed model input snapshot delivery failed");
  }
}
