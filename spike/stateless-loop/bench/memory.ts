// Memory benchmark for the stateless AgentLoop spike.
//
// Measures, in fresh child processes (one scenario each, so a previous scenario cannot skew the next):
//   baseline      — Node + pi-durable imports, Harness open, one empty root conversation
//   conversations — RSS/heap as 0..N ownerless conversations are created
//   context-*     — RSS/heap as one conversation's transcript grows while a watch holds the UI window
//                   (text / toolCall+toolResult / image parts; mixed)
//
// Run: node --expose-gc --conditions=source --experimental-strip-types bench/memory.ts
// Output: bench/memory-result.json (gitignored) + a short summary on stdout.
import { spawnSync } from "node:child_process";
import { mkdir, rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { BACKGROUND_CONTEXT } from "@earendil-works/chord/context";
import { AssistantEntry, ToolResultEntry } from "@earendil-works/pi-durable";
import { openHarness, SPIKE_ROOT } from "../src/harness.ts";

const HERE = fileURLToPath(new URL(".", import.meta.url));
const RESULT = join(HERE, "memory-result.json");
const BENCH_DATA = join(SPIKE_ROOT, "data", "bench");

type Measurement = { n: number; rss: number; heapUsed: number; heapTotal: number; external: number };
type Series = { scenario: string; unit: string; points: Measurement[]; note?: string };

function mb(bytes: number): number {
	return Math.round((bytes / 1024 / 1024) * 10) / 10;
}

function sample(): Omit<Measurement, "n"> {
	const m = process.memoryUsage();
	return { rss: mb(m.rss), heapUsed: mb(m.heapUsed), heapTotal: mb(m.heapTotal), external: mb(m.external) };
}

function median(values: number[]): number {
	const sorted = [...values].sort((a, b) => a - b);
	return sorted[Math.floor(sorted.length / 2)]!;
}

async function settle(): Promise<Omit<Measurement, "n">> {
	const gc = (globalThis as { gc?: () => void }).gc;
	const samples: Array<Omit<Measurement, "n">> = [];
	for (let i = 0; i < 3; i++) {
		if (gc !== undefined) gc();
		await new Promise((resolve) => setTimeout(resolve, 100));
		samples.push(sample());
	}
	return {
		rss: median(samples.map((each) => each.rss)),
		heapUsed: median(samples.map((each) => each.heapUsed)),
		heapTotal: median(samples.map((each) => each.heapTotal)),
		external: median(samples.map((each) => each.external)),
	};
}

function assistant(content: unknown[], stopReason = "stop") {
	return {
		role: "assistant",
		content,
		api: "bench",
		provider: "bench",
		model: "bench",
		usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0, cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 } },
		stopReason,
		timestamp: Date.now(),
	};
}

function textContent(size: number): string {
	return "x".repeat(size);
}

function imageData(sizeBytes: number): string {
	// Valid-ish base64 payload of the requested decoded size; benchmark only stores it.
	return Buffer.alloc(sizeBytes, 7).toString("base64");
}

async function scenarioBaseline(): Promise<Series> {
	const dir = join(BENCH_DATA, "baseline");
	await rm(dir, { recursive: true, force: true });
	await mkdir(dir, { recursive: true });
	process.env.PI_SPIKE_DATA_DIR = dir;
	const { harness } = await openHarness({ dataDir: dir });
	const points: Measurement[] = [{ n: 0, ...(await settle()) }];
	await harness.close(BACKGROUND_CONTEXT);
	return { scenario: "baseline", unit: "runtime with one empty conversation", points };
}

async function scenarioConversations(): Promise<Series> {
	const dir = join(BENCH_DATA, "conversations");
	await rm(dir, { recursive: true, force: true });
	await mkdir(dir, { recursive: true });
	process.env.PI_SPIKE_DATA_DIR = dir;
	const { harness, root } = await openHarness({ dataDir: dir });
	const targets = [0, 1, 5, 10, 25, 50, 100, 200, 500];
	const points: Measurement[] = [];
	let created = 1; // root
	points.push({ n: created, ...(await settle()) });
	for (const target of targets) {
		while (created < target) {
			await harness.createConversation({ ownership: { kind: "ownerless" } }, BACKGROUND_CONTEXT);
			created += 1;
		}
		points.push({ n: created, ...(await settle()) });
	}
	await harness.close(BACKGROUND_CONTEXT);
	return { scenario: "conversations", unit: "idle conversations", points, note: "root included; no watches attached" };
}

type PartKind = "text" | "tool" | "image" | "mixed";

async function appendBatch(root: Awaited<ReturnType<typeof openHarness>>["root"], kind: PartKind, size: number): Promise<number> {
	let count = 0;
	await root.commit(async (tx) => {
		if (kind === "text" || kind === "mixed") {
			await tx.appendEntry(
				AssistantEntry,
				root.id,
				{ model: [assistant([{ type: "text", text: textContent(size) }])] } as never,
			);
			count += 1;
		}
		if (kind === "tool" || kind === "mixed") {
			const callId = `call-${Math.random().toString(36).slice(2)}`;
			await tx.appendEntry(AssistantEntry, root.id, {
				model: [assistant([{ type: "toolCall", id: callId, name: "bench_tool", arguments: { payload: textContent(size) } }], "toolUse")],
			} as never);
			await tx.appendEntry(ToolResultEntry, root.id, {
				model: [{
					role: "toolResult",
					toolCallId: callId,
					toolName: "bench_tool",
					content: [{ type: "text", text: textContent(size) }],
					isError: false,
					timestamp: Date.now(),
				}],
				data: { diagnostics: [] },
			} as never);
			count += 2;
		}
		if (kind === "image" || kind === "mixed") {
			await tx.appendEntry(AssistantEntry, root.id, {
				model: [assistant([{ type: "image", data: imageData(size), mimeType: "image/png" }])],
			} as never);
			count += 1;
		}
	}, BACKGROUND_CONTEXT);
	return count;
}

async function scenarioContext(kind: PartKind, size: number): Promise<Series> {
	const dir = join(BENCH_DATA, `context-${kind}-${size}`);
	await rm(dir, { recursive: true, force: true });
	await mkdir(dir, { recursive: true });
	process.env.PI_SPIKE_DATA_DIR = dir;
	const { harness, root } = await openHarness({ dataDir: dir });
	const watch = await root.watch(BACKGROUND_CONTEXT);
	// Start the listener: an unstarted watch queues every change as a pending frame and would fake
	// unbounded retention. This mirrors the real server (watch.start fans values to SSE clients).
	let lastView: { entries: unknown[] } = watch.value as { entries: unknown[] };
	watch.start(async (call) => {
		if (call.kind === "value") lastView = call.value as { entries: unknown[] };
	});
	const points: Measurement[] = [];
	const steps = [0, 10, 50, 100, 200, 500, 1000, 2000];
	let made = 0;
	points.push({ n: 0, ...(await settle()) });
	for (const target of steps) {
		while (made < target) {
			made += await appendBatch(root, kind, size);
			// Touch the view like a UI does, and let the listener run.
			void lastView.entries.length;
			await new Promise((r) => setTimeout(r, 5));
		}
		if (target > 0) points.push({ n: made, ...(await settle()) });
	}
	await watch.stop();
	await harness.close(BACKGROUND_CONTEXT);
	return {
		scenario: `context-${kind}`,
		unit: kind === "tool" ? `transcript entries, each call ~${Math.round(size / 1024)}KB (toolCall+toolResult)` : `transcript entries, each part ~${Math.round(size / 1024)}KB (${kind})`,
		points,
		note: kind === "tool" ? "each step appends a toolCall + a toolResult" : undefined,
	};
}

async function main(): Promise<void> {
	const child = process.argv[2];
	if (child !== undefined) {
		let series: Series;
		switch (child) {
			case "baseline": series = await scenarioBaseline(); break;
			case "conversations": series = await scenarioConversations(); break;
			case "text": series = await scenarioContext("text", 1024); break;
			case "tool": series = await scenarioContext("tool", 1024); break;
			case "image": series = await scenarioContext("image", 64 * 1024); break;
			case "mixed": series = await scenarioContext("mixed", 1024); break;
			default: throw new Error(`unknown scenario ${child}`);
		}
		process.stdout.write(`\n__SERIES__${JSON.stringify(series)}\n`);
		return;
	}

	await mkdir(BENCH_DATA, { recursive: true });
	const scenarios = ["baseline", "conversations", "text", "tool", "image", "mixed"];
	const all: Series[] = [];
	for (const scenario of scenarios) {
		process.stderr.write(`running ${scenario}...\n`);
		const run = spawnSync(
			process.execPath,
			["--expose-gc", "--conditions=source", "--experimental-strip-types", fileURLToPath(import.meta.url), scenario],
			{ encoding: "utf8", env: { ...process.env }, maxBuffer: 32 * 1024 * 1024 },
		);
		if (run.status !== 0) {
			process.stderr.write(run.stderr ?? "");
			throw new Error(`scenario ${scenario} failed (${run.status})`);
		}
		const marker = "__SERIES__";
		const at = run.stdout.lastIndexOf(marker);
		if (at < 0) throw new Error(`scenario ${scenario} produced no series`);
		all.push(JSON.parse(run.stdout.slice(at + marker.length).trim()) as Series);
	}
	await writeFile(RESULT, JSON.stringify({ generatedAt: new Date().toISOString(), platform: process.platform, arch: process.arch, node: process.version, series: all }, null, 2), "utf8");
	for (const series of all) {
		const last = series.points.at(-1)!;
		const first = series.points[0]!;
		console.log(`${series.scenario.padEnd(12)} n=${String(last.n).padStart(4)}  rss ${first.rss} → ${last.rss} MB  heap ${first.heapUsed} → ${last.heapUsed} MB`);
	}
	console.log(`\nwritten ${RESULT}`);
}

await main();
