import { createHmac, timingSafeEqual } from "node:crypto";

const marker = /\uE000KODEX_FILE_ACCESS\.([A-Za-z0-9_-]{1,8192})\.([a-f0-9]{64})\uE001/g;
const workID = /^msg_[a-f0-9]{64}$/;

// Связывает сообщения платформы с конкретным модельным запросом.
// Служебная строка удаляется перед отправкой из уже сериализованного запроса.
export function bindModelFileAuthorization(event, key, kind) {
  const ids = [...new Set(event.messages
    .filter(hasWorkDeliveryScope)
    .map(message => message.id))].sort();
  if (ids.length > 64 || ids.some(id => typeof id !== "string" || !workID.test(id))) {
    throw new Error("Invalid model file authority scope");
  }
  const payload = Buffer.from(JSON.stringify({ session: event.sessionID, kind, ids })).toString("base64url");
  const proof = "\uE000KODEX_FILE_ACCESS." + payload + "." + sign(payload, key).toString("hex") + "\uE001";
  const system = [...event.system];
  const last = system.at(-1);
  if (last && typeof last.text === "string" && last.text.length > 0) {
    system[system.length - 1] = { ...last, text: last.text + proof };
  } else {
    system.push({ type: "text", text: proof });
  }
  event.system = system;
}

// Проверяет единственную подпись, удаляет её из JSON и возвращает точные native ID для owner callback.
export function releaseModelFileAuthorization(body, key, event) {
  let manifest;
  const walk = (value, depth) => {
    if (depth > 64) throw new Error("Invalid model file authority envelope");
    if (typeof value === "string") {
      return value.replace(marker, (_, payload, mac) => {
        if (manifest || !timingSafeEqual(Buffer.from(mac, "hex"), sign(payload, key))) {
          throw new Error("Invalid model file authority marker");
        }
        manifest = JSON.parse(Buffer.from(payload, "base64url").toString("utf8"));
        return "";
      });
    }
    if (Array.isArray(value)) return value.map(item => walk(item, depth + 1));
    if (value && typeof value === "object") {
      for (const [name, item] of Object.entries(value)) value[name] = walk(item, depth + 1);
    }
    return value;
  };
  walk(body, 0);
  if (!manifest || manifest.session !== event.sessionID || manifest.kind !== event.kind ||
      !Array.isArray(manifest.ids) || manifest.ids.length > 64 ||
      manifest.ids.some(id => typeof id !== "string" || !workID.test(id))) {
    throw new Error("Missing model file authority scope");
  }
  return manifest.ids;
}

// Новый маркер охватывает все сообщения платформы. Сохранённые вложения из V2
// остаются защищены по файловому маркеру и точному признаку inline TextPart.
function hasWorkDeliveryScope(message) {
  if (message.metadata?.kodexWorkDelivery === "1" || message.metadata?.kodexWorkDeliveryFiles === "1") return true;
  return message.role === "user" && typeof message.id === "string" && workID.test(message.id) &&
    typeof message.metadata?.kodexIntent === "string" && Array.isArray(message.content) &&
    message.content.some(part => part.type === "text" && typeof part.text === "string" && part.text.startsWith("\n\nAttached file: "));
}

function sign(payload, key) {
  return createHmac("sha256", key).update("kodex-model-file-access-v1\0").update(payload).digest();
}
