import { randomBytes } from "node:crypto";
import { publishModelInputSnapshot } from "./model_input_snapshot.mjs";

const maximumRequestSeconds = 7 * 24 * 60 * 60;

// Измерение выполняется на actual fetch, включая SDK retry. В памяти остаётся лишь ограниченный SSE frame;
// поток передаётся без изменения bytes, без tee и без чтения следующего chunk до запроса consumer.
export async function measuredModelRequest(send, input, init, api, phase, body, kind) {
  // У каждой фактической попытки свой срок до конца ответа. Сигнал SDK
  // сохраняется отдельно для отличия отмены пользователем от ошибки по времени.
  let deadline;
  const dispatch = () => {
    const configured = process.env.KODEX_MODEL_REQUEST_SECONDS;
    if (configured === undefined) return send(input, init);
    const seconds = Number(configured);
    if (!Number.isInteger(seconds) || String(seconds) !== configured || seconds < 5 || seconds > maximumRequestSeconds) {
      throw new Error("Managed model request timeout is invalid");
    }
    const limit = deadline = AbortSignal.timeout(seconds * 1000);
    const signal = init.signal ? AbortSignal.any([init.signal, limit]) : limit;
    // Встроенный fetch в Bun имеет отдельный срок простоя сокета.
    // Явная граница всего запроса действует до конца ответа и сохраняет отмену SDK.
    return send(input, { ...init, signal, timeout: false });
  };
  const endpoint = process.env.KODEX_MODEL_MEASUREMENT_URL;
  if (!endpoint) return dispatch();
  const target = new URL(endpoint);
  const key = process.env.KODEX_MCP_PROXY_TOKEN;
  const revision = process.env.KODEX_NATIVE_REVISION;
  if (target.protocol !== "http:" || target.hostname !== "127.0.0.1" ||
      !target.port || Number(target.port) < 1024 || target.pathname !== "/model-measurements" ||
      target.username || target.password || target.search || target.hash ||
      !/^[a-f0-9]{64}$/.test(key ?? "") || !/^[a-f0-9]{64}$/.test(revision ?? "")) {
    throw new Error("Managed model measurement binding is invalid");
  }
  const ref = "request_" + randomBytes(24).toString("hex");
  const occurredAt = Date.now();
  const started = performance.now();
  let ttft, terminal = false, providerFailed = false, malformed = false, pending = "", sent;
  const decoder = new TextDecoder("utf-8", { fatal: true });
  const finish = (outcome, failure = "UNKNOWN") => {
    if (sent) return sent;
    const duration = Math.round(performance.now() - started);
    const bounded = duration >= 0 && duration <= maximumRequestSeconds * 1000;
    const value = { ref, source: "HTTP_REQUEST", phase, outcome,
      completeness: !bounded ? "UNKNOWN" : outcome === "COMPLETED" && ttft !== undefined && !malformed ? "COMPLETE" : "PARTIAL" };
    if (outcome === "FAILED") value.failure = failure;
    if (bounded) { value.duration_ms = duration; if (ttft !== undefined) value.ttft_ms = Math.min(ttft, duration); }
    sent = (async () => {
      const response = await globalThis.fetch(target, { method: "POST", redirect: "error", signal: AbortSignal.timeout(5000),
        headers: { "Content-Type": "application/json", Authorization: "Bearer " + key, "X-Kodex-Runtime-Revision": revision }, body: JSON.stringify(value) });
      await response.body?.cancel();
      if (response.status !== 204) throw new Error("Managed model measurement delivery failed");
    })();
    return sent;
  };
  const content = (value) => typeof value === "string" && value.length > 0;
  const observeLine = (line) => {
    if (!line.startsWith("data:")) return;
    const data = line.slice(5).trim();
    if (data === "[DONE]") { if (api === "CHAT_COMPLETIONS") terminal = true; return; }
    if (!data) return;
    let value;
    try { value = JSON.parse(data); } catch { malformed = true; return; }
    if (value?.type === "error" || value?.type === "response.failed" ||
        (value?.error && typeof value.error === "object")) providerFailed = true;
    let generated = false;
    if (api === "CHAT_COMPLETIONS") {
      generated = Array.isArray(value.choices) && value.choices.some(({delta}) => delta &&
        (content(delta.content) || content(delta.reasoning_content) || content(delta.reasoning) ||
         Array.isArray(delta.tool_calls) && delta.tool_calls.some(call => content(call.function?.arguments) || content(call.function?.name))));
    } else if (api === "RESPONSES") {
      generated = ["response.output_text.delta", "response.reasoning_text.delta", "response.reasoning_summary_text.delta", "response.function_call_arguments.delta"].includes(value.type) && content(value.delta);
      if (value.type === "response.completed") terminal = true;
    } else if (api === "MESSAGES") {
      generated = value.type === "content_block_delta" && (content(value.delta?.text) || content(value.delta?.thinking) || content(value.delta?.partial_json));
      if (value.type === "message_stop") terminal = true;
    }
    if (generated && ttft === undefined) ttft = Math.round(performance.now() - started);
  };
  const observe = (bytes) => {
    // После неверного/oversized frame измерение остаётся PARTIAL; SDK получает исходный поток и сам проверяет протокол.
    if (malformed) return;
    try {
      for (let offset = 0; offset < bytes.byteLength; offset += 65536) {
      pending += decoder.decode(bytes.subarray(offset, offset + 65536), { stream: true });
      let newline;
      while ((newline = pending.indexOf("\n")) >= 0) {
        if (newline > 1048576) { malformed = true; pending = ""; return; }
        observeLine(pending.slice(0, newline).replace(/\r$/, ""));
        pending = pending.slice(newline + 1);
      }
      if (pending.length > 1048576) { malformed = true; pending = ""; return; }
      }
    } catch { malformed = true; pending = ""; }
  };
  // Отмена и истечение срока различаются по собственным сигналам, без разбора текста исключения.
  const interrupted = (fallback) => {
    if (providerFailed) return finish("FAILED", "PROVIDER_ERROR");
    if (init.signal?.aborted) return finish("CANCELLED");
    return finish("FAILED", deadline?.aborted ? "TIMEOUT" : fallback);
  };
  let response;
  try {
    const pending = dispatch();
    // Диагностический callback выполняется параллельно с transport. EOF и измерение
    // не удерживаются диагностикой, а незаписанная часть остаётся недоступной.
    void Promise.resolve().then(() => publishModelInputSnapshot(target, key, revision, ref, phase, kind, occurredAt, body, init.headers)).catch(() => {});
    response = await pending;
  }
  catch (error) { await interrupted("TRANSPORT"); throw error; }
  if (!response.ok) {
    const status = response.status;
    const failure = status === 401 || status === 403 ? "AUTH" : status === 429 ? "RATE_LIMIT"
      : status === 408 || status === 504 ? "TIMEOUT" : status >= 500 ? "SERVER"
      : status >= 400 ? "REQUEST" : "UNKNOWN";
    await finish("FAILED", failure);
    return response;
  }
  // HTTP 2xx не подтверждает завершение запрошенного потока. Тело остаётся в распоряжении SDK.
  const mediaType = response.headers.get("content-type")?.split(";", 1)[0].trim().toLowerCase();
  if (!response.body || mediaType !== "text/event-stream") {
    if (!response.body) await interrupted("STREAM_CLOSED");
    else if (body?.stream === true) await interrupted("STREAM_INVALID");
    else await finish("COMPLETED");
    return response;
  }
  const reader = response.body.getReader();
  const stream = new ReadableStream({
    async pull(controller) {
      try {
        const {done,value} = await reader.read();
        if (done) {
          if (pending.trim()) malformed = true;
          if (terminal && !malformed && !providerFailed) await finish("COMPLETED");
          else await interrupted(malformed ? "STREAM_INVALID" : "STREAM_CLOSED");
          controller.close(); return;
        }
        observe(value);
        controller.enqueue(value);
      } catch (error) {
        await reader.cancel().catch(() => {});
        await interrupted("STREAM_CLOSED");
        controller.error(error);
      }
    },
    async cancel(reason) {
      try { await reader.cancel(reason); }
      finally {
        if (providerFailed || deadline?.aborted) await interrupted("UNKNOWN");
        else await finish(terminal && !malformed ? "COMPLETED" : "CANCELLED");
      }
    },
  }, { highWaterMark: 0 });
  return new Response(stream, { status: response.status, statusText: response.statusText, headers: response.headers });
}
