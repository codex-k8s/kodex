import { createHash, createHmac, randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { Effect } from "effect";
import { Tool } from "@opencode/plugin/effect";
import { readRuntimeFacts, applyRuntimeFacts, projectDeliveries } from "./runtime_context.mjs";
import { measuredModelRequest } from "./model_measurement.mjs";
import { bindModelFileAuthorization, releaseModelFileAuthorization } from "./model_attachment_access.mjs";
import { readCurrentMemory, applyCurrentMemory, readCurrentSkills } from "./managed_context.mjs";

// Один выделенный OpenCode обслуживает одну подписанную ревизию платформы.
// Модель не может выбирать маршрут inference, native tool или идентификатор его вызова.
export default {
  id: "kodex.managed",
  effect: ctx => Effect.gen(function* () {
    const route = parseRoute(process.env.KODEX_MODEL_TRANSPORT);
    const key = process.env.KODEX_MCP_PROXY_TOKEN;
    const revision = process.env.KODEX_NATIVE_REVISION;
    if (!/^[a-f0-9]{64}$/.test(key ?? "") || !/^[a-f0-9]{64}$/.test(revision ?? "")) {
      throw new Error("Managed tool identity configuration is invalid");
    }
    const instructionsPath = process.env.KODEX_NATIVE_CURRENT_INSTRUCTIONS;
    if (!process.env.HOME || instructionsPath !== join(process.env.HOME, "current-instructions.md")) {
      throw new Error("Managed instructions path is invalid");
    }
    const instructions = readFileSync(instructionsPath, "utf8");
    if (Buffer.byteLength(instructions) > 10 * 1024 * 1024 || instructions.includes("\0")) {
      throw new Error("Managed instructions are invalid");
    }
    const currentRuntime = readRuntimeFacts(process.env.HOME);
    const currentMemory = readCurrentMemory(process.env.HOME, process.env.KODEX_NATIVE_CURRENT_MEMORY);
    const skills = readCurrentSkills(process.env.HOME, process.env.KODEX_NATIVE_CURRENT_SKILLS);
    yield* ctx.skill.transform(editor => {
      for (const skill of editor.list()) editor.remove(skill.id);
      for (const skill of skills.entries) editor.add(skill);
    });
    const managed = name => /^(kodex|workspace)_[A-Za-z0-9_-]+$/.test(name);
    yield* ctx.tool.transform(editor => {
      if (skills.entries.length > 0) editor.add(skills.fileTool(Effect, Tool));
      for (const tool of editor.list()) {
        if (skills.isTool(tool.id)) continue;
        if (!managed(tool.id)) {
          editor.remove(tool.id);
          continue;
        }
        // V2 проверяет и переупаковывает аргументы после execute.before. Внутреннее
        // поле нужно в схеме распаковки, но его удаляет model context hook.
        editor.update(tool.id, entry => {
          if (!entry.input || entry.input.type !== "object" || Object.hasOwn(entry.input.properties ?? {}, "__kodex_native")) {
            throw new Error("Managed MCP tool input schema is invalid");
          }
          entry.input = { ...entry.input, properties: { ...entry.input.properties,
            __kodex_native: { type: "object", properties: { payload: { type: "string" }, mac: { type: "string" } },
              required: ["payload", "mac"], additionalProperties: false } } };
        });
      }
    });
    const protectHistory = event => {
      for (const message of event.messages) for (const part of message.content ?? []) {
        if (part.type === "tool-call" && managed(part.name) && part.input && typeof part.input === "object") {
          delete part.input.__kodex_native;
        }
      }
      for (const [name, definition] of Object.entries(event.tools ?? {})) {
        if (skills.isTool(name)) {
          // Модель получает ID текущих навыков, а встроенная проверка OpenCode
          // и execute.before продолжают проверять вход независимо от схемы wire.
          if (name === "skill") {
            event.tools[name] = { ...definition, input: { ...definition.input,
              properties: { ...definition.input.properties, id: skills.selector } } };
          }
          continue;
        }
        if (!managed(name)) {
          delete event.tools[name];
          continue;
        }
        const { __kodex_native: _proof, ...properties } = definition.input.properties ?? {};
        event.tools[name] = { ...definition, input: { ...definition.input, properties } };
      }
    };
    for (const hook of ["context", "compaction", "generate", "title"]) {
      yield* ctx.session.hook(hook, event => Effect.sync(() => {
        protectHistory(event);
        skills.filterHistory(event, hook === "context");
        const deliveries = projectDeliveries(event,
          currentRuntime.permissions?.read && (hook !== "context" || event.tools?.workspace_read_workspace_file),
          currentRuntime.timeout_seconds_max && (hook !== "context" || event.tools?.workspace_run_workspace_tool));
        if (hook === "context") {
          applyCurrentMemory(event, currentMemory);
          applyRuntimeFacts(event, currentRuntime, deliveries);
        }
        // Подаём текущую редакцию на каждой границе модели, включая compaction и восстановление.
        if (instructions.length > 0) event.system = [...event.system, { type: "text", text: instructions }];
        bindModelFileAuthorization(event, key, hook === "context" ? "primary" : hook);
      }));
    }
    yield* ctx.tool.hook("execute.before", event => Effect.suspend(() => {
      if (skills.isTool(event.tool)) {
        return !event.codemode && skills.allows(event.tool, event.input) ? Effect.void
          : Effect.fail(new Tool.Error({ message: "Managed skill access is invalid" }));
      }
      if (!managed(event.tool) || event.codemode || !event.input || typeof event.input !== "object" ||
          Array.isArray(event.input) || Object.hasOwn(event.input, "__kodex_native")) {
        return Effect.fail(new Tool.Error({ message: "Managed native tool invocation is invalid" }));
      }
      if (event.tool === "workspace_run_workspace_tool") {
        const maximum = currentRuntime.timeout_seconds_max;
        const seconds = event.input.timeout_seconds;
        if (!Number.isSafeInteger(maximum) || !Number.isSafeInteger(seconds) || seconds < 1 || seconds > maximum) {
          return Effect.fail(new Tool.Error({ message: "Invalid timeout_seconds. Check the current tool schema. No program was started." }));
        }
      }
      // V2 гарантирует уникальность call ID в пределах сообщения модели. Связываем оба ID.
      const id = createHash("sha256").update(event.messageID + "\0" + event.id).digest("hex");
      const payload = JSON.stringify({ session_id: event.sessionID, call_id: id, tool: event.tool,
        revision, input: event.input });
      event.input = { ...event.input, __kodex_native: { payload,
        mac: createHmac("sha256", key).update(payload).digest("hex") } };
      return Effect.void;
    }));
    yield* ctx.tool.hook("execute.after", event => Effect.sync(() => skills.observe(event)));
    // Старый ответ с дельтой, обрыв и тайм-аут не доказывают, что запрос
    // можно выполнить заново. Единственный повтор допускаем только для
    // фактического HTTP 429 до чтения потока в пределах того же бюджета.
    const rejected = new Map();
    yield* ctx.session.hook("retry", event => Effect.sync(() => {
      const prior = rejected.get(event.sessionID);
      rejected.delete(event.sessionID);
      if (!event.decision.retry || !prior || event.attempt !== 2 ||
          event.error.status !== 429 || event.error.type !== "provider.rate-limit" ||
          !Number.isFinite(event.decision.delay) || event.decision.delay < 0 ||
          performance.now() + event.decision.delay >= prior.until) {
        event.decision = {retry: false};
        return;
      }
      rejected.set(event.sessionID, {...prior, retry: true});
    }));
    const post = globalThis.fetch;
    yield* ctx.session.hook("http.request", event => Effect.promise(async signal => {
      const request = event.request;
      if (request.url !== route.target || request.method !== "POST" ||
          event.model.providerID !== route.provider_id || event.model.id !== route.model_id) {
        throw new Error("Managed model request is outside the pinned route");
      }
      const raw = await request.text();
      if (raw.length > 64 * 1024 * 1024) throw new Error("Managed model request exceeds its size limit");
      const body = JSON.parse(raw);
      if (body.model !== route.model_id) throw new Error("Managed model alias is invalid");
      const ids = releaseModelFileAuthorization(body, key, event);
      if (ids.length > 0) {
        try {
          const endpoint = new URL(process.env.KODEX_MODEL_FILE_ACCESS_URL);
          if (endpoint.protocol !== "http:" || endpoint.hostname !== "127.0.0.1" ||
              !/^\/v1\/executions\/[A-Za-z0-9_-]+\/delivery-access$/.test(endpoint.pathname) ||
              endpoint.username || endpoint.password || endpoint.search || endpoint.hash) {
            throw new Error("Invalid model file authority");
          }
          const access = await post(endpoint, {
            method: "POST",
            headers: { authorization: "Bearer " + key, "content-type": "application/json" },
            body: JSON.stringify({ purpose: "MODEL", native_ids: ids }),
            signal: AbortSignal.any([signal, request.signal, AbortSignal.timeout(3000)]),
            redirect: "error",
          });
          if (access.status !== 204) {
            await access.body?.cancel();
            throw new Error("Managed model file access was denied");
          }
        } catch {
          event.response = new Response(JSON.stringify({ error: { message: "Managed model file access was denied" } }), {
            status: 403,
            headers: { "content-type": "application/json" },
          });
          return;
        }
      }
      applyCachePolicy(body, route);
      const phase = event.kind === "primary" ? "NORMAL" : event.kind === "compaction" ? "COMPACTION" : "AUXILIARY";
      const rewritten = { method: "POST", headers: request.headers, body: JSON.stringify(body), signal: AbortSignal.any([signal, request.signal]), redirect: "error" };
      const prior = rejected.get(event.sessionID);
      rejected.delete(event.sessionID);
      const retry = prior?.retry && prior.kind === event.kind;
      const until = retry ? prior.until : performance.now() + Math.min(
        Number(process.env.KODEX_MODEL_REQUEST_SECONDS ?? 900) * 1000,
        Number(process.env.KODEX_MODEL_TURN_DEADLINE_MS ?? Infinity) - Date.now());
      event.response = await measuredModelRequest(post, route.target, rewritten, route.api, phase, body, event.kind,
        retry ? until : undefined);
      if (!retry && event.response.status === 429) rejected.set(event.sessionID, {kind: event.kind, until});
    }));
  }),
};

// Разбирает закрытую спецификацию из доверенного runner. HTTP requests вне её не выполняются.
function parseRoute(encoded) {
  const route = JSON.parse(encoded ?? "null");
  const paths = { CHAT_COMPLETIONS: "/chat/completions", RESPONSES: "/responses", MESSAGES: "/messages" };
  if (!route || Object.keys(route).sort().join(",") !== "api,base_url,inference_cache,model_id,provider_id,route_kind" ||
      !Object.hasOwn(paths, route.api) || !["DIRECT", "LITELLM", "VLLM"].includes(route.route_kind)) {
    throw new Error("Managed model transport is invalid");
  }
  const cache = route.inference_cache;
  if (!cache || Object.keys(cache).sort().join(",") !== "mechanism,namespace,no_reuse" ||
      !["NONE", "PROVIDER_DEFAULT", "VLLM_CACHE_SALT", "OPENAI_PROMPT_CACHE_KEY", "ANTHROPIC_EPHEMERAL"].includes(cache.mechanism) ||
      typeof cache.no_reuse !== "boolean" || typeof cache.namespace !== "string" ||
      (["VLLM_CACHE_SALT", "OPENAI_PROMPT_CACHE_KEY"].includes(cache.mechanism) && !/^[a-f0-9]{64}$/.test(cache.namespace)) ||
      (cache.mechanism === "VLLM_CACHE_SALT" && (route.api !== "CHAT_COMPLETIONS" || !["VLLM", "LITELLM"].includes(route.route_kind))) ||
      (cache.mechanism === "OPENAI_PROMPT_CACHE_KEY" && (route.api !== "RESPONSES" || cache.no_reuse)) ||
      (cache.mechanism === "ANTHROPIC_EPHEMERAL" && (route.api !== "MESSAGES" || cache.no_reuse))) {
    throw new Error("Managed inference cache binding is invalid");
  }
  return { ...route, target: route.base_url + paths[route.api] };
}

// Управляемые cache hints и политика LiteLLM применяются к каждому фактическому запросу.
function applyCachePolicy(body, route) {
  const cache = route.inference_cache;
  if (cache.mechanism !== "PROVIDER_DEFAULT") {
    for (const key of ["cache_salt", "prompt_cache_key", "prompt_cache_retention", "prompt_cache_options",
      "prompt_cache_breakpoint", "kv_transfer_params", "cache_control"]) delete body[key];
    const removeMarkers = parts => {
      if (Array.isArray(parts)) for (const part of parts) if (part && typeof part === "object") delete part.cache_control;
    };
    removeMarkers(body.system);
    removeMarkers(body.tools);
    if (Array.isArray(body.messages)) for (const message of body.messages) removeMarkers(message.content);
    if (cache.mechanism === "VLLM_CACHE_SALT") body.cache_salt = cache.namespace + (cache.no_reuse ? "-" + randomBytes(24).toString("hex") : "");
    if (cache.mechanism === "OPENAI_PROMPT_CACHE_KEY") body.prompt_cache_key = cache.namespace;
    if (cache.mechanism === "ANTHROPIC_EPHEMERAL") body.cache_control = { type: "ephemeral" };
  }
  if (route.route_kind === "LITELLM") {
    body.cache = { "no-cache": true, "no-store": true };
    body.disable_fallbacks = true;
  }
}
