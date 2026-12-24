import assert from "node:assert/strict";
import test from "node:test";
import { measuredModelRequest } from "./model_measurement.mjs";

// Внешняя модель заменена контролируемым fetch только для проверки границ wrapper.
// Отдельный native harness проверяет этот же hook внутри настоящего pinned OpenCode.
async function fixture(api, send, run, snapshot, limits = {}) {
  const keys = ["KODEX_MODEL_MEASUREMENT_URL", "KODEX_MCP_PROXY_TOKEN", "KODEX_NATIVE_REVISION", "KODEX_MODEL_REQUEST_SECONDS"];
  const previous = Object.fromEntries(keys.map(key => [key, process.env[key]])), previousFetch = globalThis.fetch;
  const reports = [];
  const paths = { CHAT_COMPLETIONS: "/chat/completions", RESPONSES: "/responses", MESSAGES: "/messages" };
  process.env.KODEX_MODEL_MEASUREMENT_URL = "http://127.0.0.1:19001/model-measurements";
  process.env.KODEX_MCP_PROXY_TOKEN = "a".repeat(64);
  process.env.KODEX_NATIVE_REVISION = "b".repeat(64);
  if (limits.seconds === undefined) delete process.env.KODEX_MODEL_REQUEST_SECONDS;
  else process.env.KODEX_MODEL_REQUEST_SECONDS = String(limits.seconds);
  globalThis.fetch = async (url, init) => {
    if (new URL(url).pathname === "/model-inputs" && snapshot) return snapshot.handle(init);
    assert.equal(String(url), process.env.KODEX_MODEL_MEASUREMENT_URL);
    assert.equal(init.headers.Authorization, "Bearer " + "a".repeat(64));
    reports.push(JSON.parse(init.body));
    return new Response(null, { status: 204 });
  };
  try {
    const request = () => measuredModelRequest(send, "https://model.example.invalid/v1" + paths[api],
      { method: "POST", headers: new Headers(), body: JSON.stringify({ model: "tiny", stream: true }), signal: limits.signal }, api, "COMPACTION", snapshot?.body, snapshot ? "compaction" : undefined);
    await run(request,reports);
  } finally {
    globalThis.fetch = previousFetch;
    for (const key of keys) {
      if (previous[key] === undefined) delete process.env[key]; else process.env[key] = previous[key];
    }
  }
}

for (const [api, first, final] of [
  ["CHAT_COMPLETIONS", {choices:[{delta:{content:"synthetic"}}]}, "[DONE]"],
  ["RESPONSES", {type:"response.function_call_arguments.delta",delta:"{}"}, JSON.stringify({type:"response.completed"})],
  ["MESSAGES", {type:"content_block_delta",delta:{partial_json:"{}"}}, JSON.stringify({type:"message_stop"})],
]) test(`измеряет ${api} без изменения bytes, лишнего чтения и служебных headers`, async () => {
  let pulls=0;
  const content = `data: ${JSON.stringify(first)}\n\ndata: ${final}\n\n`;
  const chunks=["data: {}\n\n",content.slice(0,13),content.slice(13)];
  await fixture(api, async (_url,init) => {
    assert.equal(init.headers.has("x-kodex-model-phase"),false);
    return new Response(new ReadableStream({async pull(controller){
      pulls++;
      if (!chunks.length) {controller.close();return;}
      await new Promise(resolve=>setTimeout(resolve,15));
      controller.enqueue(new TextEncoder().encode(chunks.shift()));
    }},{highWaterMark:0}),{headers:{"content-type":"text/event-stream"}});
  },async(request,reports)=>{
    const response=await request();
    await new Promise(resolve=>setTimeout(resolve,20));
    assert.equal(pulls,0);
    assert.equal(await response.text(),"data: {}\n\n"+content);
    assert.equal(reports.length,1);const value=reports[0];
    assert.equal(value.phase,"COMPACTION");assert.equal(value.completeness,"COMPLETE");
    assert.ok(value.ttft_ms>=40);assert.ok(value.duration_ms>=value.ttft_ms);assert.equal(value.usage,undefined);
  });
});

test("отмена и повторный HTTP attempt имеют отдельные квитанции без выдуманного TTFT",async()=>{
 let cancelled=0;
 await fixture("CHAT_COMPLETIONS",async()=>new Response(new ReadableStream({pull(controller){controller.enqueue(new TextEncoder().encode("data: {}\n\n"));},cancel(){cancelled++;}},{highWaterMark:0}),{headers:{"content-type":"text/event-stream"}}),async(request,reports)=>{
  for(let index=0;index<2;index++){const response=await request();const reader=response.body.getReader();await reader.read();await reader.cancel();}
  assert.equal(cancelled,2);assert.equal(reports.length,2);assert.notEqual(reports[0].ref,reports[1].ref);
  for(const value of reports){assert.equal(value.outcome,"CANCELLED");assert.equal(value.completeness,"PARTIAL");assert.equal(value.ttft_ms,undefined);}
 });
});

test("явный отказ внутри Responses сохраняется как ошибка после закрытия потока SDK", async () => {
  const payload = {type: "error", code: "insufficient_quota", message: "synthetic private detail"};
  const content = `event: error\ndata: ${JSON.stringify(payload)}\n\n`;
  await fixture("RESPONSES", async () => new Response(content, {headers: {"content-type": "text/event-stream"}}), async (request, reports) => {
    const reader = (await request()).body.getReader();
    assert.equal(new TextDecoder().decode((await reader.read()).value), content);
    await reader.cancel();
    assert.equal(reports.length, 1);
    assert.equal(reports[0].outcome, "FAILED");
    assert.equal(reports[0].completeness, "PARTIAL");
    assert.ok(!JSON.stringify(reports[0]).includes(payload.message));
  });
});

test("oversized SSE не становится успешным полным измерением и не меняет исходный поток",async()=>{
 const content="data: "+"x".repeat(1048577)+"\n\ndata: [DONE]\n\n";
 await fixture("CHAT_COMPLETIONS",async()=>new Response(content,{headers:{"content-type":"text/event-stream"}}),async(request,reports)=>{
  assert.equal(await(await request()).text(),content);assert.equal(reports.length,1);
  assert.equal(reports[0].outcome,"FAILED");assert.equal(reports[0].completeness,"PARTIAL");assert.equal(reports[0].ttft_ms,undefined);
 });
});

test("диагностика не удерживает терминальный ответ и измерение", {timeout: 2000}, async () => {
  const sink = Promise.withResolvers();
  let captureStarted = false;
  try {
    await fixture("CHAT_COMPLETIONS", async () => new Response("known answer"), async (request, reports) => {
      const response = await request();
      assert.equal(await response.text(), "known answer");
      assert.equal(captureStarted, true);
      assert.equal(reports.length, 1);
    }, {
      body: {messages: [{role: "user", content: "synthetic"}]},
      handle: () => { captureStarted = true; return sink.promise; },
    });
  } finally {
    sink.resolve(new Response(null, {status: 204}));
  }
});

test("у каждой попытки модели собственный срок до конца потока, отмена SDK сохраняется", async t => {
  const timers = [];
  const originalTimeout = AbortSignal.timeout;
  t.mock.method(AbortSignal, "timeout", ms => {
    if (ms !== 7000) return originalTimeout(ms);
    const controller = new AbortController();
    timers.push(controller);
    return controller.signal;
  });
  const caller = new AbortController();
  await fixture("CHAT_COMPLETIONS", async (_url, init) => {
    assert.notEqual(init.signal, caller.signal);
    assert.equal(init.signal.aborted, false);
    return new Response(new ReadableStream({
      start(controller) {
        init.signal.addEventListener("abort", () => controller.error(init.signal.reason), { once: true });
      },
    }, { highWaterMark: 0 }), { headers: { "content-type": "text/event-stream" } });
  }, async (request, reports) => {
    const first = await request();
    assert.equal(timers.length, 1);
    timers[0].abort(new DOMException("Deadline expired", "TimeoutError"));
    await assert.rejects(first.text(), { name: "TimeoutError" });
    assert.equal(caller.signal.aborted, false);
    const retry = await request();
    assert.equal(timers.length, 2);
    caller.abort();
    await assert.rejects(retry.text(), { name: "AbortError" });
    assert.deepEqual(reports.map(item => item.outcome), ["FAILED", "CANCELLED"]);
    assert.notEqual(reports[0].ref, reports[1].ref);
  }, undefined, { seconds: 7, signal: caller.signal });
});

test("без ограничения используется исходный сигнал, неверный срок исключает отправку", async () => {
  const caller = new AbortController();
  await fixture("CHAT_COMPLETIONS", async (_url, init) => {
    assert.equal(init.signal, caller.signal);
    assert.equal(init.timeout, undefined);
    return new Response(null, { status: 204 });
  }, async request => { await request(); }, undefined, { signal: caller.signal });
  for (const seconds of [0, 4, "5.5", 604801]) {
    let calls = 0;
    await fixture("CHAT_COMPLETIONS", async () => { calls++; }, async (request, reports) => {
      await assert.rejects(request(), /timeout is invalid/);
      assert.equal(calls, 0);
      assert.equal(reports[0].outcome, "FAILED");
    }, undefined, { seconds });
  }
});

test("явный срок до семи суток охватывает ответ модели и длительное ожидание первого фрагмента", async t => {
  const deadlines = [];
  const original = AbortSignal.timeout;
  t.mock.method(AbortSignal, "timeout", ms => {
    if (ms === 5000) return original(ms);
    deadlines.push(ms);
    return new AbortController().signal;
  });
  let elapsed = 0;
  t.mock.method(performance, "now", () => elapsed);
  for (const seconds of [14401, 172800, 604800]) {
    elapsed = 0;
    await fixture("CHAT_COMPLETIONS", async (_url, init) => {
      assert.equal(init.timeout, false);
      assert.equal(init.signal.aborted, false);
      assert.equal(deadlines.at(-1), seconds * 1000);
      elapsed = seconds * 1000 - 1;
      const body = 'data: {"choices":[{"delta":{"content":"ok"}}]}\n\ndata: [DONE]\n\n';
      return new Response(body, { headers: { "content-type": "text/event-stream" } });
    }, async (request, reports) => {
      const response = await request();
      await response.text();
      assert.equal(reports.length, 1);
      assert.equal(reports[0].duration_ms, seconds * 1000 - 1);
      assert.equal(reports[0].ttft_ms, seconds * 1000 - 1);
      assert.equal(reports[0].completeness, "COMPLETE");
    }, undefined, { seconds });
  }
});

for (const [status, failure] of [[401,"AUTH"],[403,"AUTH"],[429,"RATE_LIMIT"],[400,"REQUEST"],[500,"SERVER"],[504,"TIMEOUT"]]) {
  test(`записывает только категорию HTTP ${status} и не повторяет запрос`, async () => {
    let calls = 0;
    await fixture("RESPONSES", async () => {
      calls++;
      return new Response("PRIVATE_BODY", { status, headers: { "X-Test": "PRIVATE_HEADER" } });
    }, async (request, reports) => {
      const response = await request();
      assert.equal(await response.text(), "PRIVATE_BODY");
      assert.equal(calls, 1);
      assert.equal(reports.length, 1);
      assert.equal(reports[0].failure, failure);
      assert.equal(reports[0].outcome, "FAILED");
      assert.doesNotMatch(JSON.stringify(reports), /PRIVATE_|https?:|example\.invalid/);
    });
  });
}

test("обрыв после генерации отличается от недоступного транспорта и отмены", async () => {
  const part = 'data: {"type":"response.output_text.delta","delta":"PRIVATE_DELTA"}\n\n';
  let calls = 0;
  await fixture("RESPONSES", async () => {
    if (++calls === 1) throw new Error("PRIVATE_TRANSPORT");
    return new Response(part,{headers:{"Content-Type":"text/event-stream"}});
  }, async (request, reports) => {
    await assert.rejects(request());
    assert.equal(await (await request()).text(),part);
    assert.deepEqual(reports.map(item=>item.failure),["TRANSPORT","STREAM_CLOSED"]);
    assert.equal(reports[0].ttft_ms,undefined);
    assert.notEqual(reports[1].ttft_ms,undefined);
    assert.doesNotMatch(JSON.stringify(reports), /PRIVATE_/);
  });
});

for (const [status, payload, failure] of [
  [204, null, "STREAM_CLOSED"],
  [200, "PRIVATE_NOT_AN_EVENT_STREAM", "STREAM_INVALID"],
]) test(`не выдаёт HTTP ${status} без запрошенного SSE за завершившийся поток`, async () => {
  await fixture("RESPONSES", async () => new Response(payload, {status}), async (request, reports) => {
    const response = await request();
    assert.equal(response.status, status);
    assert.equal(await response.text(), payload ?? "");
    assert.equal(reports.length, 1);
    assert.equal(reports[0].outcome, "FAILED");
    assert.equal(reports[0].failure, failure);
    assert.doesNotMatch(JSON.stringify(reports), /PRIVATE_|https?:|example\.invalid/);
  }, {body: {stream: true}, handle: async () => new Response(null, {status: 204})});
});
