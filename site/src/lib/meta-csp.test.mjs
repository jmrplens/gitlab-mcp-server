// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { test } from "node:test";

import { inlineScriptHashes, policyFor, withPolicy } from "./meta-csp.mjs";

const sha = (/** @type {string} */ text) =>
	`'sha256-${createHash("sha256").update(text).digest("base64")}'`;
const page = (/** @type {string} */ head, body = "") =>
	`<!doctype html><html><head><meta charset="utf-8">${head}</head><body>${body}</body></html>`;

test("only the inline scripts a browser runs are hashed, as written", () => {
	const html = page(
		'<script> a() </script><script type="module">b()</script><script src="/x.js"></script><script type="application/ld+json">{"c":1}</script><script data-src="y">d()</script><script data-type="x" title="a > b">e()</script><script-widget>f()</script-widget>',
	);
	assert.deepEqual(
		inlineScriptHashes(html),
		[sha(" a() "), sha("b()"), sha("d()"), sha("e()")].sort((a, b) =>
			a.localeCompare(b, "en"),
		),
	);
});

test("a page without a policy gets script-src alone, right after the charset", () => {
	const out = withPolicy(page("<script>a()</script>"), "p");
	assert.ok(
		out.includes(
			`<meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="script-src 'self' 'wasm-unsafe-eval' ${sha("a()")}"><script>`,
		),
	);
});

test("a page with a policy keeps it, with hashes for 'unsafe-inline'", () => {
	const base =
		"default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'";
	const out = withPolicy(
		page(
			`<title>t</title><meta http-equiv="Content-Security-Policy" content="${base.replaceAll("'", "&#39;")}"/><script>a()</script>`,
		),
		"p",
	);
	assert.equal(out.match(/content-security-policy/gi)?.length, 1);
	assert.ok(
		out.includes(
			`<meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'wasm-unsafe-eval' ${sha("a()")}"><title>`,
		),
	);
	assert.equal(
		policyFor("", "script-src-attr 'none'"),
		"script-src-attr 'none'; script-src 'self' 'wasm-unsafe-eval'",
	);
});

test("a page the policy cannot be placed in stops the build", () => {
	assert.throws(() => withPolicy("<head></head>", "p"), /no <meta charset/);
	assert.throws(
		() => withPolicy('<script>a()</script><meta charset="utf-8">', "p"),
		/script before/,
	);
	assert.throws(
		() =>
			withPolicy(
				page('<meta content="x" http-equiv="Content-Security-Policy">'),
				"p",
			),
		/cannot read/,
	);
});

test("writing the policy twice changes nothing", () => {
	const once = withPolicy(page("<script>a()</script>"), "p");
	assert.equal(withPolicy(once, "p"), once);
});

test("text inside a quoted value is not an attribute", () => {
	assert.deepEqual(
		inlineScriptHashes(
			page(
				`<script title="a src=x type='application/json'">a()</script><script TYPE='application/json' title=">">{}</script>`,
			),
		),
		[sha("a()")],
	);
});

test("an empty script-src does not outrank the hashes", () => {
	assert.equal(
		policyFor("<script>a()</script>", "script-src; img-src 'self'"),
		`img-src 'self'; script-src 'self' 'wasm-unsafe-eval' ${sha("a()")}`,
	);
});
