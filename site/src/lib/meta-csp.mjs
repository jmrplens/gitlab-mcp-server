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
 * An inline event handler (`onclick="..."`) or a `javascript:` link does not run
 * either: use a script. A blocked script fails in the console and nowhere else:
 * after changing Starlight, Pagefind or an inline script, look at a page,
 * search, the theme and language selects, a copy button and the phone menu in a
 * real browser.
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

// The quoted values of a start tag may hold a ">", and "</script foo>" closes
// the element too.
const SCRIPT =
	/<script(?=[\s/>])((?:"[^"]*"|'[^']*'|[^"'>])*)>([\s\S]*?)<\/script(?=[\s/>])[^>]*>/gi;
const ATTRIBUTE =
	/([^\s"'<>/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'<>]+)))?/g;
const CHARSET = /<meta\s+charset=["']?utf-8["']?\s*\/?>/i;
const META_CSP =
	/<meta\s+http-equiv=["']?content-security-policy["']?\s+content="([^"]*)"\s*\/?>/i;
const ANY_META_CSP = /http-equiv=["']?content-security-policy/i;
const REDIRECT_STUB = /<meta\s+http-equiv=["']?refresh\b/i;
/**
 * The attributes of a start tag, by lower-case name. Text inside a quoted value
 * is never read as an attribute.
 * @param {string} attrs
 * @returns {Map<string, string>}
 */
function attributesOf(attrs) {
	const found = new Map();
	for (const [, name, double, single, bare] of attrs.matchAll(ATTRIBUTE)) {
		const key = name.toLowerCase();
		if (!found.has(key)) found.set(key, double ?? single ?? bare ?? "");
	}
	return found;
}

/**
 * The hash source of every inline script the browser would run, hashed as it
 * sits between the tags: a script element is raw text.
 * @param {string} html
 * @returns {string[]} sorted, without repeats
 */
export function inlineScriptHashes(html) {
	const hashes = new Set();
	for (const [, attrs, body] of html.matchAll(SCRIPT)) {
		const attributes = attributesOf(attrs);
		if (attributes.has("src")) continue;
		const type = (attributes.get("type") ?? "")
			.split(";")[0]
			.trim()
			.toLowerCase();
		if (!EXECUTABLE_TYPES.has(type)) continue;
		const digest = createHash("sha256").update(body, "utf8").digest("base64");
		hashes.add(`'sha256-${digest}'`);
	}
	return [...hashes].sort((a, b) => a.localeCompare(b, "en"));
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
		.filter(
			(directive) => directive && !/^script-src(?:\s|$)/i.test(directive),
		);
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
