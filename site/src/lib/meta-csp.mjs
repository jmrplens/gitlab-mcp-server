// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// @ts-check
/**
 * Allows a page's inline scripts by hash instead of all of them.
 *
 * The response header of the site says `script-src 'self' 'unsafe-inline'`:
 * Starlight's theme bootstrap and Astro's islands are inline by design, and a
 * static site cannot mint a nonce per visit. So the header stops a script
 * from another origin and no inline one. A browser enforces every policy a
 * page carries, so a `<meta>` policy that names the hashes of the page's own
 * inline scripts closes that: a script injected later does not run.
 *
 * It is written after the build, from the bytes that are served. Every inline
 * script is hashed as it stands in the file, so there is no list to keep.
 * Astro's own `security.csp` hashes no `<script is:inline>`, and Starlight
 * writes several.
 *
 * A page that already has a `<meta>` policy keeps it, with the hashes in place
 * of 'unsafe-inline' in its script-src. A page without one gets a policy of
 * script-src alone, and the header keeps deciding the rest. Either way it goes
 * right after `<meta charset>`: a policy governs only what the parser meets
 * after it.
 *
 * Not affected: JSON-LD and other data blocks, which no browser runs; and
 * 'wasm-unsafe-eval', which Pagefind needs to search without its worker.
 *
 * An inline event handler (`onclick="..."`) or a `javascript:` link would be
 * blocked, so the build stops on one. A blocked script fails in the console
 * and nowhere else: after changing Starlight, Pagefind or an inline script,
 * look at a page, search, the theme and language selects, a copy button and
 * the phone menu in a real browser.
 */
import { createHash } from "node:crypto";
import { readFileSync, readdirSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const SCRIPT_SOURCES = ["'self'", "'wasm-unsafe-eval'"];

// A <script> of any other type is a data block: never run, never governed.
const EXECUTABLE_TYPES = new Set([
	"",
	"module",
	"importmap",
	"speculationrules",
	"text/javascript",
	"application/javascript",
	"application/ecmascript",
	"text/ecmascript",
]);

// "</script foo>" closes the element too.
const SCRIPT = /<script\b([^>]*)>([\s\S]*?)<\/script\b[^>]*>/gi;
const CHARSET = /<meta\s+charset=["']?utf-8["']?\s*\/?>/i;
const META_CSP =
	/<meta\s+http-equiv=["']?content-security-policy["']?\s+content="([^"]*)"\s*\/?>/i;
const ANY_META_CSP = /http-equiv=["']?content-security-policy/i;
const REDIRECT_STUB = /<meta\s+http-equiv=["']?refresh\b/i;
// A comment, a whole script element or one start tag, whichever comes first:
// quoted values may hold a ">", and neither a comment nor a script holds tags.
const MARKUP =
	/<!--[\s\S]*?--!?>|<script\b[^>]*>[\s\S]*?<\/script\b[^>]*>|<[a-z][a-z0-9-]*(?:\s+(?:"[^"]*"|'[^']*'|[^"'>])*)?>/gi;
const HANDLER = /\son[a-z]+\s*=/i;
const JS_URL = /\s(?:href|src|action|formaction)\s*=\s*["']?\s*javascript:/i;

/**
 * The hash source of every inline script the browser would run, hashed as it
 * sits between the tags: a script element is raw text.
 * @param {string} html
 * @returns {string[]} sorted, without repeats
 */
export function inlineScriptHashes(html) {
	const hashes = new Set();
	for (const [, attrs, body] of html.matchAll(SCRIPT)) {
		if (/\ssrc\s*=/i.test(attrs)) continue;
		const type = (/\btype\s*=\s*["']?([^"'\s>]*)/i.exec(attrs)?.[1] ?? "")
			.split(";")[0]
			.trim()
			.toLowerCase();
		if (!EXECUTABLE_TYPES.has(type)) continue;
		const digest = createHash("sha256").update(body, "utf8").digest("base64");
		hashes.add(`'sha256-${digest}'`);
	}
	return [...hashes].sort();
}

/**
 * The start tags that run code a hash cannot allow.
 * @param {string} html
 * @returns {string[]}
 */
export function inlineHandlers(html) {
	return (html.match(MARKUP) ?? []).filter((tag) => {
		if (/^<(?:!--|script\b)/i.test(tag)) return false;
		if (JS_URL.test(tag)) return true;
		// Outside quoted values: an alt text may say anything.
		return HANDLER.test(tag.replace(/"[^"]*"|'[^']*'/g, '""'));
	});
}

/**
 * The page's policy.
 * @param {string} html
 * @param {string} [base] the policy the page already carries
 * @returns {string}
 */
export function policyFor(html, base = "") {
	const script = ["script-src", ...SCRIPT_SOURCES, ...inlineScriptHashes(html)];
	const rest = base
		.split(";")
		.map((directive) => directive.trim())
		.filter((directive) => directive && !/^script-src\s/i.test(directive));
	return [...rest, script.join(" ")].join("; ");
}

/**
 * The page with its policy in <head>. Throws on a page it cannot place the
 * policy in, rather than ship one that governs nothing.
 * @param {string} html
 * @param {string} where for the error message
 * @returns {string}
 */
export function withPolicy(html, where) {
	const [handler] = inlineHandlers(html);
	if (handler) {
		throw new Error(
			`${where}: the policy would block ${handler.slice(0, 120)}`,
		);
	}
	const base = META_CSP.exec(html)?.[1].replaceAll("&#39;", "'");
	const page = html.replace(META_CSP, "");
	if (ANY_META_CSP.test(page)) {
		throw new Error(`${where}: a CSP meta element it cannot read`);
	}
	const charset = CHARSET.exec(page);
	if (!charset) throw new Error(`${where}: no <meta charset="utf-8">`);
	const at = charset.index + charset[0].length;
	if (/<script\b/i.test(page.slice(0, at))) {
		throw new Error(`${where}: a script before <meta charset>`);
	}
	const meta = `<meta http-equiv="Content-Security-Policy" content="${policyFor(page, base)}">`;
	return page.slice(0, at) + meta + page.slice(at);
}

/**
 * Writes the policy into every page of a build. Running it twice changes
 * nothing.
 * @param {string} root the build's directory
 * @returns {{ pages: number, scripts: number }}
 */
export function writePolicies(root) {
	const distinct = new Set();
	let pages = 0;
	for (const entry of readdirSync(root, { recursive: true })) {
		const name = String(entry);
		if (!name.endsWith(".html")) continue;
		const file = path.join(root, name);
		const html = readFileSync(file, "utf8");
		// A redirect stub runs nothing.
		if (REDIRECT_STUB.test(html)) continue;
		writeFileSync(file, withPolicy(html, name));
		for (const hash of inlineScriptHashes(html)) distinct.add(hash);
		pages += 1;
	}
	return { pages, scripts: distinct.size };
}

/**
 * The integration, for a build nothing rewrites afterwards. List it last, so
 * it reads what the others wrote. Where a postbuild step rewrites the HTML,
 * call writePolicies after that step instead: one space less in a script and
 * its hash no longer allows it.
 * @returns {import("astro").AstroIntegration}
 */
export function metaCsp() {
	return {
		name: "meta-csp",
		hooks: {
			"astro:build:done": ({ dir, logger }) => {
				const { pages, scripts } = writePolicies(fileURLToPath(dir));
				logger.info(
					`${pages} pages allow ${scripts} distinct inline scripts by hash`,
				);
			},
		},
	};
}
