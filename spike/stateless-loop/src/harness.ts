// Stateless AgentLoop MVP — the pi-durable harness assembly.
//
// The single source of truth is one storage (SQLite by default); this process holds no conversation
// state of its own. The model provider is *deterministic*: a `GenerationTask.beforeRequest` hook
// re-seeds the faux provider's response queue from the committed messages of the attempt it is about
// to make, so what the "model" answers is a pure function of durable state. After a kill -9 the next
// process derives exactly the same responses without any process-local script.
import { appendFile, mkdir } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import type { Message } from "@earendil-works/pi-ai";
import { createModels } from "@earendil-works/pi-ai/models";
import {
	fauxAssistantMessage,
	fauxProvider,
	fauxText,
	fauxToolCall,
	type FauxProviderHandle,
} from "@earendil-works/pi-ai/providers/faux";
import { num, obj } from "@earendil-works/pi-schema";
import {
	createRegistry,
	defineExtension,
	defineTool,
	GenerationTask,
	Harness,
	hook,
	section,
} from "@earendil-works/pi-durable";
import { openNodeSqliteStorage } from "@earendil-works/pi-durable/storage/sqlite/node";
import { BACKGROUND_CONTEXT } from "@earendil-works/chord/context";

export const SPIKE_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");
export const DEFAULT_DATA_DIR = join(SPIKE_ROOT, "data");

/** Seconds the deterministic provider asks `slow_task` (and the reckless control) to sleep. */
export const SLOW_SECONDS = 6;
export const RECKLESS_SECONDS = 6;

/**
 * The long answer streamed for a `crash-stream` input: ~93 faux chunks of 4 characters at
 * `tokensPerSecond: 4` (≈250 ms/chunk), i.e. ≈23 s of stream — long enough to kill mid-stream,
 * and identical on every attempt, so the retry after a crash completes.
 */
export const CRASH_TEXT = Array.from(
	{ length: 10 },
	(_, index) => `(${index + 1})无状态循环把这句写长，是为了让流式输出足够久，可以在中途杀掉进程。`,
).join("");

const SLOW_ANSWER = "slow_task 已完成：无状态外壳收到工具结果后给出最终回答。";
const RECKLESS_ANSWER = "非幂等对照任务已结束（计数写两次即证明重跑）。";
const QUICK_ANSWER = "这是由已提交上下文推导出的快速回答（未使用工具）。";
const PREAMBLE = "You are a spike agent whose loop is fully stateless: the transcript in storage is the only memory.";

/** Files the tools write, used as crash evidence by the E2E suite. */
export function dataPaths(dataDir: string = DEFAULT_DATA_DIR) {
	return {
		dir: dataDir,
		/** Written by `slow_task` at the very start of `execute()`: proves the kill hit inside the call. */
		slowMarker: join(dataDir, "slow_task.marker"),
		/** Appended by `slow_task` at the very end: proves exactly-once external effect across replays. */
		slowCount: join(dataDir, "side-effect.count"),
		/** Appended by the deliberately non-idempotent control tool at the start: the test must detect 2. */
		recklessCount: join(dataDir, "reckless.count"),
	};
}

async function appendLine(path: string, line: string): Promise<void> {
	await mkdir(dirname(path), { recursive: true });
	await appendFile(path, `${line}\n`, "utf8");
}

function contentToText(content: unknown): string {
	if (typeof content === "string") return content;
	if (!Array.isArray(content)) return "";
	return content
		.map((block) =>
			block !== null && typeof block === "object" && (block as { type?: unknown }).type === "text"
				? String((block as { text?: unknown }).text ?? "")
				: "",
		)
		.join("");
}

/** Index of the last user message, or -1. */
function lastUserIndex(messages: readonly Message[]): number {
	for (let index = messages.length - 1; index >= 0; index--) {
		if (messages[index]!.role === "user") return index;
	}
	return -1;
}

/**
 * Seed the faux provider with the one response this request must get, derived only from the messages
 * the Harness is about to send. Everything after the last user message decides tool rounds; the user
 * text picks the scenario. No process-local counters are involved.
 */
export function seedFauxForMessages(faux: FauxProviderHandle, messages: readonly Message[]): void {
	const userIndex = lastUserIndex(messages);
	const afterUser = userIndex < 0 ? [] : messages.slice(userIndex + 1);
	const toolResult = (name: string) =>
		afterUser.some((message) => message.role === "toolResult" && message.toolName === name);
	if (toolResult("slow_task")) {
		faux.setResponses([fauxAssistantMessage([fauxText(SLOW_ANSWER)])]);
		return;
	}
	if (toolResult("reckless_task")) {
		faux.setResponses([fauxAssistantMessage([fauxText(RECKLESS_ANSWER)])]);
		return;
	}
	const text = userIndex < 0 ? "" : contentToText((messages[userIndex] as { content?: unknown }).content);
	if (text.includes("crash-stream")) {
		faux.setResponses([fauxAssistantMessage([fauxText(CRASH_TEXT)])]);
		return;
	}
	if (text.includes("quick")) {
		faux.setResponses([fauxAssistantMessage([fauxText(QUICK_ANSWER)])]);
		return;
	}
	if (text.includes("reckless")) {
		faux.setResponses([
			fauxAssistantMessage([fauxToolCall("reckless_task", { seconds: RECKLESS_SECONDS }, { id: "call-reckless" })], {
				stopReason: "toolUse",
			}),
		]);
		return;
	}
	faux.setResponses([
		fauxAssistantMessage([fauxToolCall("slow_task", { seconds: SLOW_SECONDS }, { id: "call-slow" })], {
			stopReason: "toolUse",
		}),
	]);
}

export interface SpikeHarness {
	harness: Harness;
	root: Awaited<ReturnType<Harness["root"]>>;
	faux: FauxProviderHandle;
	model: { provider: string; modelId: string };
	storagePath: string;
	dataDir: string;
}

export interface OpenHarnessOptions {
	readonly storagePath?: string;
	readonly dataDir?: string;
}

/** Open the harness over one storage: build the registry, open the root conversation, resume. */
export async function openHarness(options: OpenHarnessOptions = {}): Promise<SpikeHarness> {
	const dataDir = options.dataDir ?? process.env.PI_SPIKE_DATA_DIR ?? DEFAULT_DATA_DIR;
	const storagePath = options.storagePath ?? process.env.PI_SPIKE_DB ?? join(dataDir, "session.sqlite");
	const paths = dataPaths(dataDir);

	// The deterministic provider. `tokensPerSecond: 4` with one-token chunks streams ~250 ms per
	// 4-character chunk, which is what the crash tests need; the response itself comes from the hook.
	const faux = fauxProvider({ tokensPerSecond: 4, tokenSize: { min: 1, max: 1 } });
	const seededModel = faux.getModel();
	const models = createModels();
	models.setProvider(faux.provider);

	const clock = defineTool({
		name: "clock",
		description: "Return the current time as an ISO 8601 string.",
		parameters: obj({}),
		execute: async () => ({ output: [{ type: "text", text: new Date().toISOString() }] }),
	});

	const slowTask = defineTool({
		name: "slow_task",
		description: "Sleep for `seconds` seconds, then return. Writes a start marker and one side-effect line.",
		parameters: obj({ seconds: num() }),
		// Replay-safe: if the process dies mid-call, a reopened Harness runs it again. Its own
		// side effects are idempotent *by construction*: the start marker is evidence, the counter
		// line is written exactly once, at the end.
		replay: "safe",
		execute: async (args) => {
			await appendLine(paths.slowMarker, `start pid=${process.pid} at=${new Date().toISOString()}`);
			await new Promise((resolveSleep) => setTimeout(resolveSleep, Math.max(0, args.seconds) * 1000));
			await appendLine(paths.slowCount, `slept ${args.seconds}s`);
			return { output: [{ type: "text", text: `slow_task finished after ${args.seconds}s` }] };
		},
	});

	// Deliberately non-idempotent control: counts at the *start*, so a replay doubles the count.
	// The E2E must observe 2 lines here — that is the proof that the exactly-1 assertion on
	// `slow_task` above has teeth.
	const recklessTask = defineTool({
		name: "reckless_task",
		description: "Control tool: counts at the start (not idempotent), then sleeps.",
		parameters: obj({ seconds: num() }),
		replay: "safe",
		execute: async (args) => {
			await appendLine(paths.recklessCount, `started pid=${process.pid}`);
			await new Promise((resolveSleep) => setTimeout(resolveSleep, Math.max(0, args.seconds) * 1000));
			return { output: [{ type: "text", text: `reckless_task finished after ${args.seconds}s` }] };
		},
	});

	const seed = defineExtension({
		name: "spike-seed",
		hooks: [
			hook(GenerationTask, {
				beforeRequest: ({ messages }) => {
					seedFauxForMessages(faux, messages);
					return undefined; // messages stay untouched; only the provider's queue is re-derived
				},
			}),
		],
	});
	const prompt = defineExtension({
		name: "spike-prompt",
		sections: [section("spike-preamble", () => PREAMBLE, { tag: false })],
	});
	const tools = defineExtension({
		name: "spike-tools",
		tools: [clock, slowTask, recklessTask],
	});

	const registry = createRegistry();
	registry.install(prompt);
	registry.install(tools);
	registry.install(seed);

	const storage = await openNodeSqliteStorage(storagePath);
	const harness = await Harness.open(
		storage,
		{
			models,
			registry,
			settings: {
				retry: { maxRetries: 3 },
				progress: { partialIntervalMs: 100, outputIntervalMs: 100, persistWithinMs: 1000 },
				// Deterministic spike: no automatic summarization requests can interleave.
				compaction: { enabled: false },
			},
		},
		BACKGROUND_CONTEXT,
	);
	const root = await harness.root(BACKGROUND_CONTEXT, {
		agent: {
			model: { provider: seededModel.provider, modelId: seededModel.id },
			maxTurns: 8,
		},
	});
	harness.resume(); // pick up any run the previous process left unfinished
	return {
		harness,
		root,
		faux,
		model: { provider: seededModel.provider, modelId: seededModel.id },
		storagePath,
		dataDir,
	};
}
