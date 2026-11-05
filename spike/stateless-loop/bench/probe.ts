// Probe: does the harness retain transcript entries (especially images) beyond the watch window?
import { mkdir, rm } from "node:fs/promises";
import { join } from "node:path";
import { BACKGROUND_CONTEXT } from "@earendil-works/chord/context";
import { AssistantEntry } from "@earendil-works/pi-durable";
import { openHarness, SPIKE_ROOT } from "../src/harness.ts";

const dir = join(SPIKE_ROOT, "data", "bench", "probe");
await rm(dir, { recursive: true, force: true });
await mkdir(dir, { recursive: true });
process.env.PI_SPIKE_DATA_DIR = dir;
const { harness, root } = await openHarness({ dataDir: dir });

function mb(n: number): number { return Math.round((n / 1048576) * 10) / 10; }
async function measure(label: string) {
	(globalThis as { gc?: () => void }).gc?.();
	await new Promise((r) => setTimeout(r, 150));
	(globalThis as { gc?: () => void }).gc?.();
	await new Promise((r) => setTimeout(r, 60));
	const m = process.memoryUsage();
	console.log(label, { rss: mb(m.rss), heapUsed: mb(m.heapUsed), heapTotal: mb(m.heapTotal) });
}
const image = (size: number) => Buffer.alloc(size, 7).toString("base64");
const msg = (data: string) => ({
	role: "assistant" as const, content: [{ type: "image" as const, data, mimeType: "image/png" }],
	api: "probe", provider: "probe", model: "probe",
	usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0, cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 } },
	stopReason: "stop" as const, timestamp: Date.now(),
});

const mode = process.argv[2] ?? "watch";
await measure(`${mode}-start`);
const watch = mode === "nowatch" ? undefined : await root.watch(BACKGROUND_CONTEXT);
let lastView: { entries: unknown[] } | undefined;
if (watch !== undefined) {
	lastView = watch.value as { entries: unknown[] };
	watch.start(async (call) => { if (call.kind === "value") lastView = call.value as { entries: unknown[] }; });
}
for (let i = 0; i < 500; i++) {
	await root.commit(async (tx) => {
		await tx.appendEntry(AssistantEntry, root.id, { model: [msg(image(64 * 1024))] } as never);
	}, BACKGROUND_CONTEXT);
	if (watch !== undefined) void lastView?.entries.length;
	await new Promise((r) => setTimeout(r, 5));
	if (i === 99 || i === 299) await measure(`${mode}-${i + 1}`);
}
await measure(`${mode}-500`);
if (watch !== undefined) {
	await watch.stop();
	await measure(`${mode}-500-after-stop`);
	await new Promise((r) => setTimeout(r, 2000));
	await measure(`${mode}-500-after-stop-2s`);
}
await harness.close(BACKGROUND_CONTEXT);
