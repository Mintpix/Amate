// @ts-nocheck -- standalone Bun acceptance script; the repo ships no TS toolchain.
// Agy hook / --conversation cross-process acceptance smoke.
//
// Prerequisites:
//   just build-daemon && just build-cli
//   a logged-in real `agy` on PATH (the script runs real agy model turns)
//   bun scripts/acceptance/agy-resume-smoke.ts
//
// Fresh workspaces show agy's interactive workspace-trust prompt before hooks
// fire; the smoke accepts the default "Yes, I trust this folder" through the
// session PTY with an Enter key before sending the prompt.
import { mkdtempSync, mkdirSync, writeFileSync, chmodSync, readFileSync, existsSync } from "node:fs";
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
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
function freePort(): Promise<number> {
  return new Promise((resolve) => {
    const srv = globalThis.Bun.listen({ hostname: "127.0.0.1", port: 0, socket: { data() {} } });
    const port = srv.port;
    srv.stop(true);
    resolve(port);
  });
}
async function waitHealth(base: string, ms = 8000) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    try {
      const r = await fetch(base + "/healthz");
      if (r.ok) return;
    } catch (e) { void e; }
    await sleep(100);
  }
  fail("health timeout " + base);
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
  const end = Date.now() + ms;
  let last: any = null;
  while (Date.now() < end) {
    try {
      const v = await fn();
      last = v;
      if (v) return v as T;
    } catch (e) { last = e; }
    await sleep(200);
  }
  fail("timeout waiting for " + label + " last=" + String(last));
}

const repoRoot = join(import.meta.dir, "..", "..");
const binDir = join(repoRoot, "bin");
const daemonBin = join(binDir, "amated");
const cliBin = join(binDir, "amate");
if (!existsSync(daemonBin)) fail(`missing ${daemonBin}; run: just build-daemon`);
if (!existsSync(cliBin)) fail(`missing ${cliBin}; run: just build-cli`);

const root = mkdtempSync(join(tmpdir(), "amate-node8-agy-"));
console.log("root:", root);

// 1) Independent real agy hook + --conversation probe.
const probeDir = join(root, "probe");
mkdirSync(join(probeDir, ".agents"), { recursive: true });
const hookLog = join(root, "agy-hook.log");
const hookSh = join(root, "agy-hook.sh");
writeFileSync(hookLog, "");
writeFileSync(hookSh, `#!/bin/sh\ncat >> "${hookLog}"\nprintf '\\n' >> "${hookLog}"\nprintf '{}'\n`);
chmodSync(hookSh, 0o755);
const hookEntry = { type: "command", command: hookSh, timeout: 10 };
writeFileSync(join(probeDir, ".agents", "hooks.json"), JSON.stringify({
  probe: {
    SessionStart: [hookEntry],
    PreInvocation: [hookEntry],
    PostInvocation: [hookEntry],
    Stop: [hookEntry],
  },
}, null, 2));

async function runAgy(args: string[], cwd: string, timeoutMs = 30000) {
  const proc = globalThis.Bun.spawn(["agy", ...args], { cwd, stdout: "pipe", stderr: "pipe" });
  const timer = setTimeout(() => {
    try { proc.kill(9); } catch (e) { console.error("agy kill after timeout failed:", e); }
  }, timeoutMs);
  const out = await new Response(proc.stdout).text();
  const err = await new Response(proc.stderr).text();
  const code = await proc.exited;
  clearTimeout(timer);
  return { code, out, err };
}
function readHooks() {
  return readFileSync(hookLog, "utf8").split("\n").filter((l) => l.trim()).map((l) => {
    try { return JSON.parse(l); } catch { return null; }
  }).filter(Boolean);
}

const first = await runAgy(["--print", "hello node8 probe"], probeDir);
assert(first.code === 0, `agy --print exit ${first.code}: ${(first.err || first.out).slice(0, 200)}`);
const firstHooks = readHooks();
const startHook = firstHooks.find((h) => h.hookEventName === "SessionStart");
assert(!!startHook?.conversationId, `SessionStart captured conversationId ${startHook?.conversationId}`);
const conversationID = startHook.conversationId as string;
assert(startHook.rootConversationId === conversationID, `rootConversationId matches ${conversationID}`);
assert(!!startHook.transcriptPath, `transcriptPath present ${startHook.transcriptPath}`);
const beforeCount = firstHooks.length;
const second = await runAgy(["--conversation", conversationID, "--print", "Repeat my previous exact message"], probeDir);
assert(second.code === 0, `agy --conversation exit ${second.code}: ${(second.err || second.out).slice(0, 200)}`);
const secondHooks = readHooks().slice(beforeCount);
const resumedHook = secondHooks.find((h) => h.hookEventName === "PreInvocation" || h.hookEventName === "Stop");
assert(!!resumedHook, "agy --conversation emitted hooks");
assert(resumedHook.conversationId === conversationID, `hooks kept conversationId ${resumedHook.conversationId}`);
console.log("probe conversation:", conversationID);
console.log("probe reply:", second.out.trim().slice(0, 120));

// 2) Real daemon + agy session hook capture, stop, resume via --conversation.
const dataDir = join(root, "data");
const cwd = join(root, "cwd");
mkdirSync(dataDir, { recursive: true });
mkdirSync(cwd, { recursive: true });
const port = await freePort();
const base = `http://127.0.0.1:${port}`;
const env = { ...globalThis.process.env, PATH: binDir + ":" + globalThis.process.env.PATH };
const daemonLog = join(root, "daemon.log");
writeFileSync(daemonLog, "");
const daemon = globalThis.Bun.spawn([daemonBin, "--addr", `127.0.0.1:${port}`, "--data-dir", dataDir], {
  cwd, env, stdout: "pipe", stderr: "pipe",
});
async function collectDaemon(label: string) {
  try {
    const out = await new Response(daemon.stdout).text();
    const err = await new Response(daemon.stderr).text();
    writeFileSync(daemonLog, readFileSync(daemonLog, "utf8") + `\n[${label}]\n${out}${err}`);
  } catch (e) { void e; }
}
await waitHealth(base);
console.log("daemon pid:", daemon.pid, "port:", port);

const created = await api(base, "/api/v1/sessions", {
  method: "POST",
  body: JSON.stringify({ agent: "agy", cwd, name: "Node8 agy smoke", approval_mode: "auto" }),
});
assert(created.status === 201, `create agy session HTTP ${created.status} ${created.text}`);
const id = created.data.id as string;
console.log("agy session:", id);

await sleep(1000);
// Interactive agy asks workspace trust before hooks start; accept the default
// "Yes, I trust this folder" choice through the PTY.
const trust = await api(base, `/api/v1/sessions/${id}/keys`, {
  method: "POST",
  body: JSON.stringify({ keys: "Enter" }),
});
assert(trust.status === 200 || trust.status === 204, `accept agy workspace trust HTTP ${trust.status} ${trust.text}`);
await sleep(1200);
const prompt = await api(base, `/api/v1/sessions/${id}/prompt`, {
  method: "POST",
  body: JSON.stringify({ message: "Reply with exactly AGY-NODE8-OK" }),
});
console.log("send prompt HTTP:", prompt.status, prompt.text.slice(0, 120));
assert(prompt.status === 200 || prompt.status === 204, `send agy prompt HTTP ${prompt.status}`);

const nativeID = await waitFor(async () => {
  const info = await api(base, `/api/v1/sessions/${id}`);
  return info.data?.native_conversation_id ? info.data.native_conversation_id : null;
}, 25000, "agy native_conversation_id captured from hooks");
console.log("native_conversation_id:", nativeID);
assert(typeof nativeID === "string" && nativeID.length > 0, "daemon persisted agy native conversation id");

const events = await waitFor(async () => {
  const ev = await api(base, `/api/v1/sessions/${id}/events?after_seq=0`);
  const list = ev.data?.events || [];
  return list.some((e: any) => e.type === "text.done" && typeof e.text === "string" && e.text.includes("AGY-NODE8-OK")) ? list : null;
}, 25000, "agy model reply in events");
console.log("agy event types:", events.map((e: any) => e.type).join(","));
assert(events.some((e: any) => e.type === "text.done" && typeof e.text === "string" && e.text.includes("AGY-NODE8-OK")), "agy model reply persisted in daemon events");

const stopped = await api(base, `/api/v1/sessions/${id}`, { method: "DELETE" });
assert(stopped.status === 204 || stopped.status === 200, `stop agy session HTTP ${stopped.status}`);
await sleep(500);
const stored = await api(base, `/api/v1/sessions/${id}`);
assert(stored.status === 200 && stored.data.status === "stopped", `agy session stopped (${stored.data?.status})`);
assert(stored.data.native_conversation_id === nativeID, "native conversation id survives stop");

const resumed = await api(base, `/api/v1/sessions/${id}/resume`, { method: "POST" });
assert(resumed.status === 200, `resume agy HTTP ${resumed.status} ${resumed.text}`);
assert(resumed.data?.status === "idle", `resumed agy status idle (${resumed.data?.status})`);
const agyChild = await waitFor(() => {
  const p = globalThis.Bun.spawnSync(["pgrep", "-af", `agy.*--conversation ${nativeID}`]);
  const txt = p.stdout.toString().trim();
  return txt.includes(nativeID) ? txt : null;
}, 8000, "agy child launched with --conversation");
console.log("agy child:", agyChild.split("\n")[0]);
assert(agyChild.includes(`--conversation ${nativeID}`), "resumed agy launched with recorded --conversation id");

daemon.kill(15);
const code = await daemon.exited;
console.log("daemon SIGTERM exit:", code);
await collectDaemon("daemon");
await sleep(600);
assert(!existsSync(join(dataDir, "daemon.lease")), "daemon.lease removed after graceful shutdown");
const left = globalThis.Bun.spawnSync(["pgrep", "-af", `agy.*--conversation ${nativeID}`]).stdout.toString().trim();
assert(!left.includes(nativeID), "agy child exited on daemon shutdown");

console.log("RESULT: NODE8_AGY_SMOKE_OK");
console.log("artifacts:", root);
