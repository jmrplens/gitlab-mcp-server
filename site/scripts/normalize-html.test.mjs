// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Tests the site's post-build pass over dist/ (scripts/normalize-html.mjs).
// Run with `pnpm run twins:test` (node --test), which the site lint runs too.
//
// The pass rewrites what html-validate refuses in the built pages, and since
// issue 1109 it also holds every page Astro writes for an entry of
// `redirects` to sending its reader somewhere: a redirect whose target this
// site does not serve fails the build. Astro puts the site's base in front of
// a redirect's source and not of its destination, so a destination written
// without the base builds into a stub that refreshes to a 404 on the
// published site, and the first build of the icons move did exactly that.
// Nothing else reads a stub's target, so this is the one place that can.
//
// Each case writes a stand-in dist/ tree and runs the real script in it.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import {
	copyFileSync,
	mkdirSync,
	mkdtempSync,
	readFileSync,
	rmSync,
	writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { afterEach, beforeEach, describe, test } from "node:test";
import { fileURLToPath } from "node:url";

const SCRIPT = join(
	dirname(fileURLToPath(import.meta.url)),
	"normalize-html.mjs",
);

function write(path, content) {
	mkdirSync(dirname(path), { recursive: true });
	writeFileSync(path, content);
}

// The page Astro writes for a redirect from source to target, as Astro
// writes it.
function stub(source, target) {
	return (
		`<!doctype html><title>Redirecting to: ${target}</title>` +
		`<meta http-equiv="refresh" content="0;url=${target}">` +
		'<meta name="robots" content="noindex">' +
		`<link rel="canonical" href="https://docs.jmrp.io${target}">` +
		`<body>\t<a href="${target}">Redirecting from <code>${source}</code> to <code>${target}</code></a></body>`
	);
}

describe("normalize-html", () => {
	let scratch;
	let site;
	let dist;

	beforeEach(() => {
		scratch = mkdtempSync(join(tmpdir(), "normalize-html-"));
		site = join(scratch, "site");
		mkdirSync(join(site, "scripts"), { recursive: true });
		copyFileSync(SCRIPT, join(site, "scripts", "normalize-html.mjs"));
		dist = join(site, "dist");
		write(join(dist, "index.html"), "<!DOCTYPE html><title>Home</title>\n");
		write(
			join(dist, "reference", "icons", "index.html"),
			"<!DOCTYPE html><title>Icons</title>\n",
		);
		write(
			join(dist, "es", "reference", "icons", "index.html"),
			"<!DOCTYPE html><title>Iconos</title>\n",
		);
		write(join(dist, "llms.txt"), "# llms\n");
	});

	afterEach(() => {
		rmSync(scratch, { recursive: true, force: true });
	});

	function run() {
		const result = spawnSync(
			process.execPath,
			[join(site, "scripts", "normalize-html.mjs")],
			{
				cwd: site,
				encoding: "utf8",
			},
		);
		return { status: result.status, output: result.stdout + result.stderr };
	}

	function redirect(rel, source, target) {
		const path = join(dist, rel, "index.html");
		write(path, stub(source, target));
		return path;
	}

	test("a redirect to a built page is normalised and passes", () => {
		const path = redirect(
			"capabilities/icons",
			"/gitlab-mcp-server/capabilities/icons/",
			"/gitlab-mcp-server/reference/icons/",
		);
		const { status, output } = run();
		assert.equal(status, 0, output);
		assert.match(output, /normalised 1 redirect page\(s\)/);
		const html = readFileSync(path, "utf8");
		assert.ok(html.startsWith("<!DOCTYPE html>"), html);
		assert.ok(html.includes("<title>Page moved</title>"), html);
		assert.ok(
			html.includes(
				"Redirecting from <code>/gitlab-mcp-server/capabilities/icons/</code> to <code>",
			),
			html,
		);
	});

	test("a Spanish redirect page reads in Spanish", () => {
		const path = redirect(
			"es/capabilities/icons",
			"/gitlab-mcp-server/es/capabilities/icons/",
			"/gitlab-mcp-server/es/reference/icons/",
		);
		const { status, output } = run();
		assert.equal(status, 0, output);
		const html = readFileSync(path, "utf8");
		assert.ok(html.includes("<title>Página trasladada</title>"), html);
		assert.ok(
			html.includes(
				"Redirigiendo de <code>/gitlab-mcp-server/es/capabilities/icons/</code> a " +
					"<code>/gitlab-mcp-server/es/reference/icons/</code>",
			),
			html,
		);
		assert.ok(!html.includes("Redirecting"), html);
	});

	for (const [name, target] of [
		["the site root", "/gitlab-mcp-server/"],
		["a page without its trailing slash", "/gitlab-mcp-server/reference/icons"],
		[
			"a page with a fragment",
			"/gitlab-mcp-server/reference/icons/#what-icon-does-the-server-itself-carry",
		],
		["a page with a query", "/gitlab-mcp-server/reference/icons/?x=1"],
		["a file", "/gitlab-mcp-server/llms.txt"],
		[
			"another site",
			"https://github.com/jmrplens/gitlab-mcp-server/blob/main/test/e2e/README.md",
		],
	]) {
		test(`a redirect to ${name} passes`, () => {
			redirect("old", "/gitlab-mcp-server/old/", target);
			const { status, output } = run();
			assert.equal(status, 0, output);
		});
	}

	test("a target without the base fails naming the page", () => {
		redirect(
			"capabilities/icons",
			"/gitlab-mcp-server/capabilities/icons/",
			"/reference/icons/",
		);
		const { status, output } = run();
		assert.equal(status, 1, output);
		assert.ok(
			output.includes(
				"dist/capabilities/icons/index.html redirects to /reference/icons/, which is outside /gitlab-mcp-server/",
			),
			output,
		);
	});

	// The third is a directory the build wrote with no page in it.
	for (const target of [
		"/gitlab-mcp-server/reference/gone/",
		"/gitlab-mcp-server/reference/icons/missing.txt",
		"/gitlab-mcp-server/reference/",
	]) {
		test(`a redirect to ${target}, which the site does not serve, fails`, () => {
			redirect("old", "/gitlab-mcp-server/old/", target);
			const { status, output } = run();
			assert.equal(status, 1, output);
			assert.ok(
				output.includes(
					`dist/old/index.html redirects to ${target}, a page this build does not hold`,
				),
				output,
			);
		});
	}

	test("every broken redirect is named", () => {
		redirect("a", "/gitlab-mcp-server/a/", "/a/");
		redirect("b", "/gitlab-mcp-server/b/", "/gitlab-mcp-server/b-gone/");
		const { status, output } = run();
		assert.equal(status, 1, output);
		assert.ok(output.includes("dist/a/index.html redirects to /a/"), output);
		assert.ok(
			output.includes(
				"dist/b/index.html redirects to /gitlab-mcp-server/b-gone/",
			),
			output,
		);
	});

	test("a page that is not a redirect is only cleaned", () => {
		const path = join(dist, "guide", "index.html");
		write(
			path,
			'<!DOCTYPE html><p>a<br/></br>b</p>   \n<a href="/elsewhere/">x</a>\t\n',
		);
		const { status, output } = run();
		assert.equal(status, 0, output);
		assert.equal(
			readFileSync(path, "utf8"),
			'<!DOCTYPE html><p>a<br>b</p>\n<a href="/elsewhere/">x</a>\n',
		);
		assert.match(output, /normalised 0 redirect page\(s\)/);
	});
});
