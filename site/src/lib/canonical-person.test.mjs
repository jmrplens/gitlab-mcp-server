// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Unit tests for the canonical Person read (src/lib/canonical-person.mjs),
// against a local HTTP server that answers each request from a script.
// Run with `pnpm run twins:test` (node --test), which the site lint runs too.
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { describe, test } from "node:test";

import { fetchCanonicalPerson } from "./canonical-person.mjs";

const person = { "@type": "Person", "@id": "https://example.org/#person" };

const pausesMs = [10, 20, 30];

const answer =
	(status, body = "") =>
	(response) =>
		response.writeHead(status).end(body);
const ok = answer(200, JSON.stringify(person));

/**
 * Starts a server giving its nth request the nth answer, and the last one to
 * every request after that. The retry notices are collected, not printed.
 */
async function serve(t, ...answers) {
	const seen = { requests: 0, notices: [] };
	t.mock.method(console, "warn", (line) => seen.notices.push(line));
	const server = createServer((_request, response) => {
		const next = answers[Math.min(seen.requests, answers.length - 1)];
		seen.requests++;
		next(response);
	});
	await new Promise((listening) => server.listen(0, "127.0.0.1", listening));
	t.after(() => {
		server.closeAllConnections();
		server.close();
	});
	seen.url = `http://127.0.0.1:${server.address().port}/person.jsonld`;
	return seen;
}

describe("fetchCanonicalPerson", () => {
	const transient = [
		["a 503", answer(503)],
		["a 500", answer(500)],
		["a 429", answer(429)],
		["a dropped connection", (response) => response.destroy()],
		[
			"a body cut short",
			(response) => {
				response.writeHead(200, { "content-length": 1000 });
				response.write("{", () => response.destroy());
			},
		],
		["no answer before the timeout", () => {}],
	];
	for (const [name, first] of transient) {
		test(`asks again after ${name}`, async (t) => {
			const seen = await serve(t, first, ok);
			const read = await fetchCanonicalPerson(seen.url, {
				pausesMs,
				timeoutMs: 1_000,
			});
			assert.deepEqual(read, person);
			assert.equal(seen.requests, 2);
			assert.equal(seen.notices.length, 1);
		});
	}

	test("gives up on a host that keeps answering 503", async (t) => {
		const seen = await serve(t, answer(503));
		const start = performance.now();
		await assert.rejects(fetchCanonicalPerson(seen.url, { pausesMs }), {
			message:
				"[identity] Canonical Person entity unusable: HTTP 503 " +
				"(last of 4 attempts). The build stops here on purpose: this site " +
				"publishes the canonical identity or it does not build.",
		});
		const elapsed = performance.now() - start;
		assert.equal(seen.requests, 4);
		assert.ok(elapsed < 5_000, `took ${elapsed} ms`);
	});

	test("reports the last answer, not the first", async (t) => {
		const seen = await serve(t, answer(503), answer(404));
		await assert.rejects(
			fetchCanonicalPerson(seen.url, { pausesMs }),
			/unusable: HTTP 404 \(last of 2 attempts\)\./,
		);
		assert.equal(seen.requests, 2);
	});

	const final = [
		["a 404", answer(404), /unusable: HTTP 404 \(1 attempt\)\./],
		["a 403", answer(403), /unusable: HTTP 403 \(1 attempt\)\./],
		[
			"a body that does not parse",
			answer(200, "<html>"),
			/unusable: .*JSON.* \(1 attempt\)\./,
		],
		[
			"a document that is not a Person",
			answer(200, '{"@type":"Thing","@id":"x"}'),
			/unusable: the document is not a Person node \(@type="Thing", @id="x"\) \(1 attempt\)\./,
		],
		[
			"a Person without an id",
			answer(200, '{"@type":"Person"}'),
			/unusable: the document is not a Person node .* \(1 attempt\)\./,
		],
	];
	for (const [name, only, message] of final) {
		test(`fails at once on ${name}`, async (t) => {
			const seen = await serve(t, only, ok);
			await assert.rejects(
				fetchCanonicalPerson(seen.url, { pausesMs }),
				message,
			);
			assert.equal(seen.requests, 1);
			assert.deepEqual(seen.notices, []);
		});
	}
});
