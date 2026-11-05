// Client-side transcript: the conversation lives in the browser's own memory.
//
// The server only ever sends watch values (windowed transcripts + docs). This module merges what a
// client has already seen with every new value, keyed by entry id: order-preserving, duplicate-free,
// and with explicit "gap" markers wherever the client knows it misses entries (the watch window is
// bounded, so a disconnect can drop a middle piece). It is plain ES module code with no DOM, so the
// E2E suite can drive it in Node.
//
// Semantics of a gap: a view's `before` is the id of the entry just before its window. If we do not
// hold that entry, entries with ids <= `before` may exist that we lack; the gap is rendered between
// the newest entry we hold below it and the oldest entry we hold above it.

const FILL_LIMIT = 500;

export function createTranscript() {
	/** entry id -> entry */
	const entries = new Map();
	/** boundary ids: "entries with id <= boundary may be missing" */
	const boundaries = new Set();

	function mergeView(view) {
		let added = 0;
		for (const entry of view?.entries ?? []) {
			if (!entries.has(entry.id)) added++;
			entries.set(entry.id, entry);
		}
		if (typeof view?.before === "number" && !entries.has(view.before)) boundaries.add(view.before);
		resolveBoundaries();
		return added;
	}

	function mergeEntries(list) {
		let added = 0;
		for (const entry of list ?? []) {
			if (!entries.has(entry.id)) added++;
			entries.set(entry.id, entry);
		}
		resolveBoundaries();
		return added;
	}

	/** A boundary is resolved once we hold the entry it names; a fill that reached the start clears the rest. */
	function resolveBoundaries() {
		for (const boundary of [...boundaries]) {
			if (entries.has(boundary)) boundaries.delete(boundary);
		}
	}

	/** Sorted entry ids with a gap descriptor wherever a missing range starts. */
	function items() {
		const ids = [...entries.keys()].sort((a, b) => a - b);
		const output = [];
		const pendingGaps = [...boundaries].sort((a, b) => a - b);
		let gapIndex = 0;
		const pushGapsBelow = (limit) => {
			while (gapIndex < pendingGaps.length && pendingGaps[gapIndex] < limit) {
				output.push({ type: "gap", before: pendingGaps[gapIndex] });
				gapIndex++;
			}
		};
		for (const id of ids) {
			pushGapsBelow(id);
			output.push({ type: "entry", entry: entries.get(id) });
		}
		while (gapIndex < pendingGaps.length) {
			output.push({ type: "gap", before: pendingGaps[gapIndex] });
			gapIndex++;
		}
		return output;
	}

	/** Fill one gap by loading the entries at or below its boundary; pass the same HTTP loader the UI uses. */
	async function fillGap(gap, load) {
		const boundary = typeof gap === "number" ? gap : gap.before;
		const { items: fetched } = (await load({ before: boundary + 1, limit: FILL_LIMIT })) ?? {};
		const added = mergeEntries(fetched);
		if ((fetched?.length ?? 0) < FILL_LIMIT) {
			// The page was not full: nothing older can be missing below this boundary.
			for (const known of [...boundaries]) {
				if (known <= boundary) boundaries.delete(known);
			}
		}
		return added;
	}

	return {
		mergeView,
		mergeEntries,
		fillGap,
		items,
		has: (id) => entries.has(id),
		get: (id) => entries.get(id),
		count: () => entries.size,
		gaps: () => [...boundaries].sort((a, b) => a - b),
		ids: () => [...entries.keys()].sort((a, b) => a - b),
	};
}
