// Stateless AgentLoop MVP — HTTP/SSE shell over the durable harness.
//
// The process is a shell: every fact it serves comes from the Harness (committed to SQLite) or from
// the watch value it just received. It does not hold per-client UI state; a client's transcript
// lives in the client's own memory (web/transcript.js).
import { readFile } from "node:fs/promises";
import { createServer, type ServerResponse } from "node:http";
import { randomUUID } from "node:crypto";
import { join } from "node:path";
import { BACKGROUND_CONTEXT } from "@earendil-works/chord/context";
import { openHarness, SPIKE_ROOT } from "./harness.ts";

const PORT = Number(process.env.PI_SPIKE_PORT ?? 13730);
const HOST = "127.0.0.1";
const DEBUG_WRITES = process.env.PI_SPIKE_DEBUG === "1";
const context = BACKGROUND_CONTEXT;

const { harness, root, model, storagePath } = await openHarness();
const bootId = randomUUID();

// One watch per process; its listener fans the committed value out to every connected client.
const watch = await root.watch(context);
type SseClient = (frame: unknown) => void;
const clients = new Set<SseClient>();
watch.start(async (call) => {
	if (call.kind !== "value") return;
	const frame = { type: "value", value: call.value, ops: call.ops };
	for (const client of [...clients]) client(frame);
});

const STATIC_FILES: Record<string, { file: string; type: string }> = {
	"/": { file: join(SPIKE_ROOT, "web", "index.html"), type: "text/html; charset=utf-8" },
	"/index.html": { file: join(SPIKE_ROOT, "web", "index.html"), type: "text/html; charset=utf-8" },
	"/app.js": { file: join(SPIKE_ROOT, "web", "app.js"), type: "text/javascript; charset=utf-8" },
	"/transcript.js": { file: join(SPIKE_ROOT, "web", "transcript.js"), type: "text/javascript; charset=utf-8" },
	"/style.css": { file: join(SPIKE_ROOT, "web", "style.css"), type: "text/css; charset=utf-8" },
};

function sendJson(res: ServerResponse, status: number, body: unknown): void {
	const text = JSON.stringify(body ?? null);
	res.writeHead(status, {
		"Content-Type": "application/json; charset=utf-8",
		"Cache-Control": "no-store",
		"Content-Length": Buffer.byteLength(text),
	});
	res.end(text);
}

async function readJsonBody(req: import("node:http").IncomingMessage): Promise<Record<string, unknown>> {
	const chunks: Buffer[] = [];
	let size = 0;
	for await (const chunk of req) {
		size += chunk.length;
		if (size > 1_000_000) throw new Error("body too large");
		chunks.push(chunk as Buffer);
	}
	if (chunks.length === 0) return {};
	const parsed: unknown = JSON.parse(Buffer.concat(chunks).toString("utf8"));
	return typeof parsed === "object" && parsed !== null ? (parsed as Record<string, unknown>) : {};
}

/** The live view: what a client merges into its own transcript. */
function currentView() {
	return watch.value;
}

async function handleApi(
	req: import("node:http").IncomingMessage,
	res: ServerResponse,
	url: URL,
): Promise<boolean> {
	if (url.pathname === "/api/health") {
		sendJson(res, 200, { ok: true, pid: process.pid, bootId, port: PORT });
		return true;
	}
	if (url.pathname === "/api/state") {
		sendJson(res, 200, {
			bootId,
			pid: process.pid,
			storage: storagePath,
			model,
			conversationId: root.id,
			entryWindowMin: 50,
			view: currentView() ?? null,
		});
		return true;
	}
	if (url.pathname === "/api/events") {
		res.writeHead(200, {
			"Content-Type": "text/event-stream; charset=utf-8",
			"Cache-Control": "no-store",
			Connection: "keep-alive",
		});
		const send: SseClient = (frame) => {
			try {
				res.write(`data: ${JSON.stringify(frame)}\n\n`);
			} catch {
				clients.delete(send);
			}
		};
		send({ type: "value", value: currentView() ?? null, ops: null });
		clients.add(send);
		const heartbeat = setInterval(() => {
			res.write(`: heartbeat ${Date.now()}\n\n`);
		}, 15_000);
		req.on("close", () => {
			clearInterval(heartbeat);
			clients.delete(send);
		});
		return true;
	}
	if (url.pathname === "/api/input" && req.method === "POST") {
		const body = await readJsonBody(req);
		const text = typeof body.text === "string" ? body.text : "";
		if (text.trim().length === 0) {
			sendJson(res, 400, { error: "text is required" });
			return true;
		}
		const requestId = typeof body.requestId === "string" && body.requestId.length > 0 ? body.requestId : randomUUID();
		// Durable idempotency: the same requestId finds the existing submission instead of a new one.
		const submission = await root.submit({ type: "input", content: text, requestId }, context);
		const record = await submission.status(context);
		sendJson(res, 200, { submissionId: submission.id, requestId, status: record.status });
		return true;
	}
	if (url.pathname === "/api/resume" && req.method === "POST") {
		harness.resume();
		sendJson(res, 200, { ok: true });
		return true;
	}
	if (url.pathname === "/api/submission") {
		const id = Number(url.searchParams.get("id"));
		if (!Number.isInteger(id)) {
			sendJson(res, 400, { error: "id is required" });
			return true;
		}
		const submission = await harness.submission(id as never, context);
		if (submission === undefined) {
			sendJson(res, 404, { error: "unknown submission" });
			return true;
		}
		const record = await submission.status(context);
		sendJson(res, 200, record);
		return true;
	}
	if (url.pathname === "/api/tasks") {
		const live = currentView().docs["pi.live"] as
			| { run?: { taskId?: number }; tools?: { taskId?: number }[] }
			| undefined;
		const ids = [live?.run?.taskId, ...(live?.tools ?? []).map((slot) => slot.taskId)].filter(
			(id): id is number => typeof id === "number",
		);
		const tasks = [];
		for (const id of ids) {
			const record = await harness.getTask(id as never, context);
			if (record === undefined) continue;
			tasks.push({
				id: record.id,
				kind: record.kind,
				status: record.state.status,
				restarts: record.restarts ?? 0,
				abortRequested: record.abortRequested,
			});
		}
		sendJson(res, 200, { tasks });
		return true;
	}
	if (url.pathname === "/api/entries") {
		const beforeParam = url.searchParams.get("before");
		const before = beforeParam === null ? undefined : Number(beforeParam);
		const limit = Math.min(Math.max(Number(url.searchParams.get("limit") ?? 50) || 50, 1), 500);
		const query = {
			order: "descending" as const,
			...(before !== undefined && Number.isInteger(before) ? { maxEntryId: before } : {}),
		};
		const page = await root.entries(query, limit, undefined, context);
		const items = page.items.filter((entry) => before === undefined || entry.id < before).reverse();
		sendJson(res, 200, { items });
		return true;
	}
	if (url.pathname === "/api/debug/write" && req.method === "POST" && DEBUG_WRITES) {
		// Debug-only: append a display entry without asking the model, to force watch windows to slide.
		const body = await readJsonBody(req);
		const text = typeof body.text === "string" ? body.text : "";
		const requestId = typeof body.requestId === "string" ? body.requestId : undefined;
		const submission = await root.submit(
			{ type: "write", entry: { kind: "spike.note", data: { text } }, ...(requestId === undefined ? {} : { requestId }) },
			context,
		);
		sendJson(res, 200, { submissionId: submission.id });
		return true;
	}
	return false;
}

const server = createServer((req, res) => {
	void (async () => {
		try {
			const url = new URL(req.url ?? "/", `http://${HOST}:${PORT}`);
			if (url.pathname.startsWith("/api/")) {
				if (await handleApi(req, res, url)) return;
				sendJson(res, 404, { error: "unknown endpoint" });
				return;
			}
			const file = STATIC_FILES[url.pathname];
			if (file !== undefined && req.method === "GET") {
				const bytes = await readFile(file.file);
				res.writeHead(200, {
					"Content-Type": file.type,
					"Cache-Control": "no-store",
					"Content-Length": bytes.length,
				});
				res.end(bytes);
				return;
			}
			res.writeHead(404, { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store" });
			res.end("not found\n");
		} catch (error) {
			if (!res.headersSent) sendJson(res, 500, { error: error instanceof Error ? error.message : String(error) });
			else res.end();
		}
	})();
});

server.listen(PORT, HOST, () => {
	console.log(`READY ${process.pid} ${bootId}`);
});

let shuttingDown = false;
async function shutdown(): Promise<void> {
	if (shuttingDown) return;
	shuttingDown = true;
	const hardExit = setTimeout(() => process.exit(0), 9_000);
	hardExit.unref();
	for (const client of [...clients]) clients.delete(client);
	await watch.stop().catch(() => {});
	await harness.close(context).catch(() => {});
	server.close();
	process.exit(0);
}
process.on("SIGTERM", () => void shutdown());
process.on("SIGINT", () => void shutdown());
