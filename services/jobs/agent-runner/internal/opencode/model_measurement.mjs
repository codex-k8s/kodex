import { randomBytes } from "node:crypto";
import { publishModelInputSnapshot } from "./model_input_snapshot.mjs";

const maximumRequestSeconds = 7 * 24 * 60 * 60;

function secondsLimit(raw, minimum) {
  if (raw === undefined) return;
  const seconds = Number(raw);
  if (!Number.isInteger(seconds) || String(seconds) !== raw || seconds < minimum || seconds > maximumRequestSeconds)
    throw new Error("Managed model request timeout is invalid");
  return seconds * 1000;
}

// Общий срок не продлевается при получении данных. Оставшееся время хода
// вычисляется заново на каждом вызове, включая повторные попытки SDK.
function requestClock(caller, streaming, retryUntil) {
  const request = secondsLimit(process.env.KODEX_MODEL_REQUEST_SECONDS, 5);
  const first = secondsLimit(process.env.KODEX_MODEL_FIRST_DELTA_SECONDS, 1);
  const idle = secondsLimit(process.env.KODEX_MODEL_IDLE_SECONDS, 1);
  const until = process.env.KODEX_MODEL_TURN_DEADLINE_MS;
  if (until !== undefined && (!Number.isSafeInteger(Number(until)) || String(Number(until)) !== until))
    throw new Error("Managed model deadline is invalid");
  const remaining = until === undefined ? Infinity : Number(until) - Date.now();
  const total = Math.min(request ?? Infinity, remaining, retryUntil === undefined ? Infinity : Math.floor(retryUntil - performance.now()));
  const signals = caller ? [caller] : [];
  const turnBound = remaining === total;
  if (total <= 0) return {expired: true, failure: () => turnBound ? "TURN_DEADLINE" : "REQUEST_TIMEOUT"};
  const deadline = total <= maximumRequestSeconds * 1000 ? AbortSignal.timeout(total) : undefined;
  if (deadline) signals.push(deadline);
  const progress = streaming && (first || idle) ? new AbortController() : undefined;
  if (progress) signals.push(progress.signal);
  let timer, idleFailure;
  const arm = (ms, reason) => {
    clearTimeout(timer);
    if (!progress || !ms || ms >= total) return;
    timer = setTimeout(() => {
      idleFailure = reason;
      progress.abort(new DOMException("Model response stalled", "TimeoutError"));
    }, ms);
    timer.unref?.();
  };
  arm(first, "FIRST_DELTA_TIMEOUT");
  const signal = signals.length > 1 ? AbortSignal.any(signals) : signals[0];
  return {
    signal,
    managed: Boolean(deadline || progress),
    advance: () => arm(idle, "IDLE_TIMEOUT"),
    close: () => clearTimeout(timer),
    failure: () => {
      if (!signal?.aborted) return;
      if (progress?.signal.aborted && progress.signal.reason === signal.reason) return idleFailure;
      if (deadline?.aborted && deadline.reason === signal.reason) return turnBound ? "TURN_DEADLINE" : "REQUEST_TIMEOUT";
    },
  };
}

// Измеряем каждую попытку на границе fetch, не копируем поток и не читаем
// очередной блок до явного запроса потребителя.
export async function measuredModelRequest(send, input, init, api, phase, body, kind, retryUntil) {
  const endpoint = process.env.KODEX_MODEL_MEASUREMENT_URL;
  const target = endpoint ? new URL(endpoint) : undefined;
  const key = process.env.KODEX_MCP_PROXY_TOKEN;
  const revision = process.env.KODEX_NATIVE_REVISION;
  if (target && (target.protocol !== "http:" || target.hostname !== "127.0.0.1" ||
      !target.port || Number(target.port) < 1024 || target.pathname !== "/model-measurements" ||
      target.username || target.password || target.search || target.hash ||
      !/^[a-f0-9]{64}$/.test(key ?? "") || !/^[a-f0-9]{64}$/.test(revision ?? ""))) {
    throw new Error("Managed model measurement binding is invalid");
  }
  const ref = "request_" + randomBytes(24).toString("hex");
  const occurredAt = Date.now();
  const started = performance.now();
  let ttft, terminal = false, providerFailed = false, malformed = false, pending = "", sent;
  const decoder = new TextDecoder("utf-8", { fatal: true });
  let clock, lastDelta, maxGap = 0;
  const elapsed = () => Math.round(performance.now() - started);
  const finish = (outcome, failure = "UNKNOWN", cancelSource) => {
    if (sent) return sent;
    clock?.close?.();
    if (!target) return sent = Promise.resolve();
    const duration = elapsed();
    const bounded = duration >= 0 && duration <= maximumRequestSeconds * 1000;
    const value = { ref, source: "HTTP_REQUEST", phase, outcome,
      completeness: !bounded ? "UNKNOWN" : outcome === "COMPLETED" && ttft !== undefined && !malformed ? "COMPLETE" : "PARTIAL" };
    if (outcome === "FAILED") value.failure = failure;
    if (cancelSource) value.cancel_source = cancelSource;
    if (bounded) {
      value.duration_ms = duration;
      if (ttft !== undefined) {
        value.ttft_ms = Math.min(ttft, duration);
        value.max_gap_ms = Math.max(maxGap, duration - lastDelta);
      }
    }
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
    if (generated) {
      const now = elapsed();
      if (lastDelta !== undefined) maxGap = Math.max(maxGap, now - lastDelta);
      ttft ??= now;
      lastDelta = now;
      clock.advance();
    }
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
    const timeout = clock?.failure();
    if (timeout) return finish("FAILED", timeout);
    if (init.signal?.aborted) return finish("CANCELLED", undefined, "SDK");
    return finish("FAILED", fallback);
  };
  // До границы отправки нет обращения к провайдеру и нечего включать в число попыток.
  init.signal?.throwIfAborted();
  clock = requestClock(init.signal, body?.stream !== false, retryUntil);
  if (clock.expired) throw new DOMException("Model execution deadline reached", "TimeoutError");
  let response;
  try {
    const pending = send(input, clock.managed ? { ...init, signal: clock.signal, timeout: false } : init);
    // Диагностический callback выполняется параллельно с transport. EOF и измерение
    // не удерживаются диагностикой, а незаписанная часть остаётся недоступной.
    if (target) void Promise.resolve().then(() => publishModelInputSnapshot(target, key, revision, ref, phase, kind, occurredAt, body, init.headers)).catch(() => {});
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
  // Отмена должна остановить ожидание даже между двумя вызовами pull.
  // При одновременных cancel и EOF фиксируем только первый исход.
  let cancelled = false;
  const stream = new ReadableStream({
    start(controller) {
      const abort = () => {
        if (sent || cancelled) return;
        cancelled = true;
        const reason = clock.signal.reason;
        void reader.cancel(reason).catch(() => {});
        interrupted("STREAM_CLOSED").then(() => controller.error(reason), error => controller.error(error));
      };
      const clearClock = clock.close;
      clock.close = () => {
        clearClock();
        clock.signal?.removeEventListener("abort", abort);
      };
      if (clock.signal?.aborted) abort();
      else clock.signal?.addEventListener("abort", abort, {once: true});
    },
    async pull(controller) {
      try {
        const {done,value} = await reader.read();
        if (cancelled) return;
        if (done) {
          if (pending.trim()) malformed = true;
          if (terminal && !malformed && !providerFailed) await finish("COMPLETED");
          else await interrupted(malformed ? "STREAM_INVALID" : "STREAM_CLOSED");
          controller.close(); return;
        }
        observe(value);
        controller.enqueue(value);
      } catch (error) {
        if (cancelled) return;
        void reader.cancel().catch(() => {});
        await interrupted("STREAM_CLOSED");
        controller.error(error);
      }
    },
    async cancel(reason) {
      cancelled = true;
      const report = providerFailed || clock.signal?.aborted ? interrupted("UNKNOWN")
        : terminal && !malformed ? finish("COMPLETED") : finish("CANCELLED", undefined, "CONSUMER");
      await Promise.all([reader.cancel(reason), report]);
    },
  }, { highWaterMark: 0 });
  return new Response(stream, { status: response.status, statusText: response.statusText, headers: response.headers });
}
