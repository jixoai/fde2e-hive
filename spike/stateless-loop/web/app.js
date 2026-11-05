// The browser client: stateless server in, in-memory transcript out.
//
// Everything the page shows comes from `GET /api/state` plus the `GET /api/events` SSE stream. The
// transcript lives in this page's memory only (no localStorage involvement is needed); a reload
// rebuilds it from the server's watch window and fills older history on demand.
import { createTranscript } from "./transcript.js";

const state = {
	transcript: createTranscript(),
	view: undefined,
	conn: "connecting",
	bootId: "…",
	pid: "…",
	model: "…",
	storage: "…",
	pending: undefined, // { text, requestId } — a failed send is retried with the same requestId
	source: undefined,
	backoffMs: 500,
	lastError: "",
};

const el = (id) => document.getElementById(id);

// ── server I/O ────────────────────────────────────────────────────────────────

async function fetchState() {
	const response = await fetch("/api/state", { cache: "no-store" });
	if (!response.ok) throw new Error(`state ${response.status}`);
	const snapshot = await response.json();
	applySnapshot(snapshot);
}

function applySnapshot(snapshot) {
	state.bootId = snapshot.bootId;
	state.pid = snapshot.pid;
	state.model = `${snapshot.model.provider}/${snapshot.model.modelId}`;
	state.storage = snapshot.storage;
	state.view = snapshot.view;
	state.transcript.mergeView(snapshot.view);
	render();
}

function connect() {
	const source = new EventSource("/api/events");
	state.source = source;
	source.onopen = () => {
		state.conn = "live";
		state.backoffMs = 500;
		render();
	};
	source.onmessage = (message) => {
		let frame;
		try {
			frame = JSON.parse(message.data);
		} catch {
			return;
		}
		if (frame.type === "value") {
			state.view = frame.value;
			state.transcript.mergeView(frame.value);
			render();
		}
	};
	source.onerror = () => {
		source.close();
		state.conn = "down";
		render();
		const wait = state.backoffMs;
		state.backoffMs = Math.min(state.backoffMs * 2, 8000);
		setTimeout(async () => {
			try {
				await fetchState(); // reconnect: snapshot first, then the stream
			} catch {
				/* keep backing off */
			}
			connect();
		}, wait);
	};
}

async function send() {
	const textarea = el("text");
	const text = textarea.value.trim();
	if (text.length === 0) return;
	// Reuse the requestId of the last failed attempt for the same text: the server dedupes it.
	const requestId =
		state.pending !== undefined && state.pending.text === text ? state.pending.requestId : crypto.randomUUID();
	state.pending = { text, requestId };
	const button = el("send");
	button.disabled = true;
	try {
		const response = await fetch("/api/input", {
			method: "POST",
			headers: { "content-type": "application/json" },
			body: JSON.stringify({ text, requestId }),
		});
		const body = await response.json().catch(() => ({}));
		if (!response.ok) throw new Error(body.error ?? `HTTP ${response.status}`);
		state.pending = undefined;
		textarea.value = "";
		toast(`已提交 submission #${body.submissionId}（requestId ${requestId.slice(0, 8)}…）`);
	} catch (error) {
		toast(`发送失败：${error.message}。再次点发送会用同一 requestId 重试。`, true);
	} finally {
		button.disabled = false;
	}
}

async function loadEntries({ before, limit }) {
	const response = await fetch(`/api/entries?before=${before}&limit=${limit}`, { cache: "no-store" });
	if (!response.ok) throw new Error(`entries ${response.status}`);
	return response.json();
}

async function fillGap(boundary) {
	try {
		await state.transcript.fillGap(boundary, loadEntries);
		render();
	} catch (error) {
		toast(`补洞失败：${error.message}`, true);
	}
}

// ── rendering ────────────────────────────────────────────────────────────────

function textOf(content) {
	if (typeof content === "string") return content;
	if (!Array.isArray(content)) return "";
	return content
		.map((block) => (block && block.type === "text" ? String(block.text ?? "") : ""))
		.join("");
}

function messageOf(entry) {
	return Array.isArray(entry.model) && entry.model.length > 0 ? entry.model[0] : undefined;
}

function truncate(text, limit = 600) {
	return text.length > limit ? `${text.slice(0, limit)}…` : text;
}

function div(className, ...children) {
	const node = document.createElement("div");
	node.className = className;
	for (const child of children) {
		if (child === undefined || child === null) continue;
		node.append(typeof child === "string" ? document.createTextNode(child) : child);
	}
	return node;
}

function live() {
	return state.view?.docs?.["pi.live"] ?? {};
}

function toolResultByCallId() {
	const map = new Map();
	for (const item of state.transcript.items()) {
		if (item.type !== "entry" || item.entry.kind !== "pi.tool-result") continue;
		const message = messageOf(item.entry);
		if (message?.toolCallId !== undefined) map.set(message.toolCallId, item.entry);
	}
	return map;
}

function toolCard(call, results) {
	const slot = (live().tools ?? []).find((candidate) => candidate.callId === call.id);
	const done = results.has(call.id);
	const status = done ? "done" : slot?.status === "running" ? "running" : "pending";
	const card = div(`tool tool-${status}`);
	card.append(div("tool-head", div("tool-name", `⚙ ${call.name}`), div("tool-status", status)));
	card.append(div("tool-args", truncate(JSON.stringify(call.arguments ?? {}), 300)));
	if (typeof slot?.output === "string" && slot.output.length > 0 && status !== "done") {
		card.append(div("tool-output", truncate(slot.output, 400)));
	}
	return card;
}

function renderEntry(entry) {
	const message = messageOf(entry);
	if (entry.kind === "pi.user") return div("row row-user", div("bubble bubble-user", textOf(message?.content)));
	if (entry.kind === "pi.system") {
		const sections = message?.sections ?? {};
		const preview = Object.entries(sections)
			.map(([key, value]) => `${key}: ${typeof value === "string" ? value : JSON.stringify(value)}`)
			.join("\n");
		return div("row row-note", div("note", `system · ${truncate(preview || textOf(message?.content), 300)}`));
	}
	if (entry.kind === "pi.assistant") {
		const aborted = message?.stopReason === "aborted";
		const bubble = div(`bubble bubble-assistant${aborted ? " bubble-aborted" : ""}`);
		const results = toolResultByCallId();
		for (const block of message?.content ?? []) {
			if (block.type === "text" && block.text.length > 0) bubble.append(div("text", block.text));
			else if (block.type === "thinking") bubble.append(div("thinking", block.thinking));
			else if (block.type === "toolCall") bubble.append(toolCard(block, results));
		}
		if (aborted) bubble.append(div("aborted-note", "（被 kill 打断的尝试，已作为 aborted 条目保留）"));
		return div("row row-assistant", bubble);
	}
	if (entry.kind === "pi.tool-result") {
		const isError = message?.isError === true;
		return div(
			"row row-toolresult",
			div(`bubble bubble-toolresult${isError ? " tool-error" : ""}`, `tool-result · ${message?.toolName ?? "?"}`, div("text", truncate(textOf(message?.content), 500))),
		);
	}
	if (entry.kind === "pi.compaction") return div("row row-note", div("note", "compaction · 上下文已压缩"));
	if (entry.kind === "pi.reset") return div("row row-note", div("note", "reset · 新上下文开始"));
	const data = entry.data ?? entry.detail;
	return div(
		"row row-note",
		div("note", `${entry.kind}${data === undefined ? "" : ` · ${truncate(JSON.stringify(data), 200)}`}`),
	);
}

function renderPartial() {
	const generation = live().generation;
	if (generation === undefined) return undefined;
	const blocks = generation.message?.content ?? [];
	const text = blocks
		.map((block) => (block.type === "text" ? block.text : ""))
		.join("");
	const toolCall = blocks.find((block) => block.type === "toolCall");
	const bubble = div("bubble bubble-assistant bubble-streaming");
	if (text.length > 0) bubble.append(div("text", text));
	const results = toolResultByCallId();
	if (toolCall !== undefined) bubble.append(toolCard(toolCall, results));
	bubble.append(div("streaming-cursor", "▌"));
	const retry = generation.retry;
	if (retry !== undefined) {
		bubble.append(div("retry-note", `第 ${generation.attempt} 次尝试失败，${Math.max(0, retry.at - Date.now())} ms 后重试`));
	}
	return div("row row-assistant", bubble);
}

function render() {
	el("conn").className = `conn conn-${state.conn}`;
	el("conn").textContent = state.conn === "live" ? "● 已连接" : state.conn === "down" ? "● 已断开" : "● 连接中";
	el("boot").textContent = String(state.bootId).slice(0, 8);
	el("pid").textContent = String(state.pid);
	el("model").textContent = state.model;
	el("storage").textContent = state.storage;
	el("banner").classList.toggle("hidden", state.conn !== "down");

	const container = el("messages");
	const nearBottom = container.scrollHeight - container.scrollTop - container.clientHeight < 80;
	container.textContent = "";
	const items = state.transcript.items();
	if (items.length === 0 && live().generation === undefined) {
		container.append(div("placeholder", "进程可任意杀掉，重启后会话从这里继续 —— 发一条消息试试。"));
	}
	for (const item of items) {
		if (item.type === "gap") {
			const button = document.createElement("button");
			button.className = "gap";
			button.textContent = `⋯ 这里有缺口（缺失条目 id ≤ ${item.before}）· 点击补洞`;
			button.addEventListener("click", () => void fillGap(item.before));
			container.append(div("row row-gap", button));
		} else {
			container.append(renderEntry(item.entry));
		}
	}
	const partial = renderPartial();
	if (partial !== undefined) container.append(partial);
	const failure = live().runFailure;
	if (failure !== undefined) {
		container.append(div("row row-note", div("note note-error", `runFailure · ${failure.reason}${failure.detail ? ` · ${truncate(JSON.stringify(failure.detail), 200)}` : ""}`)));
	}
	const inbox = state.view?.docs?.["pi.inbox"]?.items ?? [];
	if (inbox.length > 0) container.append(div("row row-note", div("note", `队列中还有 ${inbox.length} 条输入`)));
	if (nearBottom) container.scrollTop = container.scrollHeight;
}

let toastTimer;
function toast(text, isError = false) {
	const node = el("toast");
	node.textContent = text;
	node.classList.toggle("toast-error", isError);
	node.classList.remove("hidden");
	clearTimeout(toastTimer);
	toastTimer = setTimeout(() => node.classList.add("hidden"), 6000);
}

// ── wiring ───────────────────────────────────────────────────────────────────

el("send").addEventListener("click", () => void send());
el("text").addEventListener("keydown", (event) => {
	if (event.key === "Enter" && !event.shiftKey) {
		event.preventDefault();
		void send();
	}
});

await fetchState();
connect();
