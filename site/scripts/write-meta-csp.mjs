// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Allows each page's inline scripts by hash (src/lib/meta-csp.mjs). A step of
// postbuild, after the one that rewrites the HTML: the hashes are of the bytes
// that are served.
import { fileURLToPath } from "node:url";

import { writePolicies } from "../src/lib/meta-csp.mjs";

const { pages, scripts } = writePolicies(
	fileURLToPath(new URL("../dist", import.meta.url)),
);
console.log(
	`meta-csp: ${pages} pages allow ${scripts} distinct inline scripts by hash`,
);
