// Switchyard Magpie / OpenCode provider plugin host (runs on Bun, or Node 22+ fallback).
// Communicates via newline-delimited JSON-RPC on stdin/stdout.

import { AsyncLocalStorage } from "node:async_hooks";
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import readline from "node:readline";
import { pathToFileURL } from "node:url";

if (!globalThis.Bun) {
  globalThis.Bun = {
    version: "node-compat",
    async $() {
      return {
        exitCode: 1,
        stdout: Buffer.alloc(0),
        stderr: Buffer.from("Bun shell unavailable in Node fallback"),
        text() { return ""; },
        json() { return {}; },
      };
    },
  };
}

const rawFetch = globalThis.fetch.bind(globalThis);
const scopeStorage = new AsyncLocalStorage();

// Automatically attach per-channel proxy on Bun fetch calls if not explicitly specified.
globalThis.fetch = async (input, init) => {
  const scope = scopeStorage.getStore();
  if (scope?.proxy && (typeof input === "string" || input instanceof URL)) {
    const nextInit = init ? { ...init } : {};
    if (nextInit.proxy === undefined) {
      nextInit.proxy = scope.proxy;
    }
    return rawFetch(input, nextInit);
  }
  return rawFetch(input, init);
};

const rpcOut = process.stdout.write.bind(process.stdout);
function sendMsg(obj) {
  rpcOut(JSON.stringify(obj) + "\n");
}

function logEvent(level, message) {
  sendMsg({ event: "log", level, message: String(message ?? "") });
}

const state = {
  baseDir: process.cwd(),
  providers: new Map(), // providerID -> { pkg, dir, hooksList, authHook, configInfo, chatHeadersHooks }
  sessions: new Map(),  // sessionID -> { provider, a, waitMode, proxy, accountKey }
  loaders: new Map(),   // `${accountKey}|${authHash}` -> opts
  inflightFetches: new Map(), // rpcId -> AbortController
  pendingAuthUpdates: new Map(), // accountKey -> latest auth body
};

function currentScope() {
  return scopeStorage.getStore() ?? {};
}

function hashJSON(v) {
  return createHash("sha256").update(JSON.stringify(v ?? null)).digest("hex").slice(0, 16);
}

function readJSONFile(p) {
  try {
    return JSON.parse(fs.readFileSync(p, "utf8"));
  } catch {
    return null;
  }
}

function resolveEntryCandidates(dir) {
  const out = [];
  const add = (rel) => {
    if (typeof rel !== "string" || !rel.trim()) return;
    const p = path.resolve(dir, rel.trim());
    if (fs.existsSync(p) && !out.includes(p)) out.push(p);
  };
  const pick = (x) => (typeof x === "string" ? x : x?.import ?? x?.default);
  const pkg = readJSONFile(path.join(dir, "package.json"));
  if (pkg) {
    const ex = pkg.exports && typeof pkg.exports === "object" && !Array.isArray(pkg.exports) ? pkg.exports : null;
    if (ex) add(pick(ex["./server"]));
    if (pkg.magpie?.main) add(pkg.magpie.main);
    add(pkg.main);
    add("./opencode.mjs");
    add("./index.mjs");
    add("./index.js");
    if (ex) add(pick(ex["."]));
    if (typeof pkg.exports === "string") add(pkg.exports);
  } else {
    add("./opencode.mjs");
    add("./index.mjs");
    add("./index.js");
  }
  return { pkg, candidates: out };
}

function extractPluginFns(mod) {
  const d = mod?.default;
  if (d && typeof d === "object" && ("server" in d || "id" in d || "tui" in d)) {
    return typeof d.server === "function" ? [d.server] : [];
  }
  const seen = new Set();
  const fns = [];
  for (const val of Object.values(mod ?? {})) {
    if (seen.has(val)) continue;
    seen.add(val);
    if (typeof val === "function") fns.push(val);
    else if (val && typeof val === "object" && typeof val.server === "function") fns.push(val.server);
  }
  return fns;
}

function makePluginInput(spec) {
  const dir = spec.dir || state.baseDir;
  return {
    client: {
      auth: {
        async set({ path: p, body } = {}) {
          const s = currentScope();
          if (body && typeof body === "object") {
            s.auth = structuredClone(body);
            if (s.accountKey) {
              state.pendingAuthUpdates.set(s.accountKey, s.auth);
              sendMsg({
                event: "auth_updated",
                provider: p?.id || s.provider || "",
                accountKey: s.accountKey,
                auth: s.auth,
              });
            }
          }
          return { data: true };
        },
      },
      tui: {
        async showToast({ body } = {}) {
          logEvent("info", body?.message || body?.title || "");
          return { data: true };
        },
        async publish() { return { data: true }; },
      },
      app: {
        async log({ body } = {}) {
          logEvent(body?.level || "info", body?.message || "");
          return { data: true };
        },
      },
      config: {
        async get() { return { data: { provider: {} } }; },
      },
      provider: {
        async list() { return { data: { all: [], default: {}, connected: [] } }; },
      },
    },
    project: { id: "switchyard", worktree: dir, vcs: undefined, time: { created: Date.now() } },
    directory: dir,
    worktree: dir,
    experimental_workspace: { register() {} },
    serverUrl: new URL("http://127.0.0.1:4096"),
    $: globalThis.Bun.$,
    magpie: {
      option(provider, key) {
        const opts = currentScope().options ?? spec.options ?? {};
        return Boolean(opts[key]);
      },
      options(provider) {
        return currentScope().options ?? spec.options ?? {};
      },
      load() { return 0; },
      tag() { return 0; },
      usage() { return true; },
      account() { return currentScope().accountKey || ""; },
      cardActions: true,
      askedOnlySearches: true,
      chatSearches: true,
      searchCards: true,
      checkinActionRequired: true,
    },
  };
}

function mapProtocolsFromModel(m, apiNpm) {
  const npm = (m?.api?.npm || apiNpm || "").toLowerCase();
  const also = Array.isArray(m?.also) ? m.also.map((x) => String(x).toLowerCase()) : [];
  const allWire = [npm, ...also];
  const modalsOut = Array.isArray(m?.modalities?.output) ? m.modalities.output : [];
  const kind = String(m?.kind || m?.type || "").toLowerCase();

  let mask = 0;
  if (kind === "video" || modalsOut.includes("video")) {
    mask |= 1 << 5; // ProtocolOpenAIVideo
  }
  if (kind === "image" || (modalsOut.includes("image") && !modalsOut.includes("text"))) {
    mask |= 1 << 4; // ProtocolOpenAIImage
  }
  if (kind === "audio" || kind === "tts" || (modalsOut.includes("audio") && !modalsOut.includes("text"))) {
    mask |= 1 << 9; // ProtocolOpenAIAudio
  }
  if (allWire.some((w) => w.includes("anthropic"))) {
    mask |= 1 << 3; // ProtocolAnthropicMessage
  }
  if (allWire.some((w) => w === "@ai-sdk/openai" || w.includes("responses"))) {
    mask |= 1 << 2; // ProtocolOpenAIResponse
  }
  if (allWire.some((w) => w.includes("openai-compatible") || w.includes("chat")) || mask === 0) {
    mask |= 1 << 1; // ProtocolOpenAIChatCompletion
  }
  return mask;
}

function normalizeModels(modelsObj, defaultNpm) {
  const out = [];
  if (!modelsObj || typeof modelsObj !== "object") return out;
  for (const [id, m] of Object.entries(modelsObj)) {
    if (!id || !m || typeof m !== "object") continue;
    const mid = String(m.id || id).trim();
    if (!mid) continue;
    out.push({
      id: mid,
      name: String(m.name || mid),
      protocols: mapProtocolsFromModel(m, defaultNpm),
      context_length: Number(m?.limit?.context || 0) || 0,
      api_npm: String(m?.api?.npm || defaultNpm || ""),
    });
  }
  out.sort((a, b) => a.id.localeCompare(b.id));
  return out;
}

function serializeMethods(authHook) {
  if (!authHook || !Array.isArray(authHook.methods)) return [];
  return authHook.methods.map((m, idx) => ({
    index: idx,
    type: String(m.type || "api"),
    label: String(m.label || `Method ${idx + 1}`),
    labels: m.labels && typeof m.labels === "object" ? m.labels : undefined,
    placeholder: typeof m.placeholder === "string" ? m.placeholder : undefined,
    keyless: Boolean(m.type === "api" && m.keyless === true && typeof m.authorize === "function"),
    key_asked: Boolean(m.type === "api" && Array.isArray(m.prompts) && m.prompts.some((p) => p?.type === "password") && typeof m.authorize === "function"),
    prompts: Array.isArray(m.prompts)
      ? m.prompts.map((p) => ({
          type: String(p.type || "text"),
          key: String(p.key || ""),
          message: String(p.message || p.key || ""),
          messages: p.messages && typeof p.messages === "object" ? p.messages : undefined,
          placeholder: typeof p.placeholder === "string" ? p.placeholder : undefined,
        }))
      : undefined,
  }));
}

function serializeOptions(authHook) {
  if (!authHook || !Array.isArray(authHook.options)) return [];
  return authHook.options
    .filter((o) => o && typeof o.key === "string" && typeof o.label === "string")
    .map((o) => ({
      key: o.key,
      label: o.label,
      labels: o.labels && typeof o.labels === "object" ? o.labels : undefined,
      description: typeof o.description === "string" ? o.description : undefined,
      descriptions: o.descriptions && typeof o.descriptions === "object" ? o.descriptions : undefined,
      default: Boolean(o.default),
    }));
}

async function handleReload({ baseDir, plugins = [] }) {
  if (baseDir) state.baseDir = baseDir;
  state.providers.clear();
  state.loaders.clear();

  const loaded = [];
  for (const spec of plugins) {
    const pkgDir = spec.dir;
    try {
      const { pkg, candidates } = resolveEntryCandidates(pkgDir);
      if (!candidates.length) {
        throw new Error(`No JS entry file found in ${pkgDir}`);
      }
      let mod = null;
      let fns = [];
      let lastErr = null;
      for (const candidate of candidates) {
        try {
          const imported = await import(`${pathToFileURL(candidate).href}?t=${Date.now()}`);
          const foundFns = extractPluginFns(imported);
          if (foundFns.length > 0) {
            mod = imported;
            fns = foundFns;
            break;
          }
          // Try OpenCode 2.x default { id, setup } if present and v1 not found yet
          if (imported?.default && typeof imported.default.setup === "function") {
            mod = imported;
          }
        } catch (err) {
          lastErr = err;
        }
      }

      if (!fns.length && !mod) {
        throw lastErr || new Error("Plugin exports no supported plugin function");
      }

      const input = makePluginInput(spec);
      const hooksList = [];
      for (const fn of fns) {
        const h = await scopeStorage.run({ provider: "", options: spec.options ?? {} }, () => fn(input, spec.options ?? {}));
        if (h && typeof h === "object") hooksList.push(h);
      }

      const configState = { provider: {} };
      for (const h of hooksList) {
        if (typeof h.config === "function") {
          await scopeStorage.run({ provider: "", options: spec.options ?? {} }, () => h.config(configState));
        }
      }

      const chatHeadersHooks = hooksList
        .map((h) => h["chat.headers"])
        .filter((fn) => typeof fn === "function");

      for (const h of hooksList) {
        const authHook = h.auth;
        if (!authHook || !authHook.provider) continue;
        const pid = String(authHook.provider);
        const pCfg = configState.provider?.[pid] ?? {};
        const defaultNpm = String(pCfg.npm || "@ai-sdk/openai-compatible");
        const baseURL = String(pCfg?.options?.baseURL || "");
        const displayName = String(pCfg.name || pkg?.magpie?.name || pkg?.name || pid);
        const icon = String(authHook.icon || pkg?.magpie?.icon || "");
        state.providers.set(pid, {
          id: pid,
          package: spec.package,
          dir: pkgDir,
          name: displayName,
          icon,
          baseURL,
          defaultNpm,
          configInfo: pCfg,
          hooksList,
          authHook,
          chatHeadersHooks,
          specOptions: spec.options ?? {},
        });
      }
      loaded.push({ package: spec.package });
    } catch (err) {
      loaded.push({ package: spec.package, error: String(err?.message ?? err) });
    }
  }

  const providers = [];
  for (const entry of state.providers.values()) {
    providers.push({
      id: entry.id,
      package: entry.package,
      name: entry.name,
      icon: entry.icon,
      base_url: entry.baseURL,
      methods: serializeMethods(entry.authHook),
      options: serializeOptions(entry.authHook),
      has_usage: typeof entry.authHook.usage === "function",
      has_checkin: typeof entry.authHook.checkin === "function",
      static_models: normalizeModels(entry.configInfo?.models, entry.defaultNpm),
    });
  }
  providers.sort((a, b) => a.id.localeCompare(b.id));
  return { loaded, providers };
}

function getProviderEntry(provider) {
  const entry = state.providers.get(provider);
  if (!entry) throw new Error(`Plugin provider ${JSON.stringify(provider)} is not loaded`);
  return entry;
}

function keptAuthFromCallback(r) {
  if (!r || typeof r !== "object") return null;
  if ("refresh" in r || "key" in r || "access" in r) {
    if (r.type === "success") {
      const copy = { ...r };
      delete copy.type;
      if (typeof copy.key === "string" && !("access" in copy) && !("refresh" in copy)) {
        return { ...copy, type: "api" };
      }
      if (!("refresh" in copy) && typeof copy.access === "string") {
        copy.refresh = "";
      }
      return { ...copy, type: "oauth" };
    }
    return r;
  }
  return null;
}

async function handleAuthorizeStart({ provider, methodIndex = 0, inputs = {}, proxy = "", accountKey = "" }, signal) {
  const entry = getProviderEntry(provider);
  const m = entry.authHook.methods?.[methodIndex];
  if (!m) throw new Error(`No auth method[${methodIndex}] for provider ${provider}`);

  const scope = { provider, accountKey, auth: {}, proxy, options: entry.specOptions };

  if (m.type === "api") {
    if (typeof m.authorize !== "function") {
      const apiKey = String(inputs?.key ?? "").trim();
      if (!apiKey) return { done: false, error: "API Key is required" };
      return { done: true, auth: { type: "api", key: apiKey } };
    }
    const r = await scopeStorage.run(scope, () => m.authorize(inputs ?? {}, { signal }));
    if (r?.type === "failed") return { done: false, error: String(r.error || "Sign-in failed") };
    const auth = keptAuthFromCallback(r);
    if (!auth) return { done: false, error: "Provider did not return valid credentials" };
    return { done: true, auth };
  }

  if (typeof m.authorize !== "function") {
    throw new Error(`OAuth method[${methodIndex}] for provider ${provider} missing authorize()`);
  }
  const arg = Array.isArray(m.prompts) && m.prompts.length > 0 ? (inputs ?? {}) : undefined;
  const a = await scopeStorage.run(scope, () => m.authorize(arg, { signal }));
  if (a?.type === "failed") {
    return { done: false, error: String(a.error || "Sign-in failed") };
  }
  if (typeof a?.callback !== "function") {
    return { done: false, error: `${provider} authorize() returned no callback` };
  }
  const sessionID = randomUUID();
  state.sessions.set(sessionID, {
    provider,
    a,
    waitMode: String(a.method || "code"),
    proxy,
    accountKey,
    options: entry.specOptions,
  });
  return {
    done: false,
    session: sessionID,
    url: String(a.url || ""),
    instructions: String(a.instructions || ""),
    wait_mode: String(a.method || "code"),
  };
}

async function handleAuthorizeComplete({ session, code = "" }, signal) {
  const s = state.sessions.get(session);
  if (!s) throw new Error("Sign-in session expired or not found");
  state.sessions.delete(session);

  let callbackArg = String(code || "").trim();
  if (/^https?:\/\/(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(\/|\?|$)/i.test(callbackArg)) {
    // Deliver pasted localhost callback directly to any ephemeral listener spawned by the plugin in-process.
    await rawFetch(callbackArg, { redirect: "manual" }).catch(() => null);
    try {
      const u = new URL(callbackArg);
      const qCode = u.searchParams.get("code");
      if (qCode) callbackArg = qCode;
    } catch {}
  }

  const scope = { provider: s.provider, accountKey: s.accountKey, auth: {}, proxy: s.proxy, options: s.options };
  const r = await scopeStorage.run(scope, () =>
    s.waitMode === "code" ? s.a.callback(callbackArg, { signal }) : s.a.callback(undefined, { signal }),
  );
  if (!r || r.type !== "success") {
    return { done: false, error: String(r?.error || "Sign-in callback failed") };
  }
  const auth = keptAuthFromCallback(r);
  if (!auth) {
    return { done: false, error: "Provider sign-in succeeded without credentials" };
  }
  return { done: true, auth };
}

async function resolveProviderInfo(entry, authObj, accountKey, proxy) {
  const copy = JSON.parse(JSON.stringify({ id: entry.id, ...(entry.configInfo || {}) }));
  copy.id = entry.id;
  const loaderOpts = await getLoaderOptions(entry, authObj, accountKey, proxy, copy);
  const modelsHook = entry.configInfo?.models && typeof entry.hooksList?.find?.((h) => h.provider?.models)?.provider?.models === "function";
  const hookProvider = entry.hooksList.find((h) => typeof h?.provider?.models === "function")?.provider;
  if (hookProvider && typeof hookProvider.models === "function") {
    const scope = { provider: entry.id, accountKey, auth: structuredClone(authObj || {}), proxy, options: entry.specOptions };
    const listed = await scopeStorage.run(scope, () =>
      hookProvider.models(copy, {
        getAuth: async () => structuredClone(scope.auth),
        client: makePluginInput({ dir: entry.dir, options: entry.specOptions }).client,
      }),
    );
    if (listed && typeof listed === "object") {
      copy.models = listed;
    }
  }
  return { info: copy, loaderOpts };
}

async function getLoaderOptions(entry, authObj, accountKey, proxy, infoCopy) {
  const cacheKey = `${entry.id}|${accountKey}|${proxy}|${hashJSON(authObj)}`;
  if (state.loaders.has(cacheKey)) {
    return state.loaders.get(cacheKey);
  }
  let opts = {};
  if (typeof entry.authHook.loader === "function") {
    const scope = { provider: entry.id, accountKey, auth: structuredClone(authObj || {}), proxy, options: entry.specOptions };
    const pInfo = infoCopy ?? JSON.parse(JSON.stringify({ id: entry.id, ...(entry.configInfo || {}) }));
    opts = (await scopeStorage.run(scope, () => entry.authHook.loader(async () => structuredClone(scope.auth), pInfo))) ?? {};
  }
  if (!opts.apiKey && authObj?.type === "api" && typeof authObj.key === "string") {
    opts = { ...opts, apiKey: authObj.key };
  }
  state.loaders.set(cacheKey, opts);
  return opts;
}

async function handleModels({ provider, accountKey = "", auth = {}, proxy = "" }) {
  const entry = getProviderEntry(provider);
  const { info } = await resolveProviderInfo(entry, auth, accountKey, proxy);
  return { models: normalizeModels(info?.models, entry.defaultNpm) };
}

function parseMaybeDate(v) {
  if (!v) return undefined;
  const d = typeof v === "number" ? new Date(v) : new Date(String(v));
  return Number.isFinite(d.getTime()) ? d.toISOString() : undefined;
}

async function handleUsage({ provider, accountKey = "", auth = {}, proxy = "" }) {
  const entry = getProviderEntry(provider);
  if (typeof entry.authHook.usage !== "function") {
    throw new Error(`Provider ${provider} does not implement auth.usage`);
  }
  const scope = { provider, accountKey, auth: structuredClone(auth || {}), proxy, options: entry.specOptions };
  const pInfo = JSON.parse(JSON.stringify({ id: entry.id, ...(entry.configInfo || {}) }));
  const u = (await scopeStorage.run(scope, () => entry.authHook.usage(async () => structuredClone(scope.auth), pInfo, {}))) ?? {};

  if (u.error) {
    return { error: String(u.error) };
  }

  const parts = [];
  if (u.plan) parts.push(`Plan:${String(u.plan)}`);

  let bestRatio = Infinity;
  let bestRem = 0;
  let bestLimit = null;
  let bestUsed = null;
  let bestCurrency = "CREDITS";
  let bestResetAt;
  let hasWindow = false;
  let allZero = false;

  const windows = Array.isArray(u.windows) ? u.windows : [];
  for (const w of windows) {
    if (!w || typeof w !== "object") continue;
    const name = String(w.name || "win");
    const hasAmountLimit = typeof w.limit === "number" && Number.isFinite(w.limit) && w.limit > 0;
    const hasUsedPct = typeof w.used === "number" && Number.isFinite(w.used);

    let limit = null;
    let used = null;
    let rem = 0;
    let ratio = 1;

    if (hasAmountLimit && typeof w.amount === "number" && Number.isFinite(w.amount)) {
      limit = w.limit;
      used = Math.max(0, w.amount);
      rem = Math.max(0, w.limit - used);
      ratio = Math.min(1, Math.max(0, rem / w.limit));
    } else if (hasUsedPct) {
      limit = 100;
      used = Math.min(100, Math.max(0, w.used));
      rem = Math.max(0, 100 - used);
      ratio = Math.min(1, Math.max(0, rem / 100));
    } else if (typeof w.balance === "number" && Number.isFinite(w.balance)) {
      rem = Math.max(0, w.balance);
      parts.push(`${name}: ${w.balanceText || rem.toFixed(2)}`);
      if (!w.aside && rem <= 0) allZero = true;
      continue;
    } else {
      continue;
    }

    parts.push(`${name} ${Math.round(ratio * 100)}%`);
    if (w.aside) continue;

    if (!hasWindow || ratio < bestRatio) {
      hasWindow = true;
      bestRatio = ratio;
      bestRem = rem;
      bestLimit = limit;
      bestUsed = used;
      bestCurrency = String(w.unit || (hasAmountLimit ? "CREDITS" : "%")).toUpperCase() === "USD" ? "USD" : "CREDITS";
      bestResetAt = parseMaybeDate(w.resetsAt);
    }
  }

  if (typeof u.balance === "number" && Number.isFinite(u.balance)) {
    const bal = Math.max(0, u.balance);
    parts.push(`Wallet $${bal.toFixed(2)}`);
    if (!hasWindow) {
      bestRem = bal;
      bestCurrency = "USD";
      hasWindow = true;
    }
  }

  if (!hasWindow && typeof u.error !== "string") {
    return {
      remaining: allZero ? 0 : 0,
      currency: "CREDITS",
      detail: parts.join(" · "),
      user: String(u.user || ""),
      exhausted: allZero,
    };
  }

  return {
    remaining: Math.max(0, bestRem),
    ...(bestLimit !== null ? { limit: bestLimit } : {}),
    ...(bestUsed !== null ? { used: bestUsed } : {}),
    currency: bestCurrency,
    ...(bestResetAt ? { reset_at: bestResetAt } : {}),
    detail: parts.join(" · "),
    user: String(u.user || ""),
    exhausted: hasWindow && bestRem <= 1e-9,
  };
}

async function handleCheckin({ provider, accountKey = "", auth = {}, proxy = "" }) {
  const entry = getProviderEntry(provider);
  if (typeof entry.authHook.checkin !== "function") {
    return { ok: false, message: `Provider ${provider} has no daily check-in` };
  }
  const scope = { provider, accountKey, auth: structuredClone(auth || {}), proxy, options: entry.specOptions };
  const pInfo = JSON.parse(JSON.stringify({ id: entry.id, ...(entry.configInfo || {}) }));
  const r = (await scopeStorage.run(scope, () => entry.authHook.checkin(async () => structuredClone(scope.auth), pInfo))) ?? {};
  const status = String(r.status || (r.ok === false ? "failed" : "ok"));
  return {
    ok: status !== "failed" && status !== "action_required" && r.ok !== false,
    message: String(r.message || r.said || status),
  };
}

async function handlePrepareRequest({ provider, accountKey = "", auth = {}, proxy = "", model = "", npm = "", headers = {} }) {
  const entry = getProviderEntry(provider);
  const scope = { provider, accountKey, auth: structuredClone(auth || {}), proxy, options: entry.specOptions };
  const pInfo = JSON.parse(JSON.stringify({ id: entry.id, ...(entry.configInfo || {}) }));
  const opts = await getLoaderOptions(entry, auth, accountKey, proxy, pInfo);

  const outHeaders = { ...(opts.headers ?? {}) };
  for (const fn of entry.chatHeadersHooks) {
    const out = { headers: {} };
    await scopeStorage.run(scope, () =>
      fn(
        {
          sessionID: "",
          agent: "build",
          model: { id: model, providerID: provider, api: { id: model, npm: npm || entry.defaultNpm } },
          provider: { source: "custom", info: pInfo, options: opts },
          message: { id: "", sessionID: "", role: "user", time: { created: Date.now() }, agent: "build", model: { providerID: provider, modelID: model } },
        },
        out,
      ),
    ).catch((e) => logEvent("warn", `chat.headers error: ${e?.message ?? e}`));
    for (const [k, v] of Object.entries(out.headers || {})) {
      if (v != null) outHeaders[k] = String(v);
    }
  }

  return {
    custom_fetch: typeof opts.fetch === "function",
    base_url: String(opts.baseURL || entry.baseURL || ""),
    api_key: String(opts.apiKey || ""),
    headers: outHeaders,
  };
}

async function handleFetch(id, params) {
  const { provider, accountKey = "", auth = {}, proxy = "", method = "POST", url, headers = {}, bodyBase64 = "" } = params;
  const entry = getProviderEntry(provider);
  const ctl = new AbortController();
  state.inflightFetches.set(id, ctl);

  try {
    const scope = { provider, accountKey, auth: structuredClone(auth || {}), proxy, options: entry.specOptions };
    const pInfo = JSON.parse(JSON.stringify({ id: entry.id, ...(entry.configInfo || {}) }));
    const opts = await getLoaderOptions(entry, auth, accountKey, proxy, pInfo);
    const f = typeof opts.fetch === "function" ? opts.fetch : globalThis.fetch;

    const h = new Headers();
    for (const [k, v] of Object.entries(headers || {})) {
      if (v != null) h.set(k, String(v));
    }

    const reqInit = {
      method,
      headers: h,
      signal: ctl.signal,
    };
    if (bodyBase64 && method !== "GET" && method !== "HEAD") {
      reqInit.body = Buffer.from(bodyBase64, "base64");
    }

    const res = await scopeStorage.run(scope, () => f(url, reqInit));
    const respHeaders = {};
    res.headers.forEach((v, k) => {
      respHeaders[k] = v;
    });
    sendMsg({ id, event: "head", status: res.status, headers: respHeaders });

    if (res.body) {
      const reader = res.body.getReader();
      try {
        while (true) {
          const { done, value } = await reader.read();
          if (done) break;
          if (value && value.byteLength > 0) {
            sendMsg({ id, event: "chunk", data: Buffer.from(value).toString("base64") });
          }
        }
      } finally {
        reader.releaseLock();
      }
    }
    sendMsg({ id, result: null });
  } catch (err) {
    if (!ctl.signal.aborted) {
      sendMsg({ id, error: { message: String(err?.message ?? err) } });
    }
  } finally {
    state.inflightFetches.delete(id);
  }
}

const rpcHandlers = {
  reload: handleReload,
  authorize_start: handleAuthorizeStart,
  authorize_complete: handleAuthorizeComplete,
  models: handleModels,
  usage: handleUsage,
  checkin: handleCheckin,
  prepare_request: handlePrepareRequest,
};

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
rl.on("line", (line) => {
  if (!line.trim()) return;
  let msg;
  try {
    msg = JSON.parse(line);
  } catch {
    return;
  }

  if (msg.method === "abort") {
    const ctl = state.inflightFetches.get(msg.params?.id);
    if (ctl) ctl.abort();
    return;
  }
  if (msg.method === "fetch") {
    void handleFetch(msg.id, msg.params ?? {});
    return;
  }

  const handler = rpcHandlers[msg.method];
  if (!handler) {
    sendMsg({ id: msg.id, error: { message: `unknown method ${msg.method}` } });
    return;
  }

  const ctl = new AbortController();
  Promise.resolve()
    .then(() => handler(msg.params ?? {}, ctl.signal))
    .then(
      (result) => sendMsg({ id: msg.id, result: result ?? null }),
      (err) => sendMsg({ id: msg.id, error: { message: String(err?.message ?? err) } }),
    );
});
rl.on("close", () => process.exit(0));
