// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Tests how scripts/check-i18n-code.mjs holds a Spanish page's code blocks to
// English. Run with `pnpm run twins:test` (node --test), which the site lint
// runs too.
//
// Issue 1110 decided that a code block on a Spanish page is the English
// block byte for byte, placeholders included, and that only its comments and
// the prose around it are translated, so the documented commands can be run
// from either language. The gate runs inside `pnpm run i18n:check`. The
// site's own pages only show that the blocks it carries today agree; they
// cannot show that a translated placeholder would be reported, which is the
// half that fails silently: a comment rule that swallows code, or a fence the
// reader stops recognising, leaves the gate green with nothing compared.
//
// Each case writes a stand-in site with an English page and its Spanish twin
// and runs the real script in it.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import {
	copyFileSync,
	mkdirSync,
	mkdtempSync,
	rmSync,
	symlinkSync,
	writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { afterEach, beforeEach, describe, test } from "node:test";
import { fileURLToPath } from "node:url";

const CHECK = join(
	dirname(fileURLToPath(import.meta.url)),
	"check-i18n-code.mjs",
);

const FENCE = "```";

function write(path, content) {
	mkdirSync(dirname(path), { recursive: true });
	writeFileSync(path, content);
}

// A page whose body starts on line 6: frontmatter is lines 1-4, line 5 is
// blank.
function page(body, title = "Page") {
	return `---\ntitle: ${title}\ndescription: A page.\n---\n\n${body}`;
}

// A fenced block as page text.
function block(info, body) {
	return `${FENCE}${info}\n${body.replace(/^\n+|\n+$/g, "")}\n${FENCE}\n`;
}

// The code point a message names, as U+XXXX.
function codePoint(char) {
	return `U+${char.codePointAt(0).toString(16).toUpperCase().padStart(4, "0")}`;
}

describe("check-i18n-code", () => {
	let scratch;
	let site;

	beforeEach(() => {
		scratch = mkdtempSync(join(tmpdir(), "check-i18n-code-"));
		site = join(scratch, "site");
		mkdirSync(join(site, "scripts"), { recursive: true });
		copyFileSync(CHECK, join(site, "scripts", "check-i18n-code.mjs"));
		mkdirSync(join(site, "src", "content", "docs", "es"), { recursive: true });
	});

	afterEach(() => {
		rmSync(scratch, { recursive: true, force: true });
	});

	function pair(en, es, rel = "page.mdx") {
		write(join(site, "src", "content", "docs", rel), en);
		write(join(site, "src", "content", "docs", "es", rel), es);
	}

	// An English page holding one block and its twin holding the Spanish
	// body.
	function blocks(info, en, es, esInfo = info) {
		pair(
			page(`Intro.\n\n${block(info, en)}`),
			page(`Introducción.\n\n${block(esInfo, es)}`),
		);
	}

	function check() {
		const result = spawnSync(
			process.execPath,
			[join(site, "scripts", "check-i18n-code.mjs")],
			{
				cwd: site,
				encoding: "utf8",
			},
		);
		return { status: result.status, output: result.stdout + result.stderr };
	}

	function passes() {
		const { status, output } = check();
		assert.equal(status, 0, output);
		assert.ok(output.includes("i18n code blocks OK"), output);
		return output;
	}

	function refused(...reasons) {
		const { status, output } = check();
		assert.equal(status, 1, output);
		assert.ok(output.includes("i18n code block check FAILED"), output);
		for (const reason of reasons)
			assert.ok(
				output.includes(reason),
				`no ${JSON.stringify(reason)} in:\n${output}`,
			);
		return output;
	}

	describe("what passes", () => {
		test("identical blocks pass and are counted", () => {
			blocks(
				"bash",
				"gitlab-mcp-server --version\n",
				"gitlab-mcp-server --version\n",
			);
			pair(page("No code.\n"), page("Sin código.\n"), "other/plain.md");
			assert.ok(passes().includes("every code block of 2 Spanish pages"));
		});

		test("the Spanish tree is never the English side of a pair", () => {
			// A page under es/ is a Spanish twin, so nothing below it is paired
			// as if it were English, not even a path that would find a twin of
			// its own.
			blocks("bash", "make build\n", "make build\n");
			write(
				join(site, "src", "content", "docs", "es", "es", "page.mdx"),
				page(block("bash", "make test\n")),
			);
			assert.ok(passes().includes("every code block of 1 Spanish pages"));
		});

		for (const [lang, en, es] of [
			[
				"bash",
				"# Start the server\ngitlab-mcp-server --http  # listen on 8080\n",
				"# Arranca el servidor,\n# en dos líneas\ngitlab-mcp-server --http    # escucha en 8080\n",
			],
			[
				"yaml",
				"image: gitlab-mcp-server  # the image\n",
				"image: gitlab-mcp-server # la imagen\n",
			],
			[
				"toml",
				'# Codex\ncommand = "gitlab-mcp-server"\n',
				'# Codex, en español\ncommand = "gitlab-mcp-server"\n',
			],
			[
				"nginx",
				"# Proxy\nlocation / { proxy_pass http://h; }\n",
				"# Proxy inverso\nlocation / { proxy_pass http://h; }\n",
			],
			[
				"powershell",
				"# Install\nwinget install x\n",
				"# Instalar\nwinget install x\n",
			],
			[
				"ini",
				"; unit\n[Service]\n# restart\nRestart=always\n",
				"; unidad\n[Service]\n# reinicio\nRestart=always\n",
			],
			[
				"typescript",
				"// the icon\nconst a = 1; // one\n/* a\n   block */ const b = 2;\n",
				"// el icono\nconst a = 1; // uno\n/* un\n   bloque\n   largo */ const b = 2;\n",
			],
			[
				"xml",
				"<!-- the plist -->\n<plist>\n</plist>\n",
				"<!-- la\n     plist -->\n<plist>\n</plist>\n",
			],
			[
				"markdown",
				"## Projects\n<!-- a note -->\n",
				"## Projects\n<!-- una nota -->\n",
			],
		]) {
			test(`translated comments pass in ${lang}`, () => {
				blocks(lang, en, es);
				passes();
			});
		}

		// `#` opens a comment only at the start of a word, an apostrophe in a
		// word opens no string, and a backslash escapes nothing inside single
		// quotes, so each of these trailing comments is a comment.
		for (const [lang, en, es] of [
			[
				"bash",
				'curl https://h/#frag "${v#x}" $#   # don\'t do this\n',
				'curl https://h/#frag "${v#x}" $#   # no hagas esto\n',
			],
			[
				"yaml",
				"title: It's ready  # the title\n",
				"title: It's ready  # el título\n",
			],
			[
				"bash",
				"echo 'C:\\' # a Windows path\n",
				"echo 'C:\\' # una ruta de Windows\n",
			],
		]) {
			test(`a hash inside a value or after an apostrophe is read right: ${JSON.stringify(en)}`, () => {
				blocks(lang, en, es);
				passes();
			});
		}

		test("mermaid labels are never compared", () => {
			blocks(
				"mermaid",
				"flowchart LR\n  A[Client] --> B[Server]\n",
				"flowchart LR\n  A[Cliente] --> B[Servidor]\n",
			);
			passes();
		});

		for (const lang of ["text", "markdown"]) {
			test(`a ${lang} block marked translated in both languages passes`, () => {
				blocks(
					`${lang} translated`,
					"List my GitLab projects\n",
					"Lista mis proyectos de GitLab\n",
				);
				passes();
			});
		}

		for (const [enInfo, esInfo] of [
			[
				'bash title="~/.bashrc or ~/.zshrc"',
				'bash title="~/.bashrc o ~/.zshrc"',
			],
			[
				"bash title='~/.bashrc or ~/.zshrc'",
				"bash title='~/.bashrc o ~/.zshrc'",
			],
		]) {
			test(`a title is a caption and may be translated: ${enInfo}`, () => {
				blocks(enInfo, "export A=1\n", "export A=1\n", esInfo);
				passes();
			});
		}

		test("a prose block may translate and reorder its prose around the code it quotes", () => {
			// A sentence in quotes is prose, "Server suggests:" names no key,
			// and a translation may put the quoted code in another order.
			blocks(
				"text translated",
				'gitlab_find_action → query: "list open merge requests"\n' +
					"→ read gitlab://tools, then merge_request.list (2 calls)\n" +
					'User types "mcp" → Server suggests: "group/gitlab-mcp-server"\n' +
					'daily_standup(project_id="42") → your last 24 hours\n',
				'gitlab_find_action → query: "listar merge requests abiertas"\n' +
					"→ leer merge_request.list después de gitlab://tools (2 llamadas)\n" +
					'El usuario escribe "mcp" → El servidor sugiere: "group/gitlab-mcp-server"\n' +
					'daily_standup(project_id="42") → tus últimas 24 horas\n',
			);
			passes();
		});

		for (const [info, en, es] of [
			[
				"text comments=hash",
				"frontend mcp\n  # The credential\n  bind *:443\n",
				"frontend mcp\n  # La credencial\n  bind *:443\n",
			],
			[
				"json comments=slash",
				'{\n  // the server\n  "a": 1\n}\n',
				'{\n  // el servidor\n  "a": 1\n}\n',
			],
		]) {
			test(`the comments option gives ${info.split(" ")[0]} a comment syntax`, () => {
				blocks(info, en, es);
				passes();
			});
		}

		test("the indentation of the fence is not part of the block", () => {
			const en = page(
				`1. Run:\n\n   ${FENCE}bash\n   make build\n     make test\n   ${FENCE}\n`,
			);
			const es = page(
				`<TabItem label="Linux">\n\n    ${FENCE}bash\n    make build\n      make test\n    ${FENCE}\n\n</TabItem>\n`,
			);
			pair(en, es);
			passes();
		});

		test("a longer fence holds a shorter one and tildes are fences", () => {
			const inner =
				"````markdown\n```bash\nls\n```\n````\n\n~~~yaml\na: 1\n~~~\n";
			pair(page(inner), page(inner));
			passes();
			const es =
				"````markdown\n```bash\nls -la\n```\n````\n\n~~~yaml\na: 1\n~~~\n";
			pair(page(inner), page(es));
			refused(
				"es/page.mdx:6 (page.mdx:6): the markdown block differs from English outside comments",
			);
		});

		test("frontmatter is not read for fences", () => {
			const frontEn =
				"---\ntitle: Page\ndescription: |\n  ```bash\n  a\n  ```\n---\n\n";
			const frontEs =
				"---\ntitle: Página\ndescription: |\n  ```bash\n  b\n  ```\n---\n\n";
			pair(`${frontEn}Text.\n`, `${frontEs}Texto.\n`);
			passes();
		});

		test("a backtick in the info string opens no fence", () => {
			// CommonMark: a backtick fence's info string carries no backtick,
			// so these lines are prose, translated like any other.
			pair(page("```x`y` is not a fence\n"), page("```x`y` no es una valla\n"));
			passes();
		});

		test("a tab separates a fence's language from its options as a space does", () => {
			blocks(
				"nginx\te2e=nginx",
				"server {}\n",
				"server {}\n",
				"nginx e2e=nginx",
			);
			passes();
		});

		test("a Spanish page with no English twin is left to the parity check", () => {
			blocks("bash", "make\n", "make\n");
			write(
				join(site, "src", "content", "docs", "es", "orphan.mdx"),
				page(block("bash", "otra cosa\n")),
			);
			write(
				join(site, "src", "content", "docs", "lonely.mdx"),
				page(block("bash", "make\n")),
			);
			assert.ok(passes().includes("every code block of 1 Spanish pages"));
		});

		test("a title naming comments is a caption", () => {
			blocks(
				'text title="comments=hash"',
				"a\n",
				"a\n",
				'text title="comments=ninguno"',
			);
			passes();
		});
	});

	describe("what is refused", () => {
		test("a page without frontmatter is read from its first line", () => {
			// The thematic break further down is not the end of a frontmatter.
			pair(
				"```bash\na\n```\n\n---\n\nText.\n",
				"```bash\nb\n```\n\n---\n\nTexto.\n",
			);
			refused(
				"es/page.mdx:1 (page.mdx:1): the bash block differs from English outside comments",
			);
		});

		test("a page in a subdirectory is named with forward slashes on every system", () => {
			// relative() writes backslashes on Windows; the finding names the
			// page as the repository does, whatever the system.
			pair(
				"```bash\na\n```\n",
				"```bash\nb\n```\n",
				join("install", "page.mdx"),
			);
			refused(
				"es/install/page.mdx:1 (install/page.mdx:1): the bash block differs from English outside comments",
			);
		});

		test("a site reached through a linked directory is still compared", () => {
			// macOS's temporary directory is one, below /var, which links to
			// /private/var. A junction is the link Windows lets anybody make.
			const linked = join(scratch, "linked");
			symlinkSync(site, linked, "junction");
			site = linked;
			blocks("bash", "a\n", "b\n");
			refused("the bash block differs from English outside comments");
		});

		test("a fence closes only on its own character", () => {
			blocks("text", "~~~\nA\n", "~~~\nB\n");
			refused(
				"the text block differs from English outside comments",
				"en 10: A",
				"es 10: B",
			);
		});

		test("a translated placeholder is refused with both lines", () => {
			pair(
				page(
					"Intro.\n\n" +
						'```json title="claude_desktop_config.json"\n' +
						"{\n" +
						'  "command": "/path/to/gitlab-mcp-server",\n' +
						'  "env": { "GITLAB_TOKEN": "glpat-your-token" }\n' +
						"}\n" +
						"```\n",
				),
				page(
					"Introducción, que ocupa\ndos líneas.\n\n" +
						'```json title="claude_desktop_config.json"\n' +
						"{\n" +
						'  "command": "/ruta/a/gitlab-mcp-server",\n' +
						'  "env": { "GITLAB_TOKEN": "glpat-tu-token" }\n' +
						"}\n" +
						"```\n",
				),
			);
			const output = refused(
				"es/page.mdx:9 (page.mdx:8): the json block differs from English outside comments (and 1 more differing line)",
				'en 10:   "command": "/path/to/gitlab-mcp-server",',
				'es 11:   "command": "/ruta/a/gitlab-mcp-server",',
			);
			assert.equal(output.split("differs from English").length - 1, 1, output);
		});

		for (const [en, es] of [
			['echo "the server # exited"\n', 'echo "el servidor # terminó"\n'],
			["echo 'a # b'\n", "echo 'a # c'\n"],
			['echo "say \\"hi # there\\""\n', 'echo "say \\"hi # allí\\""\n'],
			["echo a\\ #b\n", "echo a\\ #c\n"],
			[
				'--prompt="Summarize # the week"\n',
				'--prompt="Summarize # la semana"\n',
			],
			["url=http://h/#a\n", "url=http://h/#b\n"],
			["echo $'a # b'\n", "echo $'a # c'\n"],
			['echo $"a # b"\n', 'echo $"a # c"\n'],
		]) {
			test(`text inside quotes or after an escaped hash is code: ${JSON.stringify(en)}`, () => {
				blocks("bash", en, es);
				refused("the bash block differs from English outside comments");
			});
		}

		for (const lang of ["json", "http", "text", "unknownlang"]) {
			test(`a ${lang} block, which has no comments, is compared byte for byte`, () => {
				blocks(lang, "# a\nGET / HTTP/1.1\n", "# b\nGET / HTTP/1.1\n");
				refused(`the ${lang} block differs from English outside comments`);
			});
		}

		for (const [lang, en, es] of [
			["ini", "key=a ; b\n", "key=a ; c\n"],
			[
				"typescript",
				'const u = "http://h//x";\n',
				'const u = "http://h//y";\n',
			],
			["typescript", "const s = `a /* b */`;\n", "const s = `a /* c */`;\n"],
			[
				"typescript",
				"const s = 'it\\'s // a';\n",
				"const s = 'it\\'s // b';\n",
			],
			["xml", "<a>x</a>\n", "<a>y</a>\n"],
			["xml", "<!-- c --> <a>x</a>\n", "<!-- c --> <a>y</a>\n"],
			["xml", "<a>x</a> <!-- c -->\n", "<a>y</a> <!-- c -->\n"],
		]) {
			test(`a ${lang} comment rule does not reach past its own syntax: ${JSON.stringify(en)}`, () => {
				blocks(lang, en, es);
				refused(`the ${lang} block differs from English outside comments`);
			});
		}

		test("a blank line is code", () => {
			blocks("bash", "a\n\nb\n", "a\nb\n");
			refused(
				"the bash block differs from English outside comments",
				"en 10: ",
				"es 10: b",
			);
		});

		test("every other differing line is counted when the lines align", () => {
			blocks("bash", "a\nb\nc\nd\n", "x\nb\ny\nz\n");
			refused(
				"the bash block differs from English outside comments (and 2 more differing lines)",
			);
		});

		test("a line only one side carries is refused", () => {
			blocks("bash", "make\nmake test\n", "make\n");
			refused(
				"es/page.mdx:8 (page.mdx:8): the bash block differs",
				"en 10: make test",
				"es (the block ends)",
			);
			blocks("bash", "make\n", "make\nmake test\n");
			refused("en (the block ends)", "es 10: make test");
		});

		test("a prose block without the marker is refused", () => {
			blocks(
				"text",
				"List my GitLab projects\n",
				"Lista mis proyectos de GitLab\n",
			);
			refused(
				"es/page.mdx:8 (page.mdx:8): the text block differs from English outside comments",
				"en 9: List my GitLab projects",
				"es 9: Lista mis proyectos de GitLab",
			);
		});

		test("the marker on one side only is refused", () => {
			blocks("text translated", "List\n", "Lista\n", "text");
			refused(
				"es/page.mdx:8 (page.mdx:8): the fence options differ",
				"en: translated",
				"es: (none)",
			);
		});

		const quoted =
			'job.list → project_id: "42", state: "opened", job_id: 500\n' +
			'  ref: "main"\n' +
			"Read gitlab://tools/job.list, which names merge_request_iid\n";
		for (const [name, es, onlyEn, onlyEs] of [
			[
				"action ID",
				quoted.replace("job.list →", "job.listar →"),
				"job.list",
				"job.listar",
			],
			[
				"key at the start of a line",
				quoted.replace("  ref:", "  rama:"),
				"ref",
				"rama",
			],
			[
				"name in prose",
				quoted.replace(
					"names merge_request_iid",
					"nombra iid_de_merge_request",
				),
				"merge_request_iid",
				"iid_de_merge_request",
			],
			[
				"one of two",
				quoted.replace("job.list →", "job.list, job.list →"),
				"(none)",
				"job.list",
			],
			["key", quoted.replace("state:", "estado:"), "state", "estado"],
			[
				"value dropped",
				quoted.replace(", job_id: 500", ""),
				"job_id 500",
				"(none)",
			],
			[
				"quoted value",
				quoted.replace('"opened"', '"abierto"'),
				'"opened"',
				'"abierto"',
			],
			["number", quoted.replace("500", "501"), "500", "501"],
			[
				"URI",
				quoted.replace("gitlab://tools/job.list", "gitlab://tools/job.lista"),
				"gitlab://tools/job.list",
				"gitlab://tools/job.lista",
			],
		]) {
			test(`a prose block that changes the code it quotes is refused: ${name}`, () => {
				blocks("text translated", quoted, es);
				refused(
					"es/page.mdx:8 (page.mdx:8): the text block marked translated quotes code its twin does not",
					`    en: ${onlyEn}`,
					`    es: ${onlyEs}`,
				);
			});
		}

		test("the comments option must name a comment syntax", () => {
			blocks("text comments=semicolons", "a\n", "a\n");
			refused(
				"es/page.mdx:8 (page.mdx:8): comments=semicolons names no comment syntax; use hash, ini, slash or markup",
			);
		});

		test("the comments option still compares the code", () => {
			blocks(
				"text comments=hash",
				"bind *:443  # tls\n",
				"bind *:8443  # tls\n",
			);
			refused(
				"the text block differs from English outside comments",
				"en 9: bind *:443",
				"es 9: bind *:8443",
			);
		});

		test("a marker that excuses nothing is refused", () => {
			blocks("text translated", "gitlab://tools\n", "gitlab://tools\n");
			refused(
				"marked translated and identical to its twin; drop the marker from both fences",
			);
		});

		for (const lang of ["bash", "json", "mermaid"]) {
			for (const es of ["b\n", "a\n"]) {
				test(`a ${lang} block cannot be marked translated (Spanish ${JSON.stringify(es)})`, () => {
					blocks(`${lang} translated`, "a\n", es);
					const output = refused(
						`a ${lang} block cannot be marked translated; only text and markdown blocks hold prose`,
					);
					// One finding is the whole verdict on such a block.
					assert.ok(!output.includes("identical to its twin"), output);
				});
			}
		}

		test("other fence options must agree", () => {
			blocks('bash {2} title="x"', "a\nb\n", "a\nb\n", 'bash {1} title="y"');
			refused("the fence options differ", "en: {2}", "es: {1}");
		});

		// micromark, the parser that renders the site, ends a fence's language
		// only at a space or a tab, so a nonbreaking space folds the options
		// into the language: the page shows an unknown language, and
		// internal/testutil/docblocks, which reads fences as micromark does,
		// finds no e2e= key on the fence. Splitting on any white space, this
		// check used to read the language and the key and pass the page.
		for (const [name, char] of [
			["a nonbreaking space", "\u00a0"],
			["a narrow nonbreaking space", "\u202f"],
			["an ideographic space", "\u3000"],
		]) {
			test(`${name} in a fence is refused`, () => {
				blocks(`nginx${char}e2e=nginx`, "server {}\n", "server {}\n");
				refused(
					`\n  page.mdx:8: the fence holds ${codePoint(char)}`,
					`\n  es/page.mdx:8: the fence holds ${codePoint(char)}`,
					"only at a space or a tab",
				);
			});
		}

		test("a nonbreaking space inside a title is refused", () => {
			blocks('bash title="a\u00a0b"', "make\n", "make\n");
			refused(
				"\n  page.mdx:8: the fence holds U+00A0",
				"\n  es/page.mdx:8: the fence holds U+00A0",
			);
		});

		test("a nonbreaking space in the Spanish fence only is refused there alone", () => {
			blocks(
				"nginx e2e=nginx",
				"server {}\n",
				"server {}\n",
				"nginx\u00a0e2e=nginx",
			);
			const output = refused("\n  es/page.mdx:8: the fence holds U+00A0");
			assert.ok(!output.includes("\n  page.mdx:8: the fence holds"), output);
		});

		test("the language must agree", () => {
			blocks("bash", "make\n", "make\n", "sh");
			refused("es/page.mdx:8 (page.mdx:8): a sh block where English has bash");
			blocks("bash", "make\n", "make\n", "");
			refused("a plain block where English has bash");
		});

		test("a different number of blocks is refused without pairing", () => {
			pair(
				page(`${block("bash", "a\n")}\n${block("bash", "b\n")}`),
				page(block("bash", "z\n")),
				"guide/x.mdx",
			);
			const output = refused(
				"es/guide/x.mdx: 1 code blocks, guide/x.mdx has 2; blocks pair by their order",
			);
			assert.ok(!output.includes("differs from English"), output);
			// And the other way round: a block only the Spanish page carries.
			pair(
				page(block("bash", "a\n")),
				page(`${block("bash", "a\n")}\n${block("bash", "rm -rf /\n")}`),
				"guide/x.mdx",
			);
			refused(
				"es/guide/x.mdx: 2 code blocks, guide/x.mdx has 1; blocks pair by their order",
			);
		});

		test("an unclosed fence runs to the end of the page", () => {
			pair(
				page("```bash\nmake\n\nMore text.\n"),
				page("```bash\nmake\n\nMás texto.\n"),
			);
			refused(
				"the bash block differs from English outside comments",
				"en 9: More text.",
			);
		});

		test("every differing page is reported in path order", () => {
			pair(
				page(block("yaml", "a: 1\n")),
				page(block("yaml", "a: 2\n")),
				"two/three.md",
			);
			pair(page(block("bash", "b\n")), page(block("bash", "c\n")), "zeta.mdx");
			pair(page(block("bash", "a\n")), page(block("bash", "b\n")), "one.mdx");
			const output = refused(
				"es/one.mdx:6 (one.mdx:6)",
				"es/two/three.md:6 (two/three.md:6)",
				"es/zeta.mdx:6",
			);
			assert.ok(
				output.indexOf("es/one.mdx") < output.indexOf("es/two/three.md"),
				output,
			);
			assert.ok(
				output.indexOf("es/two/three.md") < output.indexOf("es/zeta.mdx"),
				output,
			);
		});
	});
});
