// @ts-nocheck -- standalone Bun acceptance script; the repo ships no TS toolchain.
// Pi cross-process acceptance smoke.
//
// Prerequisites:
//   just build-daemon
//   bun scripts/acceptance/pi-restart-smoke.ts
//
// The script uses an isolated PI_CODING_AGENT_DIR with a local
// OpenAI-compatible fake model, so it needs no external credentials.
// It verifies native JSONL persistence, SIGKILL reconcile, resume with
// --session-id, lease metadata removal and permanent lock re-acquisition.
import { mkdtempSync, mkdirSync, writeFileSync, existsSync, readdirSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

function fail(msg: string): never {
  console.error("FAIL:", msg);
  globalThis.process.exit(1);
}
function assert(cond: any, msg: string) {
  if (!cond) fail(msg);
  console.log("OK:", msg);
}
function sleep(ms: number) {
  return new Promise((r) => setTimeout(r, ms));
}
function freePort(): Promise<number> {
  return new Promise((resolve) => {
    const srv = globalThis.Bun.listen({ hostname: "127.0.0.1", port: 0, socket: { data() {} } });
    const port = srv.port;
    srv.stop(true);
    resolve(port);
  });
}
async function waitHealth(base: string, ms = 8000) {
  const deadline = Date.now() + ms;
  while (Date.now() < deadline) {
    try {
      const r = await fetch(base + "/healthz");
      if (r.ok) return;
    } catch (e) { void e; }
    await sleep(100);
  }
  fail("daemon health timeout " + base);
}
async function api(base: string, path: string, init?: RequestInit) {
  const r = await fetch(base + path, {
    ...init,
    headers: { "Content-Type": "application/json", ...(init?.headers || {}) },
  });
  const text = await r.text();
  let data: any = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = text; }
  return { status: r.status, data, text };
}
async function waitFor<T>(fn: () => Promise<T | null | undefined> | T | null | undefined, ms: number, label: string): Promise<T> {
  const deadline = Date.now() + ms;
  while (Date.now() < deadline) {
    const v = await fn();
    if (v) return v as T;
    await sleep(150);
  }
  fail("timeout waiting for " + label);
}

const repoRoot = join(import.meta.dir, "..", "..");
const daemonBin = join(repoRoot, "bin", "amated");
if (!existsSync(daemonBin)) fail(`missing ${daemonBin}; run: just build-daemon`);

const root = mkdtempSync(join(tmpdir(), "amate-node8-"));
const dataDir = join(root, "data");
const cwd = join(root, "cwd");
const agentDir = join(root, "agent");
mkdirSync(dataDir, { recursive: true });
mkdirSync(cwd, { recursive: true });
mkdirSync(agentDir, { recursive: true });
console.log("root:", root);

const modelServer = globalThis.Bun.serve({
  hostname: "127.0.0.1",
  port: 0,
  async fetch(req) {
    const url = new URL(req.url);
    if (!url.pathname.endsWith("/chat/completions")) {
      return new Response(JSON.stringify({ data: [] }), { headers: { "Content-Type": "application/json" } });
    }
    await req.text();
    const created = Math.floor(Date.now() / 1000);
    const mk = (delta: any, finish: string | null) =>
      `data: ${JSON.stringify({ id: "chatcmpl-node8", object: "chat.completion.chunk", created, model: "test-model", choices: [{ index: 0, delta, finish_reason: finish }] })}\n\n`;
    const body =
      mk({ role: "assistant", content: "MODEL-CONFIRMED-node8" }, null) +
      mk({}, "stop") +
      "data: [DONE]\n\n";
    return new Response(body, { headers: { "Content-Type": "text/event-stream" } });
  },
});
const modelBase = `http://127.0.0.1:${modelServer.port}/v1`;
writeFileSync(join(agentDir, "models.json"), JSON.stringify({
  providers: {
    "local-test": {
      baseUrl: modelBase,
      api: "openai-completions",
      apiKey: "local-test",
      models: [{ id: "test-model", name: "Test Model" }],
    },
  },
}, null, 2));
writeFileSync(join(agentDir, "settings.json"), JSON.stringify({
  defaultProvider: "local-test",
  defaultModel: "test-model",
}));
console.log("modelBase:", modelBase);

const env = { ...globalThis.process.env, PI_CODING_AGENT_DIR: agentDir };
const logPath = join(root, "daemon.log");
writeFileSync(logPath, "");

function startDaemon(port: number) {
  return globalThis.Bun.spawn([daemonBin, "--addr", `127.0.0.1:${port}`, "--data-dir", dataDir], {
    cwd,
    env,
    stdout: "pipe",
    stderr: "pipe",
  });
}
async function collect(proc: any, label: string) {
  try {
    const out = await new Response(proc.stdout).text();
    const err = await new Response(proc.stderr).text();
    if (out || err) writeFileSync(logPath, readFileSync(logPath, "utf8") + `\n[${label}]\n${out}${err}`);
  } catch (e) { void e; }
}

const port1 = await freePort();
const base1 = `http://127.0.0.1:${port1}`;
const d1 = startDaemon(port1);
await waitHealth(base1);
console.log("daemon1 pid:", d1.pid, "port:", port1);

// Second daemon on same data dir must refuse ownership while first is alive.
const portConflict = await freePort();
const conflict = globalThis.Bun.spawn([daemonBin, "--addr", `127.0.0.1:${portConflict}`, "--data-dir", dataDir], {
  cwd, env, stdout: "pipe", stderr: "pipe",
});
const conflictCode = await conflict.exited;
const conflictErr = (await new Response(conflict.stderr).text()) + (await new Response(conflict.stdout).text());
assert(conflictCode !== 0, `second daemon refused same data dir (exit ${conflictCode})`);
assert(/lease|lock|owner|already|running/i.test(conflictErr), `conflict refusal identifies ownership: ${conflictErr.trim().slice(0, 240)}`);

const created = await api(base1, "/api/v1/sessions", {
  method: "POST",
  body: JSON.stringify({ agent: "pi", cwd, name: "Node8 smoke", approval_mode: "auto" }),
});
assert(created.status === 201, `create pi session HTTP ${created.status} ${created.text}`);
const id = created.data.id as string;
console.log("session:", id, "status:", created.data.status);

await sleep(500);
const prompt = await api(base1, `/api/v1/sessions/${id}/prompt`, {
  method: "POST",
  body: JSON.stringify({ message: "Reply with exactly NODE8-PROBE" }),
});
assert(prompt.status === 200 || prompt.status === 204, `send prompt HTTP ${prompt.status} ${prompt.text}`);

const replied = await waitFor(async () => {
  const ev = await api(base1, `/api/v1/sessions/${id}/events?after_seq=0`);
  const events = ev.data?.events || [];
  const hit = events.find((e: any) => (e.type === "text.done" || e.type === "turn.done") && JSON.stringify(e).includes("MODEL-CONFIRMED-node8"));
  return hit ? events : null;
}, 15000, "model reply event");
console.log("event types:", replied.map((e: any) => e.type).join(","));
assert(replied.some((e: any) => JSON.stringify(e).includes("MODEL-CONFIRMED-node8")), "model-generated marker persisted in daemon events");

function walkSessionFiles(dir: string): string[] {
  if (!existsSync(dir)) return [];
  const out: string[] = [];
  for (const ent of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, ent.name);
    if (ent.isDirectory()) out.push(...walkSessionFiles(p));
    else if (ent.name.endsWith(".jsonl")) out.push(p);
  }
  return out;
}

const nativeFile = await waitFor(() => {
  const files = walkSessionFiles(join(agentDir, "sessions")).filter((p) => p.includes(id));
  if (files.length === 0) return null;
  if (readFileSync(files[0], "utf8").includes("MODEL-CONFIRMED-node8")) return files[0];
  return null;
}, 5000, "pi native session file");
console.log("native session:", nativeFile);

assert(existsSync(join(dataDir, "daemon.lock")), "daemon.lock present while running");
assert(existsSync(join(dataDir, "daemon.lease")), "daemon.lease present while running");

// Hard crash daemon1.
d1.kill(9);
const d1Code = await d1.exited;
console.log("daemon1 SIGKILL exit:", d1Code);
await collect(d1, "daemon1");
await sleep(300);

const port2 = await freePort();
const base2 = `http://127.0.0.1:${port2}`;
const d2 = startDaemon(port2);
await waitHealth(base2);
console.log("daemon2 pid:", d2.pid, "port:", port2);

const listed = await api(base2, "/api/v1/sessions?include_stopped=1");
assert(listed.status === 200, `list after restart HTTP ${listed.status}`);
const stored = (listed.data?.sessions || []).find((s: any) => s.id === id);
assert(!!stored, "session survives daemon restart");
assert(stored.status === "stopped", `reconciled status stopped (${stored.status})`);
assert(stored.interrupted === true, `reconciled interrupted=true (${stored.interrupted})`);

const resumed = await api(base2, `/api/v1/sessions/${id}/resume`, { method: "POST" });
assert(resumed.status === 200, `resume HTTP ${resumed.status} ${resumed.text}`);
assert(resumed.data?.status === "idle", `resume status idle (${resumed.data?.status})`);

const piProcs = await waitFor(() => {
  const p = globalThis.Bun.spawnSync(["pgrep", "-af", `pi --mode rpc --session-id ${id}`]);
  const txt = p.stdout.toString();
  return txt.includes(id) ? txt.trim() : null;
}, 5000, "pi child with stable session id");
console.log("pi child:", piProcs.split("\n")[0]);
assert(piProcs.includes(`--mode rpc --session-id ${id}`), "resumed pi launched with stable --session-id");

const eventsAfter = await api(base2, `/api/v1/sessions/${id}/events?after_seq=0`);
assert(eventsAfter.status === 200 && eventsAfter.data.events.some((e: any) => JSON.stringify(e).includes("MODEL-CONFIRMED-node8")),
  "persisted events survive restart and resume");

// Graceful shutdown releases lock/lease and stops pi child.
d2.kill(15);
const d2Code = await d2.exited;
console.log("daemon2 SIGTERM exit:", d2Code);
await collect(d2, "daemon2");
await sleep(600);
assert(!existsSync(join(dataDir, "daemon.lease")), "daemon.lease removed after graceful shutdown");
assert(existsSync(join(dataDir, "daemon.lock")), "daemon.lock remains as the permanent lock inode");
const remaining = globalThis.Bun.spawnSync(["pgrep", "-af", `pi --mode rpc --session-id ${id}`]).stdout.toString().trim();
assert(!remaining.includes(id), "pi child from resumed session exited on daemon shutdown");

// Re-acquiring the same data dir after graceful shutdown proves the OS lock
// was released even though the permanent lock file itself stays behind.
const port3 = await freePort();
const base3 = `http://127.0.0.1:${port3}`;
const d3 = startDaemon(port3);
await waitHealth(base3);
assert(true, "data directory lock reacquired after graceful shutdown");
d3.kill(15);
const d3Code = await d3.exited;
console.log("daemon3 SIGTERM exit:", d3Code);
await collect(d3, "daemon3");
assert(!existsSync(join(dataDir, "daemon.lease")), "daemon.lease removed after second graceful shutdown");

modelServer.stop(true);
console.log("RESULT: NODE8_SMOKE_OK");
console.log("artifacts:", root);
