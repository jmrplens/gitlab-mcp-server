// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Unit tests for the reader of the published release and the remark plugin
// (src/lib/version-token.mjs). Run with `pnpm run twins:test` (node --test),
// which the site lint runs too.
//
// A page writes %%VERSION%% where it means the release you install today,
// and the build replaces it with the published release: the top-level
// version of the repository's server.json, which the release workflow stamps
// once the release is out. VERSION is not read, because it names the release
// being prepared. These cases hand the plugin a Markdown tree carrying the
// token in every place a page can hold one (prose, inline code, a fenced
// block and its meta, a table cell, link and image URLs, an MDX attribute,
// string and template literals of an MDX expression) and read the tree back.
// The build itself only shows that the pages this repository has today come
// out right; it cannot show that a node type no page uses yet would.
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, test } from "node:test";

import {
	VERSION_TOKEN,
	readRelease,
	remarkVersionToken,
	substituteVersionToken,
} from "./version-token.mjs";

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

describe("remarkVersionToken", () => {
	test("replaces the token wherever a page can hold it", () => {
		const t = VERSION_TOKEN;
		const tree = {
			type: "root",
			children: [
				{
					type: "paragraph",
					children: [
						{ type: "text", value: `the current release is ${t}.` },
						{ type: "inlineCode", value: `pkg@${t}` },
						{
							type: "link",
							url: `https://h/releases/download/v${t}/a`,
							title: `v${t}`,
							children: [{ type: "text", value: `release ${t}` }],
						},
						{ type: "image", url: `/shot-${t}.png`, alt: `shot ${t}` },
					],
				},
				{
					type: "code",
					lang: "bash",
					meta: `title="install ${t}"`,
					value: `VERSION=v${t} sh`,
				},
				{
					type: "table",
					children: [
						{
							type: "tableRow",
							children: [
								{
									type: "tableCell",
									children: [{ type: "text", value: `Stable, v${t}` }],
								},
							],
						},
					],
				},
				{ type: "definition", identifier: "r", url: `https://h/tag/v${t}` },
				{
					type: "mdxJsxFlowElement",
					name: "Card",
					children: [],
					attributes: [
						{ type: "mdxJsxAttribute", name: "title", value: `Release ${t}` },
						{
							type: "mdxJsxAttribute",
							name: "note",
							value: {
								type: "mdxJsxAttributeValueExpression",
								value: `"${t}"`,
								data: {
									estree: {
										type: "Program",
										body: [
											{
												type: "ExpressionStatement",
												expression: {
													type: "Literal",
													value: t,
													raw: `"${t}"`,
												},
											},
										],
									},
								},
							},
						},
					],
				},
				{
					type: "mdxFlowExpression",
					value: `\`v${t}\``,
					data: {
						estree: {
							type: "Program",
							body: [
								{
									type: "ExpressionStatement",
									expression: {
										type: "TemplateLiteral",
										expressions: [],
										quasis: [
											{
												type: "TemplateElement",
												tail: true,
												value: { raw: `v${t}`, cooked: `v${t}` },
											},
										],
									},
								},
							],
						},
					},
				},
				{
					type: "text",
					value: "removed in 3.0.0",
					position: { start: { line: 9, column: 1, offset: 80 } },
				},
			],
		};
		remarkVersionToken({ version: "9.8.7" })(tree);
		assert.ok(!JSON.stringify(tree).includes(VERSION_TOKEN));
		const [paragraph, code, table, definition, card, expression, historical] =
			tree.children;
		const [text, inline, link, image] = paragraph.children;
		assert.equal(text.value, "the current release is 9.8.7.");
		assert.equal(inline.value, "pkg@9.8.7");
		assert.equal(link.url, "https://h/releases/download/v9.8.7/a");
		assert.equal(link.title, "v9.8.7");
		assert.equal(link.children[0].value, "release 9.8.7");
		assert.equal(image.url, "/shot-9.8.7.png");
		assert.equal(image.alt, "shot 9.8.7");
		assert.equal(code.meta, 'title="install 9.8.7"');
		assert.equal(code.value, "VERSION=v9.8.7 sh");
		assert.equal(
			table.children[0].children[0].children[0].value,
			"Stable, v9.8.7",
		);
		assert.equal(definition.url, "https://h/tag/v9.8.7");
		const [title, note] = card.attributes;
		assert.equal(title.value, "Release 9.8.7");
		const literal = note.value.data.estree.body[0].expression;
		assert.deepEqual([literal.value, literal.raw], ["9.8.7", '"9.8.7"']);
		const quasi = expression.data.estree.body[0].expression.quasis[0].value;
		assert.deepEqual([quasi.raw, quasi.cooked], ["v9.8.7", "v9.8.7"]);
		assert.equal(historical.value, "removed in 3.0.0");
		assert.equal(historical.position.start.line, 9);
	});

	test("without options reads the published release", () => {
		const want = JSON.parse(
			readFileSync(new URL("../../../server.json", import.meta.url), "utf8"),
		).version;
		const tree = {
			type: "root",
			children: [{ type: "text", value: VERSION_TOKEN }],
		};
		remarkVersionToken()(tree);
		assert.equal(tree.children[0].value, want);
	});
});

describe("substituteVersionToken", () => {
	test("counts what it changed and survives a cycle", () => {
		const node = {
			type: "text",
			value: `a ${VERSION_TOKEN} b ${VERSION_TOKEN}`,
			other: "no token",
		};
		const tree = { type: "root", children: [node, node] };
		node.parent = tree;
		const changed = substituteVersionToken(tree, "1.2.3");
		assert.deepEqual(
			{ changed, value: node.value, other: node.other },
			{ changed: 1, value: "a 1.2.3 b 1.2.3", other: "no token" },
		);
	});
});

describe("readRelease", () => {
	let scratch;
	let path;

	beforeEach(() => {
		scratch = mkdtempSync(join(tmpdir(), "version-token-"));
		path = join(scratch, "server.json");
	});

	afterEach(() => {
		rmSync(scratch, { recursive: true, force: true });
	});

	for (const version of ["3.2.0", "3.2.0-rc.1", "10.0.0+build.7"]) {
		test(`takes the top-level version ${version} of server.json`, () => {
			writeFileSync(path, manifest(version));
			assert.equal(readRelease(path), version);
		});
	}

	for (const version of [
		undefined,
		"",
		" 3.2.0",
		"v3.2.0",
		"3.2",
		"3.2.0\n",
		VERSION_TOKEN,
		3,
		["3.2.0"],
	]) {
		test(`refuses ${JSON.stringify(version) ?? "no version"}, which is not a release`, () => {
			const content = JSON.parse(manifest("0.0.0"));
			if (version === undefined) delete content.version;
			else content.version = version;
			writeFileSync(path, JSON.stringify(content));
			assert.throws(
				() => readRelease(path),
				(error) =>
					error.message.includes("which is not a release") &&
					error.message.includes(path),
			);
		});
	}

	test("refuses a file that is not JSON", () => {
		writeFileSync(path, "3.2.0\n");
		assert.throws(
			() => readRelease(path),
			(error) => error.message.includes(`${path} is not JSON`),
		);
	});

	test("names a missing file", () => {
		assert.throws(
			() => readRelease(path),
			(error) => error.message.includes(`cannot read ${path}`),
		);
	});
});
