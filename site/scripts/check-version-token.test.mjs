// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Tests the gate over the version token (scripts/check-version-token.mjs)
// and gen-llms.mjs's refusal of the token in frontmatter. Run with
// `pnpm run twins:test` (node --test), which the site lint runs too.
//
// The cases write a stand-in site (a server.json, a few pages, a dist/ tree
// and a declarations table) and run the real script in it, because the half
// that fails silently is the refusal: a shape that stops matching, or a dist
// walk that stops reading, leaves the gate green with nothing checked.
// gen-llms.mjs reads title and description verbatim, and so has to refuse the
// token there before it writes the site's llms index.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import {
	copyFileSync,
	mkdirSync,
	mkdtempSync,
	rmSync,
	writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { afterEach, beforeEach, describe, test } from "node:test";
import { fileURLToPath } from "node:url";

const SCRIPTS = dirname(fileURLToPath(import.meta.url));
const LIB = join(SCRIPTS, "..", "src", "lib", "version-token.mjs");
const CHECK = join(SCRIPTS, "check-version-token.mjs");
const GEN_LLMS = join(SCRIPTS, "gen-llms.mjs");

function write(path, content) {
	mkdirSync(dirname(path), { recursive: true });
	writeFileSync(path, content);
}

function page(body, front = "title: Page\ndescription: A page.") {
	return `---\n${front}\n---\n\n${body}\n`;
}

// A server.json carrying version at its top level, beside a package entry
// that names another.
function manifest(version) {
	return `${JSON.stringify(
		{
			name: "io.github.example/server",
			version,
			packages: [{ registryType: "npm", identifier: "pkg", version: "0.0.1" }],
		},
		null,
		2,
	)}\n`;
}

// The stand-in repository a case runs a copy of a script in.
function standIn() {
	const root = mkdtempSync(join(tmpdir(), "version-token-"));
	const site = join(root, "site");
	mkdirSync(join(site, "src", "lib"), { recursive: true });
	mkdirSync(join(site, "scripts"), { recursive: true });
	copyFileSync(LIB, join(site, "src", "lib", "version-token.mjs"));
	write(join(root, "server.json"), manifest("1.2.3"));
	return { root, site };
}

describe("check-version-token", () => {
	let root;
	let site;

	const declare = (declarations) =>
		write(
			join(site, "scripts", "version-literals.mjs"),
			`export const LITERAL_RELEASES = ${JSON.stringify(declarations)};\n`,
		);
	const addPage = (rel, content) =>
		write(join(site, "src", "content", "docs", rel), content);
	const addDist = (rel, content) => write(join(site, "dist", rel), content);

	function check(...args) {
		const result = spawnSync(
			process.execPath,
			[join(site, "scripts", "check-version-token.mjs"), ...args],
			{
				cwd: site,
				encoding: "utf8",
			},
		);
		return { status: result.status, output: result.stdout + result.stderr };
	}

	function passes(...args) {
		const { status, output } = check(...args);
		assert.equal(status, 0, output);
		return output;
	}

	function refused(reasons, args = []) {
		const { status, output } = check(...args);
		assert.equal(status, 1, output);
		for (const reason of reasons)
			assert.ok(
				output.includes(reason),
				`no ${JSON.stringify(reason)} in:\n${output}`,
			);
		return output;
	}

	beforeEach(() => {
		({ root, site } = standIn());
		copyFileSync(CHECK, join(site, "scripts", "check-version-token.mjs"));
		// The release being prepared, which the gate must not read.
		write(join(root, "VERSION"), "1.3.0\n");
		declare([]);
	});

	afterEach(() => {
		rmSync(root, { recursive: true, force: true });
	});

	test("the token in the body passes", () => {
		addPage(
			"install.mdx",
			page("Run `pkg@%%VERSION%%`; the current release is %%VERSION%%."),
		);
		addPage(
			"es/install.mdx",
			page("Ejecuta `pkg@%%VERSION%%`; la release actual es la %%VERSION%%."),
		);
		passes();
	});

	for (const front of [
		"title: Install %%VERSION%%\ndescription: A page.",
		"title: Page\ndescription: Install %%VERSION%% today.",
		'title: Page\ndescription: A page.\nfaq:\n  - q: "Which release?"\n    a: "%%VERSION%%"',
	]) {
		test(`the token in frontmatter is refused: ${JSON.stringify(front)}`, () => {
			addPage("install.mdx", page("Body.", front));
			refused(["install.mdx:", "frontmatter carries %%VERSION%%"]);
		});
	}

	for (const [line, shape] of [
		[
			"curl -O https://h/jmrplens/gitlab-mcp-server/releases/download/v1.2.3/bin",
			"download URL",
		],
		[
			'--certificate-identity "https://h/release.yml@refs/tags/v1.2.3"',
			"tag ref",
		],
		["docker pull ghcr.io/jmrplens/gitlab-mcp-server:1.2.3", "image tag"],
		['`"@jmrp.io/gitlab-mcp-server@1.0.0"`', "package pin"],
		["pip install jmrplens-gitlab-mcp-server==1.2.3", "package pin"],
		["# gitlab-mcp-server 1.2.3 (commit: ...)", "--version output"],
		["curl -fsSL https://h/install.sh | VERSION=v1.2.3 sh", "installer pin"],
		["$env:VERSION = 'v1.2.3'", "installer pin"],
		[
			"winget install jmrplens.gitlab-mcp-server --version 1.2.3",
			"--version pin",
		],
		[
			"dotnet tool install -g gitlab-mcp-server --version=1.2.3",
			"--version pin",
		],
		['  "version": "1.2.3",', "server output"],
		['  "build": "1.2.3+abcdef0",', "server output"],
		["The current release is **v1.2.3**.", "current release"],
		["Current version: 1.2.3.", "current release"],
		["while the latest release is 1.2.3.", "current release"],
		["El release actual es la **v1.2.3**.", "current release"],
		["Versión actual: 1.2.3.", "current release"],
		["mientras la última release sea la 1.2.3.", "current release"],
	]) {
		test(`a literal current release is refused: ${line}`, () => {
			addPage("install.mdx", page(`Intro.\n\n${line}`));
			refused([`install.mdx:8: ${shape} with a literal release`]);
		});
	}

	test("history is not refused", () => {
		addPage(
			"install.mdx",
			page(
				"The old spellings were removed in 1.0.0. From the first release after 1.2.3 a bundle\n" +
					"per system ships; up to 1.2.3 there is one. It was checked on 1.2.3 against the\n" +
					"release, and 1.1.0 stopped the process with a panic. Go 1.27.2 and GitLab 19.4.1 too.\n" +
					"Use the latest version of Node, 24.18.0 or newer; la versión actual de GitLab, 19.4.1.\n" +
					"Run `gitlab-mcp-server --version`; `node --version` prints 24.18.0.",
			),
		);
		passes();
	});

	const measured = {
		page: "install.mdx",
		text: "`dnx gitlab-mcp-server@1.0.0`",
		category: "measurement",
		reason: "measured",
	};

	test("a declared literal passes and excuses only its own line", () => {
		declare([measured]);
		addPage(
			"install.mdx",
			page("Measured with `dnx gitlab-mcp-server@1.0.0` cached."),
		);
		passes();
		addPage(
			"install.mdx",
			page(
				'Measured with `dnx gitlab-mcp-server@1.0.0` cached.\n\nPin `"@jmrp.io/gitlab-mcp-server@1.0.0"`.',
			),
		);
		refused(["install.mdx:8: package pin with a literal release"]);
		addPage(
			"es/install.mdx",
			page("Medido con `dnx gitlab-mcp-server@1.0.0` en caché."),
		);
		addPage(
			"install.mdx",
			page("Measured with `dnx gitlab-mcp-server@1.0.0` cached."),
		);
		refused(["es/install.mdx:6: package pin with a literal release"]);
	});

	test("a declaration that matches nothing is refused", () => {
		declare([measured]);
		addPage("install.mdx", page("The release is %%VERSION%%."));
		refused([
			"the declaration for install.mdx",
			"matches no literal release on that page",
		]);
	});

	for (const [change, reason] of [
		[{ reason: "" }, "has no reason"],
		[{ reason: "   " }, "has no reason"],
		[{ category: "history" }, 'has category "history"'],
		[{ category: null }, "has category null"],
		[{ category: undefined }, "has category undefined"],
	]) {
		test(`a declaration that ${reason} is refused`, () => {
			addPage(
				"install.mdx",
				page("Measured with `dnx gitlab-mcp-server@1.0.0` cached."),
			);
			const declaration = { ...measured, ...change };
			// JSON drops a member whose value is undefined, which is how a
			// declaration without a category is written.
			declare([declaration]);
			refused(["the declaration for install.mdx", reason]);
		});
	}

	test("a condition holds until the published release moves past it", () => {
		addPage(
			"start.mdx",
			page("Download the universal bundle while the latest release is 1.2.3."),
		);
		declare([
			{
				page: "start.mdx",
				text: "latest release is 1.2.3",
				category: "condition",
				reason: "per-OS bundles start after it",
			},
		]);
		passes();
		// VERSION has moved on to the release being prepared and changes
		// nothing; the published release moving on is what ends the condition.
		write(join(root, "VERSION"), "9.0.0\n");
		passes();
		write(join(root, "server.json"), manifest("1.2.4"));
		refused([
			"is a condition about 1.2.3 being the latest release, and the published release in server.json is 1.2.4",
		]);
	});

	test("a measurement stays whatever the published release", () => {
		addPage(
			"install.mdx",
			page("Measured with `dnx gitlab-mcp-server@1.0.0` cached."),
		);
		declare([measured]);
		write(join(root, "server.json"), manifest("4.0.0"));
		passes();
	});

	test("stats.version is refused", () => {
		addPage("about.mdx", page("Current version: **{stats.version}**."));
		refused(["about.mdx:6: {stats.version}"]);
	});

	test("a dist without the token and with the release passes", () => {
		addPage(
			"install/npm.mdx",
			page("Run `pkg@%%VERSION%%`; up to 1.2.3 it was `pkg@1.2.3`."),
		);
		addPage("index.mdx", page("Home."));
		// The copy button repeats a code block in data-code, so a page may
		// carry the release more often than it wrote it, never less.
		addDist(
			"install/npm/index.html",
			'<head><script type="application/ld+json">{"softwareVersion":"1.2.3"}</script></head>' +
				"<main><p>Run <code>pkg@1.2.3</code>; up to 1.2.3 it was <code>pkg@1.2.3</code>.</p>" +
				'<pre data-code="pkg@1.2.3"><code>pkg@1.2.3</code></pre></main>',
		);
		addDist("index.html", "<main><p>Home.</p></main>");
		addDist("llms.txt", "index (version 1.2.3)\n");
		assert.match(passes("--dist"), /carries no %%VERSION%%/);
	});

	for (const rel of [
		"index.html",
		"llms.txt",
		"es/llms.txt",
		"_astro/page.js",
		"sitemap-0.xml",
	]) {
		test(`the token left in dist/${rel} is refused`, () => {
			addPage("index.mdx", page("Home."));
			addDist("index.html", "<p>Home.</p>");
			addDist(rel, "before %%VERSION%% after");
			refused([`dist/${rel}: carries %%VERSION%%`], ["--dist"]);
		});
	}

	test("a page whose release did not reach its HTML is refused", () => {
		addPage("install/npm.mdx", page("Run `pkg@%%VERSION%%`."));
		addPage("es/index.mdx", page("Release %%VERSION%%."));
		addDist(
			"install/npm/index.html",
			"<main><p>Run <code>pkg@</code>.</p></main>",
		);
		addDist("es/index.html", "<main><p>Release 1.2.3.</p></main>");
		const output = refused(
			[
				"dist/install/npm/index.html: carries 1.2.3 0 time(s) in <main>, fewer than the 1 install/npm.mdx writes",
			],
			["--dist"],
		);
		assert.ok(!output.includes("es/index.html"), output);
		rmSync(join(site, "dist", "install", "npm", "index.html"));
		refused(
			[
				"install/npm.mdx: writes %%VERSION%%, and dist/install/npm/index.html was not built",
			],
			["--dist"],
		);
	});

	test("the release outside <main> does not stand for the token", () => {
		// Every built page prints the release in the JSON-LD of its <head>, so
		// a page whose token became nothing still holds the number somewhere.
		addPage("install/npm.mdx", page("Run `pkg@%%VERSION%%`."));
		addDist(
			"install/npm/index.html",
			'<head><script type="application/ld+json">{"softwareVersion":"1.2.3"}</script></head>' +
				"<main><p>Run <code>pkg@</code>.</p></main>",
		);
		refused(
			["dist/install/npm/index.html: carries 1.2.3 0 time(s) in <main>"],
			["--dist"],
		);
	});

	test("history written as the release does not stand for the token", () => {
		// A page may write the published release literally as history; the
		// token beside it still has to become the release too.
		addPage(
			"install/npm.mdx",
			page("Run `pkg@%%VERSION%%`; removed in 1.2.3."),
		);
		addDist(
			"install/npm/index.html",
			"<main><p>Run <code>pkg@</code>; removed in 1.2.3.</p></main>",
		);
		refused(
			[
				"carries 1.2.3 1 time(s) in <main>, fewer than the 2 install/npm.mdx writes",
			],
			["--dist"],
		);
	});

	test("a built page without <main> is refused", () => {
		addPage("install/npm.mdx", page("Run `pkg@%%VERSION%%`."));
		addDist("install/npm/index.html", "<p>Run <code>pkg@1.2.3</code>.</p>");
		refused(["dist/install/npm/index.html: has no <main> element"], ["--dist"]);
	});

	test("--dist without a build is refused", () => {
		addPage("index.mdx", page("Home."));
		refused(["dist/ does not exist"], ["--dist"]);
	});

	test("the default mode reads dist when there is one", () => {
		addPage("index.mdx", page("Home."));
		passes();
		addDist("index.html", "<p>%%VERSION%%</p>");
		refused(["dist/index.html: carries %%VERSION%%"]);
	});

	test("an unreadable release stops the dist check", () => {
		addPage("index.mdx", page("Release %%VERSION%%."));
		addDist("index.html", "<main><p>Release v1.2.3.</p></main>");
		write(join(root, "server.json"), manifest("v1.2.3"));
		refused(["which is not a release"], ["--dist"]);
	});

	test("dist is held to the published release, not to VERSION", () => {
		// VERSION names the release being prepared (1.3.0 here); a build that
		// printed it would advertise a release nobody can download yet.
		addPage("install/npm.mdx", page("Run `pkg@%%VERSION%%`."));
		addDist(
			"install/npm/index.html",
			"<main><p>Run <code>pkg@1.3.0</code>.</p></main>",
		);
		refused(["carries 1.2.3 0 time(s) in <main>"], ["--dist"]);
	});
});

describe("gen-llms", () => {
	for (const key of ["title", "description"]) {
		test(`the token in the ${key} stops the index`, () => {
			const { root, site } = standIn();
			try {
				copyFileSync(GEN_LLMS, join(site, "scripts", "gen-llms.mjs"));
				const front =
					key === "title"
						? "title: Release %%VERSION%%\ndescription: The home page."
						: "title: Home\ndescription: Release %%VERSION%%.";
				write(
					join(site, "src", "content", "docs", "index.mdx"),
					page("Body.", front),
				);
				const result = spawnSync(
					process.execPath,
					[join(site, "scripts", "gen-llms.mjs"), "--check"],
					{
						encoding: "utf8",
					},
				);
				assert.equal(result.status, 1, result.stdout + result.stderr);
				assert.ok(
					result.stderr.includes(`frontmatter ${key} carries %%VERSION%%`),
					result.stderr,
				);
			} finally {
				rmSync(root, { recursive: true, force: true });
			}
		});
	}
});
