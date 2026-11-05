// E2E: the stateless contract, proven by killing the server process at the worst moment.
//
//   node --experimental-strip-types --conditions=source test/e2e.ts   (npm run e2e)
//
// Every scenario gets a *fresh* storage, a *real* detached server process, and SIGKILLs to its
// process group. A scenario only counts when the kill has positive evidence (a committed partial
// that is at least as old as the persistence window; a running tool whose start marker is on disk),
// and the survivor's recovery is asserted from durable state alone.
import { spawn, type ChildProcess } from "node:child_process";
import { randomUUID } from "node:crypto";
import { mkdir, readFile, rm, writeFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createTranscript } from "../web/transcript.js";
import { CRASH_TEXT, dataPaths } from "../src/harness.ts";

const SPIKE_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const E2E_ROOT = join(SPIKE_ROOT, "data", "e2e");
const SERVER_ENTRY = join(SPIKE_ROOT, "src", "server.ts");
// Each scenario gets its own port so a leftover process can never answer for another scenario.
const PORT_BASE = Number(process.env.PI_SPIKE_E2E_PORT ?? 13740);
let PORT = PORT_BASE;
const NODE = process.execPath;

const sleep = (ms: number) => new Promise((resolveSleep) => setTimeout(resolveSleep, ms));

// ── tiny harness ─────────────────────────────────────────────────────────────

interface Boot {
	proc: ChildProcess;
	pid: number;
	bootId: string;
	logs: string[];
}

interface Check {
	name: string;
	pass: boolean;
	evidence?: Record<string, unknown>;
}

interface ScenarioResult {
	name: string;
	pass: boolean;
	checks: Check[];
	evidence?: Record<string, unknown>;
}

const runningBoots = new Set<Boot>();

async function waitForHealth(timeoutMs: number): Promise<{ pid: number; bootId: string }> {
	return poll("server health", timeoutMs, 120, async () => {
		const response = await fetch(`http://127.0.0.1:${PORT}/api/health`);
		if (!response.ok) return undefined;
		return (await response.json()) as { pid: number; bootId: string };
	});
}

async function bootServer(scenarioDir: string): Promise<Boot> {
	// Never let a leftover process answer for this boot: if something already serves the port, reap it.
	try {
		const stale = await fetch(`http://127.0.0.1:${PORT}/api/health`, { signal: AbortSignal.timeout(300) });
		if (stale.ok) {
			const { pid } = (await stale.json()) as { pid: number };
			try {
				process.kill(-pid, "SIGKILL");
			} catch {
				/* not ours */
			}
			await poll("port free after reaping stale server", 10_000, 100, async () => {
				try {
					await fetch(`http://127.0.0.1:${PORT}/api/health`, { signal: AbortSignal.timeout(300) });
					return undefined;
				} catch {
					return true;
				}
			});
		}
	} catch {
		/* nothing listening: good */
	}
	const env = {
		...process.env,
		PI_SPIKE_PORT: String(PORT),
		PI_SPIKE_DB: join(scenarioDir, "session.sqlite"),
		PI_SPIKE_DATA_DIR: scenarioDir,
		PI_SPIKE_DEBUG: "1",
	};
	const proc = spawn(NODE, ["--experimental-strip-types", "--conditions=source", SERVER_ENTRY], {
		cwd: SPIKE_ROOT,
		env,
		detached: true, // its own process group, so kill(-pid) takes the whole tree
		stdio: ["ignore", "pipe", "pipe"],
	});
	const logs: string[] = [];
	proc.stdout.on("data", (chunk: Buffer) => logs.push(String(chunk)));
	proc.stderr.on("data", (chunk: Buffer) => logs.push(String(chunk)));
	const boot: Boot = { proc, pid: proc.pid!, bootId: "", logs };
	runningBoots.add(boot);
	const health = await waitForHealth(30_000);
	const ready = logs.join("").match(/READY (\d+) ([0-9a-f-]+)/);
	if (ready === null) throw new Error(`no READY line; logs:\n${logs.join("")}`);
	if (Number(ready[1]) !== health.pid || ready[2] !== health.bootId) {
		throw new Error(`READY line disagrees with /api/health: ${ready[0]}`);
	}
	boot.bootId = health.bootId;
	return boot;
}

/** SIGKILL the whole process group and wait for it to be gone. */
async function killServer(boot: Boot): Promise<void> {
	try {
		process.kill(-boot.pid, "SIGKILL");
	} catch {
		/* already gone */
	}
	const deadline = Date.now() + 5_000;
	while (Date.now() < deadline) {
		try {
			process.kill(-boot.pid, 0);
		} catch {
			break;
		}
		await sleep(50);
	}
	runningBoots.delete(boot);
	// The port must be free again before the next boot listens on it.
	await poll("port free", 10_000, 100, async () => {
		try {
			await fetch(`http://127.0.0.1:${PORT}/api/health`, { signal: AbortSignal.timeout(300) });
			return undefined;
		} catch {
			return true;
		}
	});
}

async function poll<T>(
	label: string,
	timeoutMs: number,
	intervalMs: number,
	attempt: () => Promise<T | undefined>,
): Promise<T> {
	const deadline = Date.now() + timeoutMs;
	let lastError: unknown;
	while (Date.now() < deadline) {
		try {
			const value = await attempt();
			if (value !== undefined) return value;
		} catch (error) {
			lastError = error;
		}
		await sleep(intervalMs);
	}
	const suffix = lastError === undefined ? "" : ` (last error: ${lastError instanceof Error ? lastError.message : String(lastError)})`;
	throw new Error(`poll timeout after ${timeoutMs} ms: ${label}${suffix}`);
}

// ── HTTP helpers ─────────────────────────────────────────────────────────────

async function getJson<T>(path: string): Promise<T> {
	const response = await fetch(`http://127.0.0.1:${PORT}${path}`, { signal: AbortSignal.timeout(10_000) });
	if (!response.ok) throw new Error(`GET ${path} -> ${response.status}`);
	return (await response.json()) as T;
}

async function postJson<T>(path: string, body: unknown): Promise<T> {
	const response = await fetch(`http://127.0.0.1:${PORT}${path}`, {
		method: "POST",
		headers: { "content-type": "application/json" },
		body: JSON.stringify(body),
		signal: AbortSignal.timeout(10_000),
	});
	if (!response.ok) throw new Error(`POST ${path} -> ${response.status}`);
	return (await response.json()) as T;
}

interface ViewEntry {
	id: number;
	kind: string;
	model?: { role?: string; stopReason?: string; toolName?: string; content?: unknown; usage?: { output?: number } }[];
}
interface FrameState {
	bootId: string;
	pid: number;
	storage: string;
	conversationId: number;
	model: { provider: string; modelId: string };
	view: {
		entries: ViewEntry[];
		before?: number;
		docs: Record<string, any>;
	};
}

/** `/api/state`, retried until the watch has delivered its first value (`view` is never trusted while null). */
async function getState(): Promise<FrameState> {
	const deadline = Date.now() + 15_000;
	for (;;) {
		const state = await getJson<FrameState>("/api/state");
		if (state?.view != null) return state;
		if (Date.now() > deadline) throw new Error("/api/state never delivered a watch value");
		await sleep(50);
	}
}

const liveOf = (state: FrameState) => state?.view?.docs?.["pi.live"] ?? {};
const entriesOf = (state: FrameState) => state?.view?.entries ?? [];
const partialText = (state: FrameState): string => {
	const blocks = liveOf(state).generation?.message?.content ?? [];
	return blocks.map((block: any) => (block?.type === "text" ? String(block.text ?? "") : "")).join("");
};
const userEntries = (state: FrameState) => entriesOf(state).filter((entry) => entry.kind === "pi.user");
const assistantEntries = (state: FrameState) => entriesOf(state).filter((entry) => entry.kind === "pi.assistant");
/** The completed answers: assistant entries that ended with `stop` (aborted attempts and toolCall rounds are not answers). */
const finalAssistants = (state: FrameState) =>
	assistantEntries(state).filter((entry) => entry.model?.[0]?.stopReason === "stop");
const abortedAssistants = (state: FrameState) =>
	assistantEntries(state).filter((entry) => entry.model?.[0]?.stopReason === "aborted");
const toolResults = (state: FrameState, toolName?: string) =>
	entriesOf(state).filter(
		(entry) => entry.kind === "pi.tool-result" && (toolName === undefined || entry.model?.[0]?.toolName === toolName),
	);

interface TaskSummary {
	id: number;
	kind: string;
	status: string;
	restarts: number;
}
const getTasks = () => getJson<{ tasks: TaskSummary[] }>("/api/tasks");

async function readLines(path: string): Promise<string[]> {
	try {
		const text = await readFile(path, "utf8");
		return text.split("\n").filter((line) => line.length > 0);
	} catch {
		return [];
	}
}

// ── scenarios ────────────────────────────────────────────────────────────────

function scenarioDir(name: string): string {
	return join(E2E_ROOT, name);
}

async function scenarioA(): Promise<ScenarioResult> {
	const checks: Check[] = [];
	const check = (name: string, pass: boolean, evidence?: Record<string, unknown>) => checks.push({ name, pass, evidence });
	const dir = scenarioDir("a-stream-kill");
	await rm(dir, { recursive: true, force: true });
	await mkdir(dir, { recursive: true });

	// ── boot 1: start a long streamed answer, then kill in the middle of it.
	const boot1 = await bootServer(dir);
	const requestId = randomUUID();
	const { submissionId } = await postJson<{ submissionId: number }>("/api/input", {
		text: "请用 crash-stream 输出一段很长的回答",
		requestId,
	});
	await poll("A: partial committed", 20_000, 100, async () => {
		const state = await getState();
		return partialText(state).length > 0 ? true : undefined;
	});
	// The progress commit is deferred to storage for up to persistWithinMs (1000 ms): wait past that
	// window, then kill — so the aborted entry AND that attempt's usage must have reached SQLite.
	await sleep(1_500);
	const beforeKill = await getState();
	const partialLength = partialText(beforeKill).length;
	const streamedAttempt = liveOf(beforeKill).generation?.attempt;
	const stillMidStream = partialLength > 0 && partialLength < CRASH_TEXT.length;
	if (!stillMidStream) throw new Error(`kill point not mid-stream (partial length ${partialLength} of ${CRASH_TEXT.length})`);
	await killServer(boot1);

	// ── boot 2: the reopened process must resume, retry and finish.
	const boot2 = await bootServer(dir);
	const flags = { sawRetry: false, sawAttempt2: false, sawAbortedEntry: false, maxRestarts: 0 };
	const settled = await poll("A: settled done", 120_000, 120, async () => {
		const state = await getState();
		const generation = liveOf(state).generation;
		if (generation?.retry !== undefined) flags.sawRetry = true;
		if ((generation?.attempt ?? 0) >= 2) flags.sawAttempt2 = true;
		if (abortedAssistants(state).length > 0) flags.sawAbortedEntry = true;
		const tasks = await getTasks().catch(() => ({ tasks: [] as TaskSummary[] }));
		flags.maxRestarts = Math.max(flags.maxRestarts, ...tasks.tasks.map((task) => task.restarts), 0);
		const failure = liveOf(state).runFailure;
		if (failure !== undefined) throw new Error(`run failed with ${failure.reason}`);
		const submission = await getJson<{ status: string }>(`/api/submission?id=${submissionId}`);
		return submission.status === "done" ? true : undefined;
	});
	const after = await poll("A: final answer visible in the view", 30_000, 150, async () => {
		const state = await getState();
		return finalAssistants(state).length === 1 && liveOf(state).runFailure === undefined ? state : undefined;
	});
	const evidence = {
		partialLengthBeforeKill: partialLength,
		streamedAttempt,
		stillMidStream,
		interruptionEvidence: {
			kind: "model attempt retry (not a task restart)",
			sawRetryBackoff: flags.sawRetry,
			sawAttempt2: flags.sawAttempt2,
			sawAbortedEntry: flags.sawAbortedEntry,
			generationTaskRestarts: flags.maxRestarts,
		},
		userEntries: userEntries(after).length,
		finalAssistants: finalAssistants(after).length,
		abortedEntries: abortedAssistants(after).length,
		runFailure: liveOf(after).runFailure ?? null,
		abortedUsage: abortedAssistants(after).map((entry) => entry.model?.[0]?.usage ?? null),
		usageLedger: after.view.docs["pi.usage"] ?? null,
	};
	check("final submission settled done", true, { submissionId });
	check("exactly 1 user entry", userEntries(after).length === 1, { count: userEntries(after).length });
	check("exactly 1 final answer (stopReason stop) in the view", finalAssistants(after).length === 1, {
		count: finalAssistants(after).length,
		assistantStops: assistantEntries(after).map((entry) => entry.model?.[0]?.stopReason ?? null),
	});
	check("no runFailure", liveOf(after).runFailure === undefined, { runFailure: liveOf(after).runFailure ?? null });
	check(
		"kill charged as a failed attempt (generation retry attempt 2 / aborted entry / task restarts)",
		flags.sawRetry || flags.sawAttempt2 || flags.maxRestarts >= 1,
		{
			note: "the interrupted model request is charged under settings.retry: backoff (retry) then a second attempt (attempt 2), with the killed partial kept as an aborted entry",
			sawRetry: flags.sawRetry,
			sawAttempt2: flags.sawAttempt2,
			sawAbortedEntry: flags.sawAbortedEntry,
			generationTaskRestarts: flags.maxRestarts,
		},
	);
	check("aborted attempt entry persisted with usage", (() => {
		const aborted = abortedAssistants(after);
		if (aborted.length < 1) return false;
		const output = aborted.reduce((sum, entry) => sum + (entry.model?.[0]?.usage?.output ?? 0), 0);
		return output > 0;
	})(), {
		abortedCount: abortedAssistants(after).length,
		abortedUsage: abortedAssistants(after).map((entry) => entry.model?.[0]?.usage ?? null),
	});
	await killServer(boot2);
	return { name: "A: kill during model stream", pass: checks.every((each) => each.pass), checks, evidence };
}

async function toolKillScenario(options: {
	name: string;
	dirName: string;
	text: string;
	toolName: string;
	countFile: (dir: string) => string;
	markerFile?: (dir: string) => string;
	expectedCount: number;
}): Promise<ScenarioResult> {
	const checks: Check[] = [];
	const check = (name: string, pass: boolean, evidence?: Record<string, unknown>) => checks.push({ name, pass, evidence });
	const dir = scenarioDir(options.dirName);
	await rm(dir, { recursive: true, force: true });
	await mkdir(dir, { recursive: true });
	const paths = dataPaths(dir);

	const boot1 = await bootServer(dir);
	const { submissionId } = await postJson<{ submissionId: number }>("/api/input", {
		text: options.text,
		requestId: randomUUID(),
	});
	// Kill-point evidence: the tool slot is running AND execute() has already written its start
	// marker / first count line — i.e. the kill lands *inside* the call, not before or after it.
	const running = await poll(`${options.name}: tool running`, 30_000, 100, async () => {
		const state = await getState();
		return (liveOf(state).tools ?? []).find((slot: any) => slot.status === "running" && slot.name === options.toolName);
	});
	const markerPath = options.markerFile?.(dir) ?? options.countFile(dir);
	await poll(`${options.name}: start evidence on disk`, 15_000, 100, async () =>
		(await readLines(markerPath)).length > 0 ? true : undefined,
	);
	await sleep(400); // stay well inside the tool's sleep
	const beforeKill = await getState();
	const stillRunning = (liveOf(beforeKill).tools ?? []).some(
		(slot: any) => slot.status === "running" && slot.name === options.toolName,
	);
	if (!stillRunning) throw new Error("tool finished before the kill; kill point lost");
	await killServer(boot1);

	const boot2 = await bootServer(dir);
	// Positive recovery evidence: the tool task was counted as cut off and re-ran.
	const restartsEvidence = await poll(`${options.name}: tool task restarts>=1`, 20_000, 100, async () => {
		const tasks = await getTasks();
		return tasks.tasks.find((task) => task.kind === "pi.tool" && task.restarts >= 1);
	});
	await poll(`${options.name}: settled done`, 60_000, 120, async () => {
		const state = await getState();
		const failure = liveOf(state).runFailure;
		if (failure !== undefined) throw new Error(`run failed with ${failure.reason}`);
		const submission = await getJson<{ status: string }>(`/api/submission?id=${submissionId}`);
		return submission.status === "done" ? true : undefined;
	});
	// The stored record can be ahead of the last delivered watch value: poll for the final answer to
	// show up in the view instead of trusting one read.
	const settled = await poll(`${options.name}: final answer visible in the view`, 30_000, 150, async () => {
		const state = await getState();
		return finalAssistants(state).length === 1 && liveOf(state).runFailure === undefined ? state : undefined;
	});
		const countLines = await readLines(options.countFile(dir));
	const markerLines = options.markerFile === undefined ? [] : await readLines(options.markerFile(dir));
	const evidence = {
		slotsRunningAtKill: running?.status,
		restartsEvidence,
		countLines: countLines.length,
		markerLines: markerLines.length,
		toolResults: toolResults(settled, options.toolName).length,
		finalAssistants: finalAssistants(settled).length,
		userEntries: userEntries(settled).length,
		runFailure: liveOf(settled).runFailure ?? null,
	};
	check("kill happened inside execute() (start evidence on disk)", true, {
		path: markerPath,
		lines: (await readLines(markerPath)).length,
	});
	check("tool task restarts >= 1 after reopen", restartsEvidence !== undefined, {
		restarts: restartsEvidence?.restarts,
	});
	check(`side-effect count is exactly ${options.expectedCount}`, countLines.length === options.expectedCount, {
		lines: countLines.length,
	});
	check(`exactly 1 tool result for ${options.toolName}`, toolResults(settled, options.toolName).length === 1, {
		count: toolResults(settled, options.toolName).length,
	});
	check("final assistant present, no runFailure", finalAssistants(settled).length === 1 && liveOf(settled).runFailure === undefined);
	await killServer(boot2);
	return { name: options.name, pass: checks.every((each) => each.pass), checks, evidence };
}

async function scenarioD(): Promise<ScenarioResult> {
	const checks: Check[] = [];
	const check = (name: string, pass: boolean, evidence?: Record<string, unknown>) => checks.push({ name, pass, evidence });
	const dir = scenarioDir("d-request-id");
	await rm(dir, { recursive: true, force: true });
	await mkdir(dir, { recursive: true });

	const boot1 = await bootServer(dir);
	const requestId = randomUUID();
	const first = await postJson<{ submissionId: number }>("/api/input", { text: "幂等演练：慢任务", requestId });
	await poll("D: user entry admitted", 15_000, 100, async () => {
		const state = await getState();
		return userEntries(state).length === 1 ? true : undefined;
	});
	await killServer(boot1); // cross-process: the retry must find the *same* submission in SQLite

	const boot2 = await bootServer(dir);
	const again = await postJson<{ submissionId: number }>("/api/input", { text: "幂等演练：慢任务", requestId });
	const differentText = await postJson<{ submissionId: number }>("/api/input", {
		text: "同 requestId 但内容不同",
		requestId,
	});
	await poll("D: settled done", 60_000, 120, async () => {
		const state = await getState();
		const failure = liveOf(state).runFailure;
		if (failure !== undefined) throw new Error(`run failed with ${failure.reason}`);
		const submission = await getJson<{ status: string }>(`/api/submission?id=${first.submissionId}`);
		return submission.status === "done" ? true : undefined;
	});
	const settled = await getState();
	const evidence = {
		firstSubmissionId: first.submissionId,
		afterRestartSubmissionId: again.submissionId,
		differentTextSubmissionId: differentText.submissionId,
		userEntries: userEntries(settled).length,
		userTexts: userEntries(settled).map((entry) => JSON.stringify(entry.model?.[0]?.content ?? null)),
		bootIds: [boot1.bootId, boot2.bootId],
	};
	check("same requestId returns the same submissionId across processes", first.submissionId === again.submissionId, {
		first: first.submissionId,
		again: again.submissionId,
	});
	check("same requestId with different text still returns the old submission", first.submissionId === differentText.submissionId, {
		id: differentText.submissionId,
	});
	check("user entries unchanged (exactly 1, original text)", userEntries(settled).length === 1, {
		userEntries: evidence.userTexts,
	});
	check("pid/bootId changed across boots", boot1.bootId !== boot2.bootId, { bootIds: evidence.bootIds });
	await killServer(boot2);
	return { name: "D: requestId idempotency across a restart", pass: checks.every((each) => each.pass), checks, evidence };
}

async function scenarioE(): Promise<ScenarioResult> {
	const checks: Check[] = [];
	const check = (name: string, pass: boolean, evidence?: Record<string, unknown>) => checks.push({ name, pass, evidence });
	const dir = scenarioDir("e-zero-state");
	await rm(dir, { recursive: true, force: true });
	await mkdir(dir, { recursive: true });

	const boot1 = await bootServer(dir);
	const { submissionId } = await postJson<{ submissionId: number }>("/api/input", {
		text: "quick：直接给一句话回答",
		requestId: randomUUID(),
	});
	const first = await poll("E: settled done", 30_000, 120, async () => {
		const state = await getState();
		const submission = await getJson<{ status: string }>(`/api/submission?id=${submissionId}`);
		return submission.status === "done" ? state : undefined;
	});
	const idsBefore = entriesOf(first).map((entry) => entry.id);
	await killServer(boot1);

	const boot2 = await bootServer(dir);
	const second = await getState();
	const idsAfter = entriesOf(second).map((entry) => entry.id);
	const evidence = {
		pidBefore: first.pid,
		pidAfter: second.pid,
		bootIdBefore: first.bootId,
		bootIdAfter: second.bootId,
		conversationIdBefore: first.conversationId,
		conversationIdAfter: second.conversationId,
		entryIdsBefore: idsBefore,
		entryIdsAfter: idsAfter,
		kinds: entriesOf(second).map((entry) => entry.kind),
	};
	check("storage is the same file", first.storage === second.storage, { storage: second.storage });
	check("pid and bootId differ across boots", first.pid !== second.pid && first.bootId !== second.bootId, {
		pids: [first.pid, second.pid],
		bootIds: [first.bootId, second.bootId],
	});
	check("conversationId is unchanged", first.conversationId === second.conversationId, {
		conversationId: second.conversationId,
	});
	check("entries come back complete (same ids)", JSON.stringify(idsBefore) === JSON.stringify(idsAfter), {
		idsBefore,
		idsAfter,
	});
	await killServer(boot2);
	return { name: "E: the process holds zero state", pass: checks.every((each) => each.pass), checks, evidence };
}

async function scenarioF(): Promise<ScenarioResult> {
	const checks: Check[] = [];
	const check = (name: string, pass: boolean, evidence?: Record<string, unknown>) => checks.push({ name, pass, evidence });
	const dir = scenarioDir("f-long-window");
	await rm(dir, { recursive: true, force: true });
	await mkdir(dir, { recursive: true });

	const boot1 = await bootServer(dir);
	for (let index = 0; index < 130; index++) {
		await postJson("/api/debug/write", { text: `note ${index}` });
	}
	// The watch window holds between 50 and 100 entries (it slides in one splice once it would exceed
	// 100, leaving the newest 50); wait until it has slid at least once.
	const slid = await poll("F: window slid", 30_000, 150, async () => {
		const state = await getState();
		const length = entriesOf(state).length;
		return typeof state.view.before === "number" && length >= 50 && length <= 100 ? state : undefined;
	});
	const fullScanBefore = await getJson<{ items: ViewEntry[] }>("/api/entries?limit=500");
	await killServer(boot1);

	const boot2 = await bootServer(dir);
	const after = await getState();
	const fullScanAfter = await getJson<{ items: ViewEntry[] }>("/api/entries?limit=500");
	const evidence = {
		bootIds: [boot1.bootId, boot2.bootId],
		conversationIds: [slid.conversationId, after.conversationId],
		windowBefore: { length: entriesOf(slid).length, before: slid.view.before, newest: entriesOf(slid).at(-1)?.id },
		windowAfter: { length: entriesOf(after).length, before: after.view.before, newest: entriesOf(after).at(-1)?.id },
		storedEntries: fullScanAfter.items.length,
		completeHistoryProven: false,
		note: "the view window is bounded (50..100) and carries a `before` marker; full-history pagination is only exercised by scenario C, not claimed here",
	};
	check(
		"the view window slid and stayed bounded (50..100) with a `before` marker",
		entriesOf(after).length >= 50 && entriesOf(after).length <= 100 && typeof after.view.before === "number",
		{ length: entriesOf(after).length, before: after.view.before },
	);
	check("pid/bootId differ, conversationId unchanged", boot1.bootId !== boot2.bootId && slid.conversationId === after.conversationId, {
		pidBefore: slid.pid,
		pidAfter: after.pid,
		conversationId: after.conversationId,
	});
	check("full history is still in storage (130 entries readable via /api/entries)", fullScanAfter.items.length === 130, {
		stored: fullScanAfter.items.length,
		storedBeforeKill: fullScanBefore.items.length,
	});
	await killServer(boot2);
	return { name: "F: kill -9 then /api/state on a long conversation", pass: checks.every((each) => each.pass), checks, evidence };
}

async function scenarioC(): Promise<ScenarioResult> {
	const checks: Check[] = [];
	const check = (name: string, pass: boolean, evidence?: Record<string, unknown>) => checks.push({ name, pass, evidence });
	const dir = scenarioDir("c-reconnect-gap");
	await rm(dir, { recursive: true, force: true });
	await mkdir(dir, { recursive: true });

	const boot = await bootServer(dir);
	// A minimal SSE check: the stream's first frame is the view value.
	const firstFrame = await (async () => {
		const response = await fetch(`http://127.0.0.1:${PORT}/api/events`, { signal: AbortSignal.timeout(5_000) });
		const reader = response.body!.getReader();
		const decoder = new TextDecoder();
		let buffer = "";
		let frame: any;
		const deadline = Date.now() + 5_000;
		while (frame === undefined && Date.now() < deadline) {
			const { value, done } = await reader.read();
			if (done) break;
			buffer += decoder.decode(value, { stream: true });
			const end = buffer.indexOf("\n\n");
			if (end >= 0) {
				const line = buffer.slice(0, end).split("\n").find((each) => each.startsWith("data: "));
				if (line !== undefined) frame = JSON.parse(line.slice(6));
			}
		}
		await reader.cancel().catch(() => {});
		return frame;
	})();
	check("SSE first frame is {type:value, value}", firstFrame?.type === "value" && firstFrame.value?.entries !== undefined, {
		type: firstFrame?.type,
		hasEntries: firstFrame?.value?.entries !== undefined,
		ops: firstFrame?.ops ?? null,
	});

	// The "client": transcript in memory; while we do not merge, the server keeps committing.
	const transcript = createTranscript();
	const initial = await getState();
	transcript.mergeView(initial.view);
	const knownBefore = transcript.count();
	for (let index = 0; index < 5; index++) await postJson("/api/debug/write", { text: `online ${index}` });
	await poll("C: online entries seen", 10_000, 100, async () => {
		const state = await getState();
		transcript.mergeView(state.view);
		return transcript.count() >= knownBefore + 5 ? true : undefined;
	});
	const seenBeforeDrop = transcript.count();
	const idsBeforeDrop = transcript.ids();

	// Disconnected: 125 entries pile up (> the watch window's max of 100, so it must slide).
	for (let index = 0; index < 125; index++) await postJson("/api/debug/write", { text: `offline ${index}` });

	// Reconnect: snapshot first, then merge. The client must notice the hole. The window has slid
	// while we were offline: it must not contain the entries we already held.
	const newestOfDropped = Math.max(...idsBeforeDrop);
	const reconnected = await poll("C: window slid while offline", 20_000, 150, async () => {
		const state = await getState();
		const entries = entriesOf(state);
		const slid = typeof state.view.before === "number" && entries.length >= 50 && entries.length <= 100;
		return slid && entries[0]!.id > newestOfDropped ? state : undefined;
	});
	transcript.mergeView(reconnected.view);
	const gapsAfterMerge = transcript.gaps();
	const itemsAfterMerge = transcript.items();
	const gapItems = itemsAfterMerge.filter((item) => item.type === "gap");
	check("window slid while offline (before marker set)", typeof reconnected.view.before === "number", {
		windowLength: entriesOf(reconnected).length,
		before: reconnected.view.before,
		windowFirst: entriesOf(reconnected)[0]?.id,
		windowLast: entriesOf(reconnected).at(-1)?.id,
	});
	check("client shows a gap marker after reconnect", gapItems.length >= 1, {
		gaps: gapsAfterMerge,
		markerAt: gapItems[0]?.before,
		seenBeforeDrop,
		idsBeforeDrop,
	});
	check("merge is duplicate-free and order-preserving", (() => {
		const ids = transcript.ids();
		const unique = new Set(ids).size;
		const ascending = ids.every((id, index) => index === 0 || ids[index - 1]! < id);
		return unique === ids.length && ascending;
	})(), { count: transcript.count(), uniqueIds: new Set(transcript.ids()).size });

	// Fill the gap from /api/entries and compare against the server's full scan.
	const loader = async ({ before, limit }: { before: number; limit: number }) =>
		getJson<{ items: ViewEntry[] }>(`/api/entries?before=${before}&limit=${limit}`);
	for (const gap of [...gapsAfterMerge]) await transcript.fillGap(gap, loader);
	const fullScan = await getJson<{ items: ViewEntry[] }>("/api/entries?limit=500");
	transcript.mergeView(reconnected.view); // merging again must add nothing
	check("after filling, no gaps remain", transcript.gaps().length === 0, { gaps: transcript.gaps() });
	check("client entry count equals the server's full history", transcript.count() === fullScan.items.length, {
		client: transcript.count(),
		server: fullScan.items.length,
	});
	await killServer(boot);
	return { name: "C: client disconnect/reconnect with a forced window slide", pass: checks.every((each) => each.pass), checks, evidence: {
		seenBeforeDrop,
		gaps: gapsAfterMerge,
		clientCount: transcript.count(),
		serverCount: fullScan.items.length,
	} };
}

// ── runner ───────────────────────────────────────────────────────────────────

const scenarios: { name: string; run: () => Promise<ScenarioResult> }[] = [
	{ name: "scenarioA", run: scenarioA },
	{
		name: "scenarioB",
		run: () =>
			toolKillScenario({
				name: "B: kill while slow_task executes (idempotent side effect)",
				dirName: "b-tool-kill",
				text: "请执行一个慢任务演示",
				toolName: "slow_task",
				countFile: (dir) => dataPaths(dir).slowCount,
				markerFile: (dir) => dataPaths(dir).slowMarker,
				expectedCount: 1,
			}),
	},
	{
		name: "scenarioB2",
		run: () =>
			toolKillScenario({
				name: "B2: control — a deliberately non-idempotent tool is detected as 2",
				dirName: "b2-reckless-control",
				text: "请执行 reckless 非幂等对照任务",
				toolName: "reckless_task",
				countFile: (dir) => dataPaths(dir).recklessCount,
				expectedCount: 2,
			}),
	},
	{ name: "scenarioD", run: scenarioD },
	{ name: "scenarioE", run: scenarioE },
	{ name: "scenarioF", run: scenarioF },
	{ name: "scenarioC", run: scenarioC },
];

async function main(): Promise<void> {
	await rm(E2E_ROOT, { recursive: true, force: true });
	await mkdir(E2E_ROOT, { recursive: true });
	const only = process.env.PI_SPIKE_E2E_ONLY;
	const selected = only === undefined ? scenarios : scenarios.filter((scenario) => scenario.name.includes(only));
	const startedAt = new Date().toISOString();
	const results: ScenarioResult[] = [];
	for (const [index, scenario] of selected.entries()) {
		const started = Date.now();
		PORT = PORT_BASE + index;
		try {
			const result = await scenario.run();
			results.push(result);
			for (const check of result.checks) {
				console.log(`${check.pass ? "  PASS" : "  FAIL"} ${check.name}${check.evidence === undefined ? "" : ` :: ${JSON.stringify(check.evidence)}`}`);
			}
			console.log(`${result.pass ? "PASS" : "FAIL"} ${result.name} (${Date.now() - started} ms)\n`);
		} catch (error) {
			console.log(`FAIL (threw) ${error instanceof Error ? (error.stack ?? error.message) : String(error)}\n`);
			results.push({
				name: scenario.name,
				pass: false,
				checks: [{ name: "scenario completed", pass: false, evidence: { error: String(error) } }],
			});
			// A scenario that threw may still own server processes: reap them before the next one.
			for (const boot of [...runningBoots]) await killServer(boot);
		}
	}
	// Reclaim every server group this run started; nothing may outlive the suite.
	for (const boot of [...runningBoots]) await killServer(boot);
	await sleep(200);
	const orphans = [];
	for (const boot of [...runningBoots]) {
		try {
			process.kill(-boot.pid, 0);
			orphans.push(boot.pid);
		} catch {
			/* gone */
		}
	}
	const pass = results.every((result) => result.pass) && orphans.length === 0;
	const report = {
		startedAt,
		finishedAt: new Date().toISOString(),
		pass,
		orphanProcesses: orphans,
		scenarios: results,
	};
	await writeFile(join(SPIKE_ROOT, "test", "e2e-result.json"), `${JSON.stringify(report, null, "\t")}\n`);
	console.log(`\n${pass ? "E2E GREEN" : "E2E RED"} — ${results.filter((r) => r.pass).length}/${results.length} scenarios pass; report: test/e2e-result.json`);
	process.exitCode = pass ? 0 : 1;
}

await main();
