// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

/**
 * Reads the canonical Person document astro.config.mjs splices into the site's
 * structured data. There is no fallback copy, by decision (see "Canonical
 * identity" there), so whatever this cannot read stops the build.
 *
 * What it does not do is stop the build on one bad moment of the host: a
 * network error, a timeout, a 429 or a 5xx is asked again after a short pause.
 * Any other answer is the host's final word, and so is a document that is not
 * a Person node, so those fail on the attempt that received them.
 */
import { setTimeout as pause } from "node:timers/promises";

/** The wait before each further attempt: three of them, so four attempts. */
const PAUSES_MS = [1_000, 2_000, 4_000];

/**
 * How long one attempt may take, body included. With the pauses it bounds the
 * whole read at 47 seconds.
 */
const TIMEOUT_MS = 10_000;

/** A failure worth another attempt. */
class TransientError extends Error {}

/** One GET of the document, returning its text. */
async function readOnce(url, timeoutMs) {
	let response;
	try {
		response = await fetch(url, { signal: AbortSignal.timeout(timeoutMs) });
		if (response.ok) return await response.text();
	} catch (error) {
		// fetch says only "fetch failed" and keeps the reason in the cause.
		const reason = error.cause?.code ?? error.cause?.message;
		throw new TransientError(
			reason ? `${error.message} (${reason})` : error.message,
			{ cause: error },
		);
	}
	// Nothing reads this body, and left open it would hold the connection.
	await response.body?.cancel().catch(() => {});
	const { status } = response;
	const Failure = status === 429 || status >= 500 ? TransientError : Error;
	throw new Failure(`HTTP ${status}`);
}

/** Parses the document and refuses one that is not a Person node. */
function parsePerson(text) {
	const document = JSON.parse(text);
	// Parsing is not verifying: an error page can be valid JSON, and so is
	// `{}`. Without this, a document that parsed but is not the Person node
	// was spliced into the graph verbatim, leaving an entity with no `@id`
	// and no `@type`. The shape is checked, not the id: hard-coding the
	// canonical id here would put back the copy this arrangement removed.
	const id = document?.["@id"];
	if (document?.["@type"] !== "Person" || typeof id !== "string" || !id) {
		throw new Error(
			`the document is not a Person node ` +
				`(@type=${JSON.stringify(document?.["@type"])}, ` +
				`@id=${JSON.stringify(id)})`,
		);
	}
	return document;
}

/**
 * Fetches the canonical Person document, or throws the error that stops the
 * build, naming what the last attempt answered and how many were made.
 */
export async function fetchCanonicalPerson(
	url,
	{ pausesMs = PAUSES_MS, timeoutMs = TIMEOUT_MS } = {},
) {
	for (let attempt = 1; ; attempt++) {
		try {
			return parsePerson(await readOnce(url, timeoutMs));
		} catch (error) {
			const wait = pausesMs[attempt - 1];
			if (error instanceof TransientError && wait !== undefined) {
				console.warn(
					`[identity] attempt ${attempt}: ${error.message}, ` +
						`trying again in ${wait} ms`,
				);
				await pause(wait);
				continue;
			}
			const made = attempt === 1 ? "1 attempt" : `last of ${attempt} attempts`;
			throw new Error(
				`[identity] Canonical Person entity unusable: ` +
					`${error.message} (${made}). The build stops here on purpose: ` +
					`this site publishes the canonical identity or it does not build.`,
				{ cause: error },
			);
		}
	}
}
