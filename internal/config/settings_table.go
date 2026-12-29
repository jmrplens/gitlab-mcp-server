// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

// settingsTable is every setting an operator can give this server, in the
// order the environment variable reference lists the variables; a setting
// only a flag carries sits beside the variables of its topic. See the
// comment that opens settings.go for who reads it and how to add a row.
//
// The Text fields are Markdown table cells, the English beside the Spanish:
// cmd/gen_settings_reference prints them as they are written here.
var settingsTable = []Setting{
	{
		Variable:   "GITLAB_URL",
		Flag:       "gitlab-url",
		Transport:  TransportBoth,
		EnvSection: EnvConnection,
		FlagType:   "list",
		Usage:      "GitLab instance URL, required in HTTP mode unless --allow-any-gitlab-url is passed. Repeat (or comma-separate) to publish several instances; the GITLAB-URL header then selects among them and is required, since choosing on the caller's behalf would send their token to an instance they never named",
		Default: Text{
			En: "`https://gitlab.com` on stdio; none in HTTP mode",
			Es: "`https://gitlab.com` en stdio; ninguno en modo HTTP",
		},
		Accepts: Text{
			En: "An `http://` or `https://` URL with a host and no query, fragment or `@` after the host, except one that opens the path (`/@org`). In HTTP mode, a comma-separated list",
			Es: "Una URL `http://` o `https://` con host y sin query, fragmento ni `@` después del host, salvo la que abre la ruta (`/@org`). En modo HTTP, una lista separada por comas",
		},
		Effect: Text{
			En: "On stdio, the instance the token is sent to. In HTTP mode, the instance or instances the deployment publishes: required unless `--allow-any-gitlab-url` is passed, and with several the `GITLAB-URL` request header is required and must name one of them. With `GITLAB_MCP_AUTH_MODE=oauth` every instance must be `https`, `http` being accepted only for a loopback host. A stdio server started by hand in a terminal with this or `GITLAB_TOKEN` unset once the dotenv files are read shows a first-run screen and waits for Enter instead of serving",
			Es: "En stdio, la instancia a la que se envía el token. En modo HTTP, la instancia o instancias que publica el despliegue: obligatoria salvo que se pase `--allow-any-gitlab-url`, y con varias la cabecera de petición `GITLAB-URL` es obligatoria y debe nombrar una de ellas. Con `GITLAB_MCP_AUTH_MODE=oauth` toda instancia debe ser `https`, y `http` solo se acepta para un host de loopback. Un servidor stdio arrancado a mano en una terminal con esta variable o `GITLAB_TOKEN` sin definir tras leer los ficheros dotenv muestra una pantalla de primer arranque y espera a Intro en lugar de servir",
		},
		Description: Text{
			En: "GitLab instance URL. **Required in HTTP mode**, through the flag or `GITLAB_URL`, unless `--allow-any-gitlab-url` is passed: a deployment that has not said which GitLab it serves would make its requests to whatever host a caller names in `GITLAB-URL`, with whatever token that caller supplied. **Repeatable**, or comma-separated (the variable takes the same list): publishing several lists them all in the RFC 9728 `authorization_servers` field and makes `GITLAB-URL` a required choice among them, since picking for the caller would send their token to an instance they never named; a value naming anything else is refused, not ignored. See [Publishing more than one instance](/gitlab-mcp-server/operations/http-server/#publishing-more-than-one-instance)",
			Es: "URL de la instancia de GitLab. **Obligatoria en modo HTTP**, por el flag o por `GITLAB_URL`, salvo que se pase `--allow-any-gitlab-url`: un despliegue que no ha dicho a qué GitLab sirve haría sus peticiones al host que nombre quien llama en `GITLAB-URL`, con el token que esa persona aporte. **Repetible**, o separada por comas (la variable admite la misma lista): publicar varias las lista todas en el campo `authorization_servers` de RFC 9728 y convierte `GITLAB-URL` en una elección obligatoria entre ellas, porque elegir por quien llama enviaría su token a una instancia que nunca nombró; un valor que nombre cualquier otra se rechaza, no se ignora. Consulta [Publicar más de una instancia](/gitlab-mcp-server/es/operations/http-server/#publicar-más-de-una-instancia)",
		},
	},
	{
		Flag:        "allow-any-gitlab-url",
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Let the GITLAB-URL header name any instance when --gitlab-url publishes none. Every request is then served against a host the caller chose, with a token only that host can judge, so it is accepted only on a listener nobody else can reach: --http-addr must bind a loopback address or a unix socket",
		Description: Text{
			En: "Start with no instance published and let `GITLAB-URL` name any host. The response comes back to the caller, so this makes the server a proxy for whoever can reach the listener: it is for the single-user local deployment where the operator is the caller, and it is refused unless `--http-addr` binds a loopback address or a unix socket. It warns at startup even there, and has no variable on purpose, so that a deployment running with it says so on its own command line. It does not widen what those hosts may resolve to: a caller-named instance on a private, loopback or link-local address still needs `--allow-private-instances`. A `--gitlab-url` passed beside it wins, and it then changes nothing",
			Es: "Arranca sin publicar ninguna instancia y deja que `GITLAB-URL` nombre cualquier host. La respuesta vuelve a quien llama, así que esto convierte el servidor en un proxy para cualquiera que alcance el listener: es para el despliegue local de un único usuario en el que quien opera es quien llama, y se rechaza salvo que `--http-addr` escuche en una dirección de loopback o en un socket unix. Avisa al arrancar incluso ahí, y no tiene variable a propósito, para que un despliegue que lo usa lo diga en su propia línea de comandos. No amplía a qué pueden resolver esos hosts: una instancia nombrada por quien llama en una dirección privada, de loopback o de enlace local sigue necesitando `--allow-private-instances`. Un `--gitlab-url` pasado junto a él gana, y entonces no cambia nada",
		},
	},
	{
		Variable:        "GITLAB_TOKEN",
		Transport:       TransportStdio,
		EnvSection:      EnvConnection,
		NoFlagOnPurpose: true,
		Default: Text{
			En: "None: required on stdio",
			Es: "Ninguno: es obligatoria en stdio",
		},
		Accepts: Text{
			En: "A GitLab personal access token (`glpat-...`); see [Which token](#which-token)",
			Es: "Un token de acceso personal de GitLab (`glpat-...`); consulta [Qué token](#qué-token)",
		},
		Effect: Text{
			En: "The credential every call is made with. It has no flag because a token on a command line is visible to every user of the machine through `ps`, is captured by process accounting and lands in shell history. HTTP mode never reads it: each request carries its own token",
			Es: "La credencial con la que se hace cada llamada. No tiene flag porque un token en la línea de comandos queda a la vista de todos los usuarios de la máquina con `ps`, lo recoge la contabilidad de procesos y acaba en el historial de la shell. El modo HTTP nunca la lee: cada petición trae su propio token",
		},
	},
	{
		Variable:    "GITLAB_MCP_SKIP_TLS_VERIFY",
		Flag:        "skip-tls-verify",
		Transport:   TransportBoth,
		EnvSection:  EnvConnection,
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Skip TLS certificate verification",
		Default: Text{
			En: "`false`",
			Es: "`false`",
		},
		Accepts: Text{
			En: "Boolean",
			Es: "Booleano",
		},
		Effect: Text{
			En: "Skips certificate verification for the GitLab instance. HTTP mode refuses it with `GITLAB_MCP_AUTH_MODE=oauth` for any instance that is not loopback, since bearer tokens would go to whichever host answers. A private CA in the system trust store, or `SSL_CERT_FILE` (see [Read by the Go runtime](#read-by-the-go-runtime)), needs no flag",
			Es: "Omite la verificación del certificado de la instancia GitLab. El modo HTTP la rechaza con `GITLAB_MCP_AUTH_MODE=oauth` para cualquier instancia que no sea de loopback, porque los tokens bearer irían a cualquier host que respondiera. Una CA privada en el almacén de confianza del sistema, o `SSL_CERT_FILE` (consulta [Leídas por el runtime de Go](#leídas-por-el-runtime-de-go)), no necesita flag",
		},
		Description: Text{
			En: "Skip TLS certificate verification when calling GitLab (outbound; unrelated to `--tls-cert`). `--auth-mode=oauth` refuses it for any instance that is not loopback, since bearer tokens are forwarded there on every call: install the CA in the system trust store, or point `SSL_CERT_FILE` at a bundle, instead",
			Es: "Omite la verificación del certificado TLS al llamar a GitLab (saliente; sin relación con `--tls-cert`). `--auth-mode=oauth` lo rechaza para cualquier instancia que no sea loopback, porque los tokens bearer se reenvían allí en cada llamada: instala la CA en el almacén de confianza del sistema, o apunta `SSL_CERT_FILE` a un paquete de certificados, en su lugar",
		},
	},
	{
		Variable:           "GITLAB_MCP_ALLOW_PRIVATE_INSTANCES",
		Flag:               "allow-private-instances",
		Transport:          TransportBoth,
		EnvSection:         EnvConnection,
		FlagType:           "string",
		FlagWritesVariable: true,
		Usage:              "Permit a destination this server's operator did not choose (a GITLAB-URL header under --allow-any-gitlab-url, or a redirect hop that left the instance) to resolve to a private, loopback or CGNAT address: true or false. Cloud metadata addresses stay refused",
		Default: Text{
			En: "`false`",
			Es: "`false`",
		},
		Accepts: Text{
			En: "Boolean; anything unparseable is false",
			Es: "Booleano; lo que no se puede interpretar es falso",
		},
		Effect: Text{
			En: "Lets a destination the operator did not choose resolve to a loopback, private, CGNAT `100.64.0.0/10`, link-local, unique-local or unspecified address: an instance a caller named in `GITLAB-URL` under `--allow-any-gitlab-url`, or a redirect hop that left the configured instance's host. An address `GITLAB_URL` or `--gitlab-url` named is never checked, and the cloud metadata addresses stay refused whatever this says ([Outbound connections](/gitlab-mcp-server/operations/security/#outbound-connections))",
			Es: "Permite que un destino que el operador no eligió resuelva a una dirección de loopback, privada, CGNAT `100.64.0.0/10`, de enlace local, local única o no especificada: una instancia que quien llama nombró en `GITLAB-URL` con `--allow-any-gitlab-url`, o un salto de redirección que salió del host de la instancia configurada. Una dirección que nombren `GITLAB_URL` o `--gitlab-url` nunca se comprueba, y las direcciones de metadatos de la nube siguen rechazadas diga lo que diga ([Conexiones salientes](/gitlab-mcp-server/es/operations/security/#conexiones-salientes))",
		},
		Description: Text{
			En: "`true` permits a destination this server's operator did not choose to be a private, loopback, CGNAT, link-local, unique-local or unspecified address: an instance a caller named in the `GITLAB-URL` header under `--allow-any-gitlab-url`, or a redirect hop that left the configured instance's host. An address `--gitlab-url` or `GITLAB_URL` named is never checked, and the cloud metadata addresses stay refused whatever it says. See [Outbound destinations](/gitlab-mcp-server/operations/http-server/#outbound-destinations)",
			Es: "`true` permite que un destino que no eligió quien opera este servidor sea una dirección privada, de loopback, CGNAT, de enlace local, local única o no especificada: una instancia que alguien nombró en la cabecera `GITLAB-URL` con `--allow-any-gitlab-url`, o un salto de redirección que salió del host de la instancia configurada. Una dirección nombrada en `--gitlab-url` o `GITLAB_URL` nunca se comprueba, y las direcciones de metadatos de la nube siguen rechazadas diga lo que diga. Consulta [Destinos salientes](/gitlab-mcp-server/es/operations/http-server/#destinos-salientes)",
		},
	},
	{
		Variable:   "GITLAB_MCP_TOOL_SURFACE",
		Flag:       "tool-surface",
		Transport:  TransportBoth,
		EnvSection: EnvSurface,
		FlagType:   "string",
		Usage:      "Tool surface: dynamic (default), meta, individual",
		Default: Text{
			En: "`dynamic`",
			Es: "`dynamic`",
		},
		Accepts: Text{
			En: "`dynamic`, `meta`, `individual`",
			Es: "`dynamic`, `meta`, `individual`",
		},
		Effect: Text{
			En: "Which tool catalog is registered: two find and execute tools ([dynamic](/gitlab-mcp-server/tools/dynamic-tools/)), one dispatcher per domain ([meta](/gitlab-mcp-server/tools/meta-tools/)), or one tool per action",
			Es: "Qué catálogo de herramientas se registra: dos herramientas de búsqueda y ejecución ([dynamic](/gitlab-mcp-server/es/tools/dynamic-tools/)), un despachador por dominio ([meta](/gitlab-mcp-server/es/tools/meta-tools/)) o una herramienta por acción",
		},
		Description: Text{
			En: "Tool catalog: `dynamic`, which is what empty serves, `meta` or `individual`. See [Tools Overview](/gitlab-mcp-server/tools/overview/)",
			Es: "Catálogo de herramientas: `dynamic`, que es lo que sirve el valor vacío, `meta` o `individual`. Consulta [Resumen de herramientas](/gitlab-mcp-server/es/tools/overview/)",
		},
	},
	{
		Variable:    "GITLAB_MCP_CAPABILITY_SURFACE",
		Flag:        "capability-surface",
		Transport:   TransportBoth,
		EnvSection:  EnvSurface,
		FlagType:    "string",
		FlagDefault: "full",
		Usage:       "Capability surface: full (default) or minimal",
		Default: Text{
			En: "`full`",
			Es: "`full`",
		},
		Accepts: Text{
			En: "`full`, `minimal`",
			Es: "`full`, `minimal`",
		},
		Effect: Text{
			En: "`minimal` keeps the `gitlab://tools` manifest and drops the other resources, the prompts, the workflow guides and [resource subscriptions](/gitlab-mcp-server/capabilities/subscriptions/)",
			Es: "`minimal` conserva el manifiesto `gitlab://tools` y quita los demás recursos, los prompts, las guías de flujo y las [suscripciones a recursos](/gitlab-mcp-server/es/capabilities/subscriptions/)",
		},
		Description: Text{
			En: "Resources and prompts: `full`, or `minimal`, which keeps the `gitlab://tools` manifest and leaves out the optional GitLab data resources, the workflow guides and the prompts",
			Es: "Recursos y prompts: `full`, o `minimal`, que conserva el manifiesto `gitlab://tools` y deja fuera los recursos opcionales de datos de GitLab, las guías de flujo de trabajo y los prompts",
		},
	},
	{
		Variable:    "GITLAB_MCP_META_PARAM_SCHEMA",
		Flag:        "meta-param-schema",
		Transport:   TransportBoth,
		EnvSection:  EnvSurface,
		FlagType:    "string",
		FlagDefault: "opaque",
		Usage:       "Meta-tool input schema mode: opaque (default), compact, full",
		Default: Text{
			En: "`opaque`",
			Es: "`opaque`",
		},
		Accepts: Text{
			En: "`opaque`, `compact`, `full`, in any case",
			Es: "`opaque`, `compact`, `full`, sin distinguir mayúsculas",
		},
		Effect: Text{
			En: "How the meta tools describe their `params` in `tools/list`: an opaque envelope, or one schema per action with property names only (`compact`) or in full. Measured at about 8.7 and 18.3 times the opaque schema. It changes the meta surface's listing only: no handler, no find result and no `gitlab://tools` entry",
			Es: "Cómo describen las meta-herramientas sus `params` en `tools/list`: un sobre opaco, o un esquema por acción solo con los nombres de las propiedades (`compact`) o completo. Según lo medido, ocupan unas 8,7 y 18,3 veces el esquema opaco. Solo cambia el listado de la superficie meta: ningún handler, ningún resultado de búsqueda y ninguna entrada de `gitlab://tools`",
		},
		Description: Text{
			En: "Meta-tool input schema strategy: `opaque`, `compact` (about 8.7 times the size of `opaque`) or `full` (about 18.3 times). Applies to meta-tool schemas only; every action's exact call shape stays readable through `gitlab://tools/{id}`",
			Es: "Estrategia del esquema de entrada de las meta-herramientas: `opaque`, `compact` (unas 8,7 veces el tamaño de `opaque`) o `full` (unas 18,3 veces). Solo afecta a los esquemas de las meta-herramientas; la forma exacta de llamada de cada acción sigue disponible en `gitlab://tools/{id}`",
		},
	},
	{
		Variable:   "GITLAB_MCP_TIER",
		Flag:       "tier",
		Transport:  TransportBoth,
		EnvSection: EnvSurface,
		FlagType:   "string",
		Usage:      "Force licensing tier (free, ce, premium, ultimate); omit to detect per server entry",
		Default: Text{
			En: "Detected",
			Es: "Detectado",
		},
		Accepts: Text{
			En: "`free` (or `ce`), `premium`, `ultimate`, in any case",
			Es: "`free` (o `ce`), `premium`, `ultimate`, sin distinguir mayúsculas",
		},
		Effect: Text{
			En: "Set, the tier is used with no license check on an Enterprise Edition instance and on GitLab.com. `ce` is an older spelling of `free` and names no build: whether the instance is Community Edition or Enterprise Edition is always read from GitLab, and nothing sets it. A `premium` or `ultimate` set on Community Edition, which takes no license, is served as `free` and said at `WARN`. An instance that does not say which it is is asked again until it does: a paid tier is served as Enterprise Edition meanwhile, and `free` goes without what only Enterprise Edition has, said at `WARN`. Unset, the tier is detected first, from GitLab 19.6, from the plan the instance reports to every token that may read the metadata (`plan` in `GET /version`): a recognized plan settles it, and `null`, GitLab.com's answer, skips the license. Otherwise, and before 19.6, from `GET /license` (readable only by an administrator on self-managed, and by nobody on GitLab.com), then from the plans of the namespaces the token administers (`GET /namespaces`, the real plan on GitLab.com and always `default` on self-managed), then, on GitLab.com and on an Enterprise Edition instance from 18.11, from the groups the token is a member of (a GraphQL read of whether each one's plan carries a Premium and an Ultimate feature, since GitLab shows a plan only to a namespace's administrators; the top-level groups, and the groups themselves when no top-level group came back), each listing read 100 at a time for at most 10 pages and stopping at the first `ultimate`. The higher of the namespace and group answers wins. A step GitLab does not answer (a timeout, a network failure, `408`, `429`, a redirect not followed or a `5xx` after the retries) lowers nothing and makes the tier provisional, said at `WARN`, unless the steps that answered already reached `ultimate`; HTTP mode asks a provisional tier again until GitLab answers it, and stdio asks it again on the same schedule, moving its catalog in place when a probe resolves another tier (`GITLAB_MCP_TIER` settles it). When every step was read and none answers the tier is `free`, and an enterprise instance says so at `WARN` naming this variable. HTTP mode detects it per credential unless it is pinned",
			Es: "Definido, el tier se usa sin comprobar la licencia en una instancia Enterprise Edition y en GitLab.com. `ce` es una forma antigua de escribir `free` y no nombra la edición instalada: si la instancia es Community Edition o Enterprise Edition se lee siempre de GitLab, y nada lo fija. Un `premium` o `ultimate` definido en Community Edition, que no admite licencia, se sirve como `free` y lo dice un `WARN`. A una instancia que no dice cuál es se le vuelve a preguntar hasta que lo dice: mientras tanto un tier de pago se sirve como Enterprise Edition, y `free` se queda sin lo que solo tiene Enterprise Edition, lo que dice un `WARN`. Sin definir, el tier se detecta primero, desde GitLab 19.6, con el plan que la instancia comunica a todo token que pueda leer los metadatos (`plan` en `GET /version`): un plan reconocido lo fija, y `null`, la respuesta de GitLab.com, se salta la licencia. Si no, y antes de 19.6, con `GET /license` (que solo puede leer un administrador en instancias autogestionadas, y nadie en GitLab.com), después con los planes de los namespaces que administra el token (`GET /namespaces`, el plan real en GitLab.com y siempre `default` en autogestionadas) y después, en GitLab.com y en una instancia Enterprise Edition desde 18.11, con los grupos de los que el token es miembro (una lectura GraphQL de si el plan de cada uno incluye una funcionalidad Premium y una Ultimate, porque GitLab solo muestra un plan a quien administra el namespace; los grupos de nivel superior, y los propios grupos cuando no vuelve ninguno de nivel superior), cada listado leído de 100 en 100 durante 10 páginas como mucho y deteniéndose en el primer `ultimate`. Gana la más alta de las respuestas de los namespaces y de los grupos. Un paso que GitLab no responde (un tiempo agotado, un fallo de red, `408`, `429`, una redirección no seguida o un `5xx` tras los reintentos) no baja nada y deja el tier provisional, lo que dice un `WARN`, salvo que los pasos que respondieron ya den `ultimate`; el modo HTTP vuelve a preguntar un tier provisional hasta que GitLab lo responde, y stdio también lo pregunta de nuevo con la misma cadencia, moviendo su catálogo en el sitio cuando una sonda resuelve otro tier (`GITLAB_MCP_TIER` lo fija). Si se leyeron todos los pasos y ninguno responde, el tier es `free`, y una instancia enterprise lo dice en `WARN` nombrando esta variable. El modo HTTP lo detecta por credencial salvo que esté fijado",
		},
		Description: Text{
			En: "Force the licensing tier: `free` (or `ce`, its older spelling), `premium` or `ultimate`, used with no license check. Whether the instance is Community or Enterprise Edition is always read from GitLab: a paid tier forced on Community Edition is served as `free`, with a warning. Empty detects it per token and URL pool entry, from the plan the instance reports from GitLab 19.6, then from the instance license, then from the namespace plans, then from the groups the token is a member of (on GitLab.com, and on an Enterprise Edition instance from 18.11), falling back to `free`, with a warning when the instance is an Enterprise Edition build that answered none of them. The variable can only pin a tier, never un-pin one",
			Es: "Fuerza el nivel de licencia: `free` (o `ce`, su forma antigua), `premium` o `ultimate`, usado sin comprobar la licencia. Si la instancia es Community o Enterprise Edition se lee siempre de GitLab: un nivel de pago forzado en Community Edition se sirve como `free`, con un aviso. Vacío lo detecta por entrada del pool de token y URL, a partir del plan que comunica la instancia desde GitLab 19.6, después de la licencia de la instancia, después de los planes de los namespaces y después de los grupos de los que el token es miembro (en GitLab.com, y en una instancia Enterprise Edition desde 18.11), con `free` como último recurso y un aviso cuando la instancia es una compilación Enterprise Edition que no respondió a ninguno. La variable solo puede fijar un nivel, nunca deshacerlo",
		},
	},
	{
		Variable:    "GITLAB_MCP_READ_ONLY",
		Flag:        "read-only",
		Transport:   TransportBoth,
		EnvSection:  EnvSurface,
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Expose only read-only tools (no create/update/delete)",
		Default: Text{
			En: "`false`",
			Es: "`false`",
		},
		Accepts: Text{
			En: "Boolean",
			Es: "Booleano",
		},
		Effect: Text{
			En: "Removes every mutating action, per action rather than per tool, so reads keep working on every surface: a meta tool keeps its read actions, and the dynamic surface's `gitlab_execute_action` stays, annotated read-only, for the reads it can route ([Read-only mode](/gitlab-mcp-server/operations/security/#read-only-mode))",
			Es: "Quita todas las acciones que modifican, acción por acción y no herramienta por herramienta, así que las lecturas siguen funcionando en todas las superficies: una meta-herramienta conserva sus acciones de lectura, y `gitlab_execute_action` de la superficie dinámica se queda, anotada como de solo lectura, para las lecturas que puede encaminar ([Modo de solo lectura](/gitlab-mcp-server/es/operations/security/#modo-de-solo-lectura))",
		},
		Description: Text{
			En: "Remove every mutating action; reads keep working on every surface. Wins over `--safe-mode` when both are set",
			Es: "Retira todas las acciones que modifican; las lecturas siguen funcionando en todas las superficies. Gana a `--safe-mode` cuando se activan los dos",
		},
	},
	{
		Variable:    "GITLAB_MCP_SAFE_MODE",
		Flag:        "safe-mode",
		Transport:   TransportBoth,
		EnvSection:  EnvSurface,
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Intercept mutating tools and return a preview instead of executing",
		Default: Text{
			En: "`false`",
			Es: "`false`",
		},
		Accepts: Text{
			En: "Boolean",
			Es: "Booleano",
		},
		Effect: Text{
			En: "Answers a mutating action with a preview card naming the action and echoing its arguments instead of running it; reads still run. Read-only mode wins when both are set ([Safe mode](/gitlab-mcp-server/operations/security/#safe-mode))",
			Es: "Responde a una acción que modifica con una tarjeta de vista previa que nombra la acción y repite sus argumentos en lugar de ejecutarla; las lecturas se siguen ejecutando. Si ambos están activos, gana el modo de solo lectura ([Modo seguro](/gitlab-mcp-server/es/operations/security/#modo-seguro))",
		},
		Description: Text{
			En: "Intercept every mutating action and answer with a preview card, naming the action (the tool on the individual surface) and showing as JSON the arguments it would have sent, instead of running it; reads keep working",
			Es: "Intercepta todas las acciones que modifican y responde con una tarjeta de vista previa, que nombra la acción (la herramienta en la superficie individual) y muestra en JSON los argumentos que habría enviado, en lugar de ejecutarla; las lecturas siguen funcionando",
		},
	},
	{
		Variable:    "GITLAB_MCP_EMBEDDED_RESOURCES",
		Flag:        "embedded-resources",
		Transport:   TransportBoth,
		EnvSection:  EnvSurface,
		FlagType:    "bool",
		FlagDefault: "true",
		Usage:       "Embed canonical MCP resource URIs in get_* tool results",
		Default: Text{
			En: "`true`",
			Es: "`true`",
		},
		Accepts: Text{
			En: "Boolean",
			Es: "Booleano",
		},
		Effect: Text{
			En: "Adds the canonical `gitlab://` resource as an embedded resource block to the get results that have one ([Output format](/gitlab-mcp-server/reference/output-format/)). Set `false` for a client that does not tolerate the duplicate content block",
			Es: "Añade el recurso canónico `gitlab://` como bloque de recurso incrustado a los resultados de las acciones get que tienen uno ([Formato de salida](/gitlab-mcp-server/es/reference/output-format/)). Pon `false` para un cliente que no tolere el bloque de contenido duplicado",
		},
		Description: Text{
			En: "Embed the canonical `gitlab://` resource URI in `get`-style tool results; `false` leaves it out",
			Es: "Incrusta la URI canónica `gitlab://` del recurso en los resultados de las herramientas de tipo `get`; `false` la omite",
		},
	},
	{
		Variable:   "GITLAB_MCP_EXCLUDE_TOOLS",
		Flag:       "exclude-tools",
		Transport:  TransportBoth,
		EnvSection: EnvSurface,
		FlagType:   "string",
		Usage:      "Comma-separated tool names, group names or canonical action IDs to exclude, on every surface",
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "List of tool names, group names or canonical action IDs, such as `gitlab_admin,gitlab_runner,project.delete`",
			Es: "Lista de nombres de herramienta, nombres de grupo o IDs canónicos de acción, como `gitlab_admin,gitlab_runner,project.delete`",
		},
		Effect: Text{
			En: "Removes what it names on every surface, and from the resources, subscriptions, prompts and completions that return the same objects. The standalone utilities answer to the same three spellings: `gitlab_interactive` removes the four guided flows, `interactive.issue_create` (or its meta and individual tool, `gitlab_interactive_issue_create`) one of them, and `discover_project.resolve` (or `gitlab_discover_project`) project discovery. An entry that names nothing is logged at `WARN` rather than refused, because one configuration is often reused across tiers",
			Es: "Quita lo que nombra en todas las superficies, y de los recursos, suscripciones, prompts y autocompletados que devuelven los mismos objetos. Las utilidades independientes responden a las mismas tres grafías: `gitlab_interactive` quita los cuatro flujos guiados, `interactive.issue_create` (o su herramienta en las superficies meta e individual, `gitlab_interactive_issue_create`) uno de ellos, y `discover_project.resolve` (o `gitlab_discover_project`) el descubrimiento de proyectos. Una entrada que no nombra nada se registra en `WARN` en lugar de rechazarse, porque una misma configuración se suele reutilizar entre tiers",
		},
		Description: Text{
			En: "Comma-separated tool names, group names or canonical action IDs to remove, on every surface and from the resources, subscriptions, prompts and argument completions that return the same objects. The same spellings reach the standalone utilities (`gitlab_interactive`, `interactive.issue_create`, `discover_project.resolve`). An entry naming nothing is a warning, not a refusal, written the first time each catalog is built, and the tier and the token's scope narrowing are part of what a catalog is, so it can repeat",
			Es: "Nombres de herramienta, de grupo o IDs canónicos de acción, separados por comas, que se retiran en todas las superficies y de los recursos, suscripciones, prompts y completados de argumentos que devuelven los mismos objetos. Las mismas grafías alcanzan las utilidades independientes (`gitlab_interactive`, `interactive.issue_create`, `discover_project.resolve`). Una entrada que no nombra nada es un aviso, no un rechazo, que se escribe la primera vez que se construye cada catálogo, y el nivel y la reducción por scopes del token forman parte de lo que es un catálogo, así que puede repetirse",
		},
	},
	{
		Variable:    "GITLAB_MCP_IGNORE_SCOPES",
		Flag:        "ignore-scopes",
		Transport:   TransportBoth,
		EnvSection:  EnvSurface,
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Skip the scope filter and the read_api narrowing; the read_api minimum still applies",
		Default: Text{
			En: "`false`",
			Es: "`false`",
		},
		Accepts: Text{
			En: "Boolean",
			Es: "Booleano",
		},
		Effect: Text{
			En: "Registers every tool the tier allows whatever the token's scopes. The scopes are still read, so a token below `read_api` is still refused, and a fine-grained token's grant still decides what it is shown",
			Es: "Registra todas las herramientas que permite el tier, sean cuales sean los scopes del token. Los scopes se siguen leyendo, así que un token por debajo de `read_api` se sigue rechazando, y la concesión de un token de grano fino sigue decidiendo lo que se le muestra",
		},
		Description: Text{
			En: "Skip the scope filter and the `read_api` narrowing and register every tool the tier allows. The token's scopes are still read, so one carrying neither `read_api` nor `api` is still refused, and a fine-grained token's grant still decides what it is shown",
			Es: "Omite el filtro de scopes y la reducción a lo que alcanza `read_api` y registra todas las herramientas que permita el nivel. Los scopes del token se siguen leyendo, así que uno que no lleva ni `read_api` ni `api` se sigue rechazando, y la concesión de un token de grano fino sigue decidiendo lo que se le muestra",
		},
	},
	{
		Variable:           "GITLAB_MCP_DESCRIPTION_SUBSTITUTIONS",
		Flag:               "description-substitutions",
		Transport:          TransportBoth,
		EnvSection:         EnvSurface,
		FlagType:           "string",
		FlagWritesVariable: true,
		Usage:              "Rewrite listed descriptions and titles for strict gateway validators: comma-separated old=new pairs (escape with backslash)",
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "`old=new` pairs, comma-separated, applied in order; a backslash escapes `\\,` `\\=` `\\\\`. At most 32 pairs, 256 bytes per half",
			Es: "Pares `old=new` separados por comas y aplicados en orden; una barra invertida escapa `\\,` `\\=` `\\\\`. Como mucho 32 pares, 256 bytes por mitad",
		},
		Effect: Text{
			En: "Rewrites listed descriptions and titles of tools, prompts, resources and resource templates for strict [MCP gateway validators](/gitlab-mcp-server/compatibility/#mcp-gateway-validators), never names, URIs, enum values or tool results. A value that does not parse refuses the start: a pair with no unescaped `=`, an empty `old`, an unknown escape or a trailing backslash, more than 32 pairs, a half longer than 256 bytes, or a pair that holds a GitLab token or another setting with its value. What replaces a text is public in HTTP mode, where the server card that lists the descriptions is answered without authentication. A rewrite that would grow a string past twice its length, or 512 bytes more when that is larger, leaves that string as written. An active list is announced at `WARN` once",
			Es: "Reescribe las descripciones y títulos listados de herramientas, prompts, recursos y plantillas de recursos para [validadores estrictos de pasarelas MCP](/gitlab-mcp-server/es/compatibility/#validadores-de-pasarelas-mcp), nunca nombres, URIs, valores de enum ni resultados de herramientas. Un valor que no se puede interpretar impide el arranque: un par sin `=` sin escapar, un `old` vacío, un escape desconocido o una barra invertida al final, más de 32 pares, una mitad de más de 256 bytes o un par que contiene un token de GitLab u otro ajuste con su valor. Lo que sustituye a un texto es público en modo HTTP, donde la server card que lista las descripciones se responde sin autenticación. Una reescritura que haría crecer una cadena por encima del doble de su longitud, o de 512 bytes más cuando eso es mayor, deja esa cadena como estaba. Una lista activa se anuncia una vez en `WARN`",
		},
		Description: Text{
			En: "Comma-separated `old=new` pairs applied in order to every listed description and title, for strict MCP gateway validators (backslash escapes `\\,`, `\\=` and `\\\\`). A malformed value refuses startup. See [Client Compatibility](/gitlab-mcp-server/compatibility/)",
			Es: "Pares `viejo=nuevo` separados por comas que se aplican en orden a cada descripción y título listados, para validadores estrictos de gateways MCP (la barra invertida escapa `\\,`, `\\=` y `\\\\`). Un valor mal formado impide arrancar. Consulta [Compatibilidad de clientes](/gitlab-mcp-server/es/compatibility/)",
		},
	},
	{
		Variable:           "GITLAB_MCP_LANGUAGE",
		Flag:               "language",
		Transport:          TransportBoth,
		EnvSection:         EnvSurface,
		FlagType:           "string",
		FlagWritesVariable: true,
		Usage:              "Language of the texts the client shows a person (elicitation questions, form field titles, progress messages): en|es (default en)",
		Default: Text{
			En: "`en`",
			Es: "`en`",
		},
		Accepts: Text{
			En: "`en` or `es`, in any case, with an optional region subtag that is dropped (`en-GB`, `es-ES`, `es-419`)",
			Es: "`en` o `es`, sin distinguir mayúsculas, con una subetiqueta de región opcional que se descarta (`en-GB`, `es-ES`, `es-419`)",
		},
		Effect: Text{
			En: "The language of the texts a client shows a person without the model reading them: the questions and summaries of an elicitation, the titles of its form fields, and progress messages. Nothing the model reads changes (descriptions, results, hints, refusals), nothing the four listings serve (`tools/list`, `prompts/list`, `resources/list`, `resources/templates/list`), and the logs, startup errors and `--help` stay English. Any other value (`fr`, `spanish`, the POSIX `es_ES`) refuses the start in both transports. The machine's locale (`LANG`, `LC_ALL`, `LC_MESSAGES` and gettext's bare `LANGUAGE`) is never read, so a deployment that sets nothing is served English wherever it runs ([In which language are the questions asked?](/gitlab-mcp-server/capabilities/elicitation/#in-which-language-are-the-questions-asked))",
			Es: "El idioma de los textos que un cliente muestra a una persona sin que el modelo los lea: las preguntas y los resúmenes de una elicitación, los títulos de los campos de su formulario y los mensajes de progreso. No cambia nada de lo que lee el modelo (descripciones, resultados, pistas, rechazos) ni de lo que sirven los cuatro listados (`tools/list`, `prompts/list`, `resources/list`, `resources/templates/list`), y los logs, los errores de arranque y `--help` siguen en inglés. Cualquier otro valor (`fr`, `spanish`, el `es_ES` de POSIX) impide el arranque en los dos transportes. El locale de la máquina (`LANG`, `LC_ALL`, `LC_MESSAGES` y el `LANGUAGE` sin prefijo de gettext) no se lee nunca, así que un despliegue que no fija nada recibe inglés dondequiera que se ejecute ([¿En qué idioma se hacen las preguntas?](/gitlab-mcp-server/es/capabilities/elicitation/#en-qué-idioma-se-hacen-las-preguntas))",
		},
		Description: Text{
			En: "Language of what a client shows a person directly: an elicitation's questions, summaries and field titles, and progress messages. `en` (unset means `en`) or `es`, in any case, with an optional region subtag that is dropped. Any other value refuses startup in both transports, naming `GITLAB_MCP_LANGUAGE`. What the model reads, the listings and the logs stay English. See [Elicitation](/gitlab-mcp-server/capabilities/elicitation/#in-which-language-are-the-questions-asked)",
			Es: "Idioma de lo que un cliente muestra directamente a una persona: las preguntas, los resúmenes y los títulos de campo de una elicitación, y los mensajes de progreso. `en` (sin definir significa `en`) o `es`, sin distinguir mayúsculas, con una subetiqueta de región opcional que se descarta. Cualquier otro valor impide arrancar en los dos transportes, y el rechazo nombra `GITLAB_MCP_LANGUAGE`. Lo que lee el modelo, los listados y los logs siguen en inglés. Consulta [Elicitación](/gitlab-mcp-server/es/capabilities/elicitation/#en-qué-idioma-se-hacen-las-preguntas)",
		},
	},
	{
		Variable:           "GITLAB_MCP_YOLO_MODE",
		Flag:               "yolo-mode",
		Transport:          TransportBoth,
		EnvSection:         EnvSurface,
		FlagType:           "string",
		FlagWritesVariable: true,
		Usage:              "Skip the confirmation prompt on destructive actions: true or false",
		Default: Text{
			En: "`false`",
			Es: "`false`",
		},
		Accepts: Text{
			En: "`1`, `true`, `yes` (any case) are true; anything else is false",
			Es: "`1`, `true`, `yes` (sin distinguir mayúsculas) son verdadero; cualquier otra cosa es falso",
		},
		Effect: Text{
			En: "On every surface, lets a destructive action, such as a delete, run without confirmation: no question to a client that supports elicitation, no refusal for one that cannot prompt, and no `confirm: true` needed on the default dynamic surface ([Destructive actions](/gitlab-mcp-server/operations/security/#destructive-actions)). When set at all it decides, so `--yolo-mode=false` overrides an inherited `AUTOPILOT=true`",
			Es: "En todas las superficies, deja que una acción destructiva, como un borrado, se ejecute sin confirmación: sin pregunta a un cliente que admite elicitación, sin rechazo para uno que no puede preguntar, y sin necesidad de `confirm: true` en la superficie dinámica por defecto ([Acciones destructivas](/gitlab-mcp-server/es/operations/security/#acciones-destructivas)). Si está definida, decide ella, así que `--yolo-mode=false` anula un `AUTOPILOT=true` heredado",
		},
		Description: Text{
			En: "`1`, `true` or `yes` skips the confirmation of destructive actions on every surface: no prompt on the meta and individual surfaces, and no `confirm: true` needed on the default dynamic one (see [Destructive actions](/gitlab-mcp-server/operations/security/#destructive-actions)); any other value keeps it. When the variable is set it decides, and `AUTOPILOT` is consulted only when it is not, so `--yolo-mode=false` overrides an inherited `AUTOPILOT=true`",
			Es: "`1`, `true` o `yes` omite la confirmación de las acciones destructivas en todas las superficies: sin pregunta en las superficies meta e individual, y sin necesidad de `confirm: true` en la dinámica por defecto (consulta [Acciones destructivas](/gitlab-mcp-server/es/operations/security/#acciones-destructivas)); cualquier otro valor la mantiene. Cuando la variable está definida decide ella, y `AUTOPILOT` solo se consulta cuando no lo está, así que `--yolo-mode=false` anula un `AUTOPILOT=true` heredado",
		},
	},
	{
		Variable:   "AUTOPILOT",
		Transport:  TransportBoth,
		EnvSection: EnvSurface,
		Default: Text{
			En: "Unset",
			Es: "Sin definir",
		},
		Accepts: Text{
			En: "As `GITLAB_MCP_YOLO_MODE`",
			Es: "Como `GITLAB_MCP_YOLO_MODE`",
		},
		Effect: Text{
			En: "An alias other agent tooling sets, consulted only when `GITLAB_MCP_YOLO_MODE` is empty. It stays bare on purpose and is never warned about",
			Es: "Un alias que fijan otras herramientas de agentes, que solo se consulta cuando `GITLAB_MCP_YOLO_MODE` está vacía. Sigue sin prefijo a propósito y nunca genera aviso",
		},
	},
	{
		Variable:           "GITLAB_MCP_UPLOAD_MAX_FILE_SIZE",
		Flag:               "upload-max-file-size",
		Transport:          TransportBoth,
		EnvSection:         EnvSurface,
		FlagType:           "string",
		FlagWritesVariable: true,
		Usage:              "Largest local file the upload and file-read tools accept, an import archive included: a byte count, or one with a KB, MB or GB suffix (default 2GB, at most 1024GB)",
		Default: Text{
			En: "`2GB`",
			Es: "`2GB`",
		},
		Accepts: Text{
			En: "Size, positive, at most 1 TB",
			Es: "Tamaño, positivo, como mucho 1 TB",
		},
		Effect: Text{
			En: "The largest file an upload or file-read tool accepts, an import archive included. A value that does not parse, one that is not positive and one above 1 TB refuse the start in both transports, naming the variable; the flag writes the variable, so its value is refused the same way",
			Es: "El mayor fichero que acepta una herramienta de subida o de lectura de ficheros, incluido el archivo de una importación. Un valor que no se puede analizar, uno que no es positivo y uno por encima de 1 TB impiden arrancar en ambos transportes, nombrando la variable; el flag escribe la variable, así que su valor se rechaza igual",
		},
		Description: Text{
			En: "Largest local file an upload or file-read tool accepts, an import archive included: a byte count, or a number with a `KB`, `MB` or `GB` suffix in either case (multiples of 1024). Unset means `2GB`, and the ceiling is 1 TB. A value that does not parse, one that is not positive and one above the ceiling refuse startup in both transports, and the refusal names `GITLAB_MCP_UPLOAD_MAX_FILE_SIZE`, the variable the flag writes",
			Es: "Mayor fichero local que acepta una herramienta de subida o de lectura de ficheros, incluido el archivo de una importación: un número de bytes, o un número con sufijo `KB`, `MB` o `GB` en mayúsculas o minúsculas (múltiplos de 1024). Sin definir significa `2GB`, y el techo es 1 TB. Un valor que no se puede analizar, uno que no es positivo y uno que supera el techo impiden arrancar en ambos transportes, y el rechazo nombra `GITLAB_MCP_UPLOAD_MAX_FILE_SIZE`, la variable que escribe el flag",
		},
	},
	{
		Variable:    "GITLAB_MCP_ACTION_TIMEOUT",
		Flag:        "action-timeout",
		Transport:   TransportBoth,
		EnvSection:  EnvSurface,
		FlagType:    "duration",
		FlagDefault: "65m",
		Usage:       "Cancel an action still running after this long (0 to disable)",
		Default: Text{
			En: "`65m`",
			Es: "`65m`",
		},
		Accepts: Text{
			En: "Duration; `0` disables; at most `24h`",
			Es: "Duración; `0` lo desactiva; como mucho `24h`",
		},
		Effect: Text{
			En: "Cancels an action still running after this long. The default sits above the longest wait any action offers (a pipeline wait caps itself at an hour), and it ends a file upload or download still running at the limit too, so raise it for files too large to move in that time",
			Es: "Cancela una acción que sigue en marcha pasado este tiempo. El valor predeterminado está por encima de la espera más larga que ofrece cualquier acción (la espera de un pipeline se limita a una hora), y también termina una subida o descarga de fichero que siga en marcha al llegar al límite, así que súbelo para ficheros demasiado grandes para moverse en ese tiempo",
		},
		Description: Text{
			En: "Cancel an action still running after this long, at most `24h`; `0` disables it. The timeout applies on stdio too, where the variable is the only spelling. It sits above the longest wait any action offers (a pipeline wait caps itself at 3600 s), so it ends a handler nothing else bounds rather than a legitimate wait, and it bounds a file transfer as well",
			Es: "Cancela una acción que siga en marcha tras este tiempo, como mucho `24h`; `0` lo desactiva. El timeout se aplica también en stdio, donde la variable es la única forma de fijarlo. Está por encima de la espera más larga que ofrece cualquier acción (una espera de pipeline se limita a 3600 s), así que termina un manejador que ninguna otra cosa acota y no una espera legítima, y acota también una transferencia de ficheros",
		},
	},
	{
		Variable:   "GITLAB_MCP_ALLOWED_UPLOAD_DIRS",
		Transport:  TransportStdio,
		EnvSection: EnvLocalFiles,
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "List of directories",
			Es: "Lista de directorios",
		},
		Effect: Text{
			En: "More directories a tool may **read** a local file from: every `file_path` and `directory_path` input",
			Es: "Más directorios desde los que una herramienta puede **leer** un fichero local: toda entrada `file_path` y `directory_path`",
		},
	},
	{
		Variable:   "GITLAB_MCP_ALLOWED_DOWNLOAD_DIRS",
		Transport:  TransportStdio,
		EnvSection: EnvLocalFiles,
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "List of directories",
			Es: "Lista de directorios",
		},
		Effect: Text{
			En: "More directories a tool may **write** a download into (`output_path`). The destination is checked again once its parent directories exist, and the file is written beside it under a temporary name and renamed over it only when complete, so a failed or cancelled download leaves `output_path` as it was",
			Es: "Más directorios en los que una herramienta puede **escribir** una descarga (`output_path`). El destino se vuelve a comprobar cuando ya existen sus directorios padre, y el fichero se escribe a su lado con un nombre temporal y solo se renombra sobre él cuando está completo, así que una descarga fallida o cancelada deja `output_path` como estaba",
		},
	},
	{
		Variable:   "GITLAB_MCP_ALLOWED_IMPORT_DIRS",
		Transport:  TransportStdio,
		EnvSection: EnvLocalFiles,
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "List of directories",
			Es: "Lista de directorios",
		},
		Effect: Text{
			En: "More directories a project or group import archive may be read from. The archive must be a regular `.tar.gz` file, and outside Windows one that is not group- or world-writable",
			Es: "Más directorios desde los que se puede leer un archivo de importación de proyecto o de grupo. El archivo debe ser un fichero `.tar.gz` regular y, fuera de Windows, sin permiso de escritura para el grupo ni para otros",
		},
	},
	{
		Variable:   "GITLAB_MCP_STDIO_MAX_LINE_BYTES",
		Transport:  TransportStdio,
		EnvSection: EnvTransportLimits,
		Default: Text{
			En: "`4194304` (4 MiB)",
			Es: "`4194304` (4 MiB)",
		},
		Accepts: Text{
			En: "A positive byte count, no maximum",
			Es: "Un número positivo de bytes, sin máximo",
		},
		Effect: Text{
			En: "The longest stdio message assembled. A longer line is refused and answered rather than buffered, so a client cannot grow the process by sending one. The default matches the SDK's own HTTP body limit, so both transports refuse the same messages; raise it only for a client that inlines large base64 payloads. An unparseable or non-positive value warns and keeps the default, since a mistyped number should not take the client down with the server",
			Es: "El mensaje stdio más largo que se ensambla. Una línea más larga se rechaza y se responde en lugar de acumularse, así que un cliente no puede hacer crecer el proceso enviando una. El valor predeterminado coincide con el límite de cuerpo HTTP del propio SDK, así que ambos transportes rechazan los mismos mensajes; súbelo solo para un cliente que incrusta cargas base64 grandes. Un valor no interpretable o no positivo avisa y conserva el predeterminado, porque un número mal escrito no debería tumbar al cliente junto con el servidor",
		},
	},
	{
		Variable:           "GITLAB_MCP_MAX_LISTEN_STREAMS",
		Flag:               "max-listen-streams",
		Transport:          TransportBoth,
		EnvSection:         EnvTransportLimits,
		FlagType:           "string",
		FlagWritesVariable: true,
		Usage:              "Concurrent subscriptions/listen streams one credential may hold open (default 64; 0 removes this ceiling, and the process-wide one of 512 stays). A value that is not a whole number of 0 or more warns and keeps the default",
		Default: Text{
			En: "`64`",
			Es: "`64`",
		},
		Accepts: Text{
			En: "A non-negative integer; `0` removes the ceiling",
			Es: "Un entero no negativo; `0` quita el techo",
		},
		Effect: Text{
			En: "How many `subscriptions/listen` streams one credential may hold open. A listen is a request the client leaves open, measured at about one file descriptor and 55 to 100 KB of memory a stream, and a real client opens a handful. `0` removes that ceiling and nothing else: a credential holding a stream is still counted as busy and kept in the pool. A second ceiling of 512 per process is not configurable, because the first multiplies by however many tokens a caller holds. An invalid value warns and keeps `64`",
			Es: "Cuántos streams `subscriptions/listen` puede mantener abiertos una credencial. Un listen es una petición que el cliente deja abierta, medida en torno a un descriptor de fichero y entre 55 y 100 KB de memoria por stream, y un cliente real abre unos pocos. `0` quita ese techo y nada más: una credencial con un stream abierto sigue contando como ocupada y se mantiene en el pool. Un segundo techo de 512 por proceso no es configurable, porque el primero se multiplica por tantos tokens como tenga quien llama. Un valor no válido avisa y conserva `64`",
		},
		Description: Text{
			En: "Concurrent `subscriptions/listen` streams one credential may hold open. Unset means `64`, and `0` removes that ceiling and nothing else: a credential holding a stream is still counted as busy. A second ceiling of 512 per process is not configurable. A value that is not a whole number of `0` or more is logged at `WARN` and `64` is used, on either transport",
			Es: "Streams `subscriptions/listen` simultáneos que una credencial puede mantener abiertos. Sin definir significa `64`, y `0` quita ese techo y nada más: una credencial con un stream abierto sigue contando como ocupada. Un segundo techo de 512 por proceso no es configurable. Un valor que no sea un número entero de `0` o más se registra en `WARN` y se usa `64`, en cualquiera de los dos transportes",
		},
	},
	{
		Variable:           "GITLAB_MCP_LOG_LEVEL",
		Flag:               "log-level",
		Transport:          TransportBoth,
		EnvSection:         EnvTransportLimits,
		FlagType:           "string",
		FlagWritesVariable: true,
		Usage:              "Logging verbosity: debug, info, warn or error",
		Default: Text{
			En: "`info`",
			Es: "`info`",
		},
		Accepts: Text{
			En: "`debug`, `info`, `warn` (or `warning`), `error`, in any case; anything else means `info`",
			Es: "`debug`, `info`, `warn` (o `warning`), `error`, sin distinguir mayúsculas; cualquier otra cosa significa `info`",
		},
		Effect: Text{
			En: "Verbosity of the JSON log the server writes to stderr",
			Es: "Nivel de detalle del log JSON que el servidor escribe en stderr",
		},
		Description: Text{
			En: "Logging verbosity: `debug`, `info`, `warn` (or `warning`) or `error`. Unset, or any other value, logs at `info`",
			Es: "Verbosidad del registro: `debug`, `info`, `warn` (o `warning`) o `error`. Sin definir, o con cualquier otro valor, registra en `info`",
		},
	},
	{
		Variable:           "GITLAB_MCP_PPROF_ADDR",
		Flag:               "pprof-addr",
		Transport:          TransportBoth,
		EnvSection:         EnvTransportLimits,
		FlagType:           "string",
		FlagWritesVariable: true,
		Usage:              "Serve Go's profiling handlers (net/http/pprof) on this loopback address, e.g. 127.0.0.1:6060; empty serves nothing. Refused unless the host is loopback",
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "`host:port` where the host is `localhost` or a loopback address (`127.0.0.1:6060`, `[::1]:6060`)",
			Es: "`host:puerto` cuyo host es `localhost` o una dirección de loopback (`127.0.0.1:6060`, `[::1]:6060`)",
		},
		Effect: Text{
			En: "Serves Go's profiling handlers under `/debug/pprof/` on a listener of their own, which starts before the transport and stops with the process. Any other host, or none, refuses the start: a heap profile is a copy of the process's memory and the handlers take no credential. Empty serves nothing",
			Es: "Sirve los handlers de profiling de Go bajo `/debug/pprof/` en un listener propio, que arranca antes que el transporte y se detiene con el proceso. Cualquier otro host, o ninguno, impide el arranque: un perfil del heap es una copia de la memoria del proceso y los handlers no piden credencial. Vacío no sirve nada",
		},
		Description: Text{
			En: "Serve Go's profiling handlers (`net/http/pprof`) on this address, on a listener of their own started before the transport, so a CPU profile of startup can be taken. Only `localhost` or a loopback IP is accepted (`127.0.0.1:6060`, `[::1]:6060`, `localhost:6060`); any other host is refused at startup, because a heap profile is a copy of the process's memory and the handlers take no credential. Empty serves nothing",
			Es: "Sirve los manejadores de perfilado de Go (`net/http/pprof`) en esta dirección, en un listener propio que arranca antes que el transporte, para poder tomar un perfil de CPU del arranque. Solo se acepta `localhost` o una IP de loopback (`127.0.0.1:6060`, `[::1]:6060`, `localhost:6060`); cualquier otro host se rechaza al arrancar, porque un perfil de heap es una copia de la memoria del proceso y los manejadores no piden credencial. Vacío no sirve nada",
		},
	},
	{
		Flag:        "help",
		ShortFlag:   "h",
		OneShot:     true,
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Show full help with flags, env vars, and examples",
		Description: Text{
			En: "Print the curated help: every flag grouped by what it configures, the environment variables, and JSON configuration examples. Both spellings print the same text",
			Es: "Imprime la ayuda completa: todos los flags agrupados por lo que configuran, las variables de entorno y ejemplos de configuración JSON. Las dos grafías imprimen el mismo texto",
		},
	},
	{
		Flag:        "version",
		OneShot:     true,
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Print version and exit",
		Description: Text{
			En: "Print `gitlab-mcp-server <version> (commit: <commit>)` and exit",
			Es: "Imprime `gitlab-mcp-server <version> (commit: <commit>)` y termina",
		},
	},
	{
		Flag:        "shutdown",
		OneShot:     true,
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Terminate all running instances and exit",
		Description: Text{
			En: "Terminate every other running instance of this binary and exit; see [Shutdown mode](#shutdown-mode)",
			Es: "Termina todas las demás instancias en marcha de este binario y sale; consulta [Modo de apagado](#modo-de-apagado-shutdown)",
		},
	},
	{
		Flag:        "probe",
		OneShot:     true,
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Ask the running instance's /health and exit 0 when it answers (the container HEALTHCHECK); reads the listener off that instance's flags, or probes the URL, unix:<path> or host:port given after the flag, an https one pinned to --tls-cert when that is given too",
		Description: Text{
			En: "Ask the running instance's `/health` and exit `0` when it answers `200`: the container image's `HEALTHCHECK`. An optional target after the flags (a URL, `unix:<path>` or `host:port`) is probed instead of the discovered listener; see [Probe mode](#probe-mode)",
			Es: "Pregunta al `/health` de la instancia en marcha y sale con `0` cuando responde `200`: es el `HEALTHCHECK` de la imagen de contenedor. Un destino opcional tras los flags (una URL, `unix:<path>` o `host:port`) se sondea en lugar del listener descubierto; consulta [Modo sonda](#modo-sonda-probe)",
		},
	},
	{
		Flag:     "tool-search",
		OneShot:  true,
		FlagType: "string",
		Usage:    "Search the action catalog by name, alias, tag or description and exit; prints each canonical action ID beside the tool the configured surface names it",
		Description: Text{
			En: "Search the canonical action catalog and exit; see [Tool search](#tool-search). Reads `--tool-surface` and `--tier` when passed, and otherwise `GITLAB_MCP_TOOL_SURFACE` and `GITLAB_MCP_TIER`. Needs no GitLab credentials",
			Es: "Busca en el catálogo canónico de acciones y termina; consulta [Búsqueda de herramientas](#búsqueda-de-herramientas). Lee `--tool-surface` y `--tier` si se pasan, y si no `GITLAB_MCP_TOOL_SURFACE` y `GITLAB_MCP_TIER`. No necesita credenciales de GitLab",
		},
	},
	{
		Flag:        "check",
		OneShot:     true,
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Make the first call a stdio client would make and exit: load the stdio configuration, ask the instance whether it accepts GITLAB_TOKEN, build the catalog and list its tools, then print the instance, version, user, tier, surface and tool count, or exit 1 naming why the call would fail",
		Description: Text{
			En: "Make the first call a stdio client would make and exit: load the stdio configuration, ask the instance whether it accepts `GITLAB_TOKEN`, build the catalog and list its tools, then print the instance, version, user, tier, surface and tool count, or exit `1` naming the cause; see [First-call check](#first-call-check)",
			Es: "Hace la primera llamada que haría un cliente stdio y termina: carga la configuración stdio, pregunta a la instancia si acepta `GITLAB_TOKEN`, construye el catálogo y lista sus herramientas, e imprime la instancia, la versión, el usuario, el tier, la superficie y el número de herramientas, o sale con `1` nombrando la causa; consulta [Comprobación de la primera llamada](#comprobación-de-la-primera-llamada)",
		},
	},
	{
		Variable:           "GITLAB_MCP_ENV_FILE",
		Flag:               "env-file",
		Transport:          TransportBoth,
		EnvSection:         EnvTransportLimits,
		FlagType:           "string",
		FlagWritesVariable: true,
		Usage:              "Dotenv file to load besides ~/.gitlab-mcp-server.env; the same setting as GITLAB_MCP_ENV_FILE, and wins over it",
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "A path to a dotenv file, absolute by preference",
			Es: "Una ruta a un fichero dotenv, preferiblemente absoluta",
		},
		Effect: Text{
			En: "One dotenv file to load besides the home file. See [Dotenv files](#dotenv-files)",
			Es: "Un fichero dotenv que cargar además del fichero personal. Consulta [Ficheros dotenv](#ficheros-dotenv)",
		},
		Description: Text{
			En: "One dotenv file to load besides `~/.gitlab-mcp-server.env`. The same setting as `GITLAB_MCP_ENV_FILE`, and wins over it. Give an absolute path: a relative one follows the client into whatever directory it starts the server in, and startup says so",
			Es: "Un fichero dotenv que se carga además de `~/.gitlab-mcp-server.env`. Es el mismo ajuste que `GITLAB_MCP_ENV_FILE`, y prevalece sobre ella. Usa una ruta absoluta: una relativa sigue al cliente al directorio en el que arranque el servidor, y el arranque lo avisa",
		},
	},
	{
		Flag:     "transport",
		FlagType: "string",
		Usage:    "Transport to serve: stdio, http, or auto. Empty defers to --http. auto serves HTTP only when stdin is %s, which is what a container started without -i gives, and stdio for the pipe every MCP client provides",
		Description: Text{
			En: "Transport to serve: `stdio`, `http` or `auto`. Empty defers to `--http`; given both, `--transport` wins and says so at startup. `auto` reads file descriptor 0 and serves HTTP only when stdin is the null device, which is what a container started without `-i` gives, and stdio otherwise. Any other value exits `2`",
			Es: "Transporte que se sirve: `stdio`, `http` o `auto`. Vacío deja la decisión a `--http`; si se dan ambos, gana `--transport` y lo dice al arrancar. `auto` lee el descriptor de fichero 0 y sirve HTTP solo cuando la entrada estándar es el dispositivo nulo, que es lo que da un contenedor arrancado sin `-i`, y stdio en cualquier otro caso. Cualquier otro valor sale con `2`",
		},
	},
	{
		Flag:        "http",
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Run MCP server in HTTP mode",
		Description: Text{
			En: "Serve HTTP instead of stdio",
			Es: "Sirve HTTP en lugar de stdio",
		},
	},
	{
		Flag:        "http-addr",
		FlagType:    "string",
		FlagDefault: ":8080",
		Usage:       "HTTP listen address",
		Description: Text{
			En: "Listen address. `host:port` binds TCP (`localhost:8080`, `:9090`, `127.0.0.1:8080`); a value containing a path separator (`/run/gitlab-mcp.sock`) binds a unix socket instead, which removes the network hop to a same-machine proxy rather than encrypting it. See [Listening on a unix socket, or on TLS](/gitlab-mcp-server/operations/http-server/#listening-on-a-unix-socket-or-on-tls)",
			Es: "Dirección de escucha. `host:port` escucha por TCP (`localhost:8080`, `:9090`, `127.0.0.1:8080`); un valor que contiene un separador de ruta (`/run/gitlab-mcp.sock`) escucha en un socket unix, lo que elimina el tramo de red hasta un proxy de la misma máquina en vez de cifrarlo. Consulta [Escuchar en un socket unix o con TLS](/gitlab-mcp-server/es/operations/http-server/#escuchar-en-un-socket-unix-o-con-tls)",
		},
	},
	{
		Flag:     "http-socket-mode",
		FlagType: "string",
		Usage:    "Permission mode for a unix socket named by --http-addr, in octal (default 0660)",
		Description: Text{
			En: "Permission mode, in octal, for a unix socket named by `--http-addr`: `0001` to `0777`, with or without a `0o` prefix. Empty means `0660`, which lets owner and group connect and nobody else, so a reverse proxy reaches the server by sharing a group with it",
			Es: "Modo de permisos, en octal, para un socket unix indicado en `--http-addr`: de `0001` a `0777`, con o sin prefijo `0o`. Vacío significa `0660`, que deja conectar al propietario y al grupo y a nadie más, así que un proxy inverso llega al servidor compartiendo grupo con él",
		},
	},
	{
		Flag:     "tls-cert",
		FlagType: "string",
		Usage:    "PEM certificate file; serves HTTPS on the listener itself (requires --tls-key)",
		Description: Text{
			En: "PEM certificate file. Serves HTTPS on the listener itself, for a deployment whose proxy does not share the machine. Requires `--tls-key`, and each is refused without the other. The pair is loaded at startup, so a typo fails there; after that both files are checked on every handshake and re-read when either changed, so a rotation needs no restart, and a pair that does not load keeps the previous certificate with a warning. TLS 1.2 is the floor",
			Es: "Fichero de certificado PEM. Sirve HTTPS en el propio listener, para un despliegue cuyo proxy no comparte máquina. Requiere `--tls-key`, y cada uno se rechaza sin el otro. El par se carga al arrancar, así que una errata falla ahí; después, los dos ficheros se comprueban en cada handshake y se releen cuando cualquiera cambia, de modo que una rotación no necesita reinicio, y un par que no carga conserva el certificado anterior con un aviso. TLS 1.2 es el mínimo",
		},
	},
	{
		Flag:     "tls-key",
		FlagType: "string",
		Usage:    "PEM private key file matching --tls-cert",
		Description: Text{
			En: "PEM private key file matching `--tls-cert`",
			Es: "Fichero de clave privada PEM que corresponde a `--tls-cert`",
		},
	},
	{
		Variable:    "GITLAB_MCP_ALLOW_PLAINTEXT_HTTP",
		Flag:        "allow-plaintext-http",
		Transport:   TransportHTTP,
		EnvSection:  EnvHTTPListener,
		FlagType:    "bool",
		FlagDefault: "true",
		Usage:       "Serve plain HTTP on a TCP listener off loopback without TLS (default true): unset, startup warns that tokens cross the network in the clear; true declares that something in front of the listener, such as a reverse proxy that terminates TLS, encrypts the hop, and startup says so at INFO; false is the hardened mode, which refuses to start such a listener. Also read from GITLAB_MCP_ALLOW_PLAINTEXT_HTTP",
		Default: Text{
			En: "`true`",
			Es: "`true`",
		},
		Accepts: Text{
			En: "Boolean",
			Es: "Booleano",
		},
		Effect: Text{
			En: "Whether a TCP listener other machines can reach serves plain HTTP without `--tls-cert`. Unset, it does, and startup warns that every request's token crosses the network in the clear; `true` declares that something in front of the listener encrypts the hop, such as a reverse proxy that terminates TLS, and the line is written at `INFO` instead; `false` is the hardened mode, which refuses to start such a listener. A value that is not a boolean refuses startup, and the flag wins over the variable. A container sets the variable rather than the flag when it keeps the image's command, since any argument after the image name replaces that command. See [Plain HTTP on an address other machines can reach](/gitlab-mcp-server/operations/http-server/#plain-http-on-an-address-other-machines-can-reach)",
			Es: "Si un listener TCP que otras máquinas pueden alcanzar sirve HTTP en claro sin `--tls-cert`. Sin definir, lo sirve, y el arranque avisa de que el token de cada petición cruza la red en claro; `true` declara que algo delante del listener cifra el tramo, como un proxy inverso que termina TLS, y la línea se escribe en `INFO`; `false` es el modo endurecido, que se niega a arrancar un listener así. Un valor que no es booleano impide el arranque, y el flag gana a la variable. Un contenedor usa la variable y no el flag cuando conserva el comando de la imagen, porque cualquier argumento tras el nombre de la imagen sustituye ese comando. Ver [HTTP en claro en una dirección que otras máquinas alcanzan](/gitlab-mcp-server/es/operations/http-server/#http-en-claro-en-una-dirección-que-otras-máquinas-alcanzan)",
		},
		Description: Text{
			En: "Whether a TCP listener other machines can reach (a wildcard bind such as the default `:8080`, a routable address, or a name that resolves off the machine) serves plain HTTP without `--tls-cert`. Unset, it does, and startup warns that every request's token crosses the network in the clear; `true` declares that something in front of the listener encrypts the hop, such as a reverse proxy that terminates TLS, and the line is written at `INFO` instead; `false` is the hardened mode, which refuses to start such a listener, with an error naming the address. A loopback address, a unix socket and TLS on the listener write nothing and start in every mode",
			Es: "Si un listener TCP que otras máquinas pueden alcanzar (un bind comodín como el `:8080` por defecto, una dirección enrutable o un nombre que resuelve fuera de la máquina) sirve HTTP en claro sin `--tls-cert`. Sin definir, lo sirve, y el arranque avisa de que el token de cada petición cruza la red en claro; `true` declara que algo delante del listener cifra el tramo, como un proxy inverso que termina TLS, y la línea se escribe en `INFO`; `false` es el modo endurecido, que se niega a arrancar un listener así, con un error que nombra la dirección. Una dirección de loopback, un socket unix y TLS en el listener no escriben nada y arrancan en cualquier modo",
		},
	},
	{
		Flag:        "stateless",
		FlagType:    "bool",
		FlagDefault: "true",
		Usage:       "Stateless streamable HTTP (default; required for MCP protocol 2026-07-28 over HTTP): no Mcp-Session-Id tracking, each POST is self-contained, GET/DELETE return 405. Use -stateless=false to restore legacy stateful sessions",
		Description: Text{
			En: "Sessionless streamable HTTP (SEP-2567), the only way protocol 2026-07-28 is served over HTTP: no `Mcp-Session-Id`, every POST self-contained, `GET` and `DELETE` answered `405`. `--stateless=false` restores the legacy stateful sessions and warns at startup. See [Stateless mode](/gitlab-mcp-server/operations/http-server/#stateless-mode)",
			Es: "HTTP streamable sin sesiones (SEP-2567), la única forma en que se sirve el protocolo 2026-07-28 por HTTP: sin `Mcp-Session-Id`, cada POST autónomo, `GET` y `DELETE` respondidos con `405`. `--stateless=false` restaura las sesiones con estado heredadas y avisa al arrancar. Consulta [Modo sin estado](/gitlab-mcp-server/es/operations/http-server/#modo-sin-estado-stateless)",
		},
	},
	{
		Flag:        "json-response",
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Return application/json responses instead of text/event-stream (SSE)",
		Description: Text{
			En: "Answer with `application/json` bodies instead of `text/event-stream` (SSE). A JSON body carries one response and no other frame, so progress notifications are dropped under `--stateless` and reach a stateful client only on a `GET` stream it holds open; startup warns whenever the flag is set",
			Es: "Responde con cuerpos `application/json` en lugar de `text/event-stream` (SSE). Un cuerpo JSON lleva una respuesta y ninguna otra trama, así que las notificaciones de progreso se descartan con `--stateless` y solo llegan a un cliente con estado por un stream `GET` que mantenga abierto; el arranque avisa siempre que se activa el flag",
		},
	},
	{
		Flag:        "max-request-body-bytes",
		FlagType:    "int64",
		FlagDefault: "0",
		Usage:       "Maximum streamable HTTP request body size in bytes; 0 uses the SDK default (4 MiB)",
		Description: Text{
			En: "Largest streamable HTTP request body, in bytes; `0` uses the SDK default (4 MiB). A larger body is refused with `413`, and a negative value at startup. On stdio the same message is bounded by `GITLAB_MCP_STDIO_MAX_LINE_BYTES`",
			Es: "Mayor cuerpo de petición HTTP streamable, en bytes; `0` usa el valor predeterminado del SDK (4 MiB). Un cuerpo mayor se rechaza con `413`, y un valor negativo al arrancar. En stdio, ese mismo mensaje lo acota `GITLAB_MCP_STDIO_MAX_LINE_BYTES`",
		},
	},
	{
		Variable:    "GITLAB_MCP_MAX_HTTP_CLIENTS",
		Flag:        "max-http-clients",
		Transport:   TransportHTTP,
		EnvSection:  EnvHTTPPool,
		FlagType:    "int",
		FlagDefault: "100",
		Usage:       "Maximum unique (token, GitLab URL) server entries kept in the pool; bounds pooled entries, not sessions or the requests they hold, which the process bounds on its own",
		Default: Text{
			En: "`100`",
			Es: "`100`",
		},
		Accepts: Text{
			En: "A positive integer, at most 10000",
			Es: "Un entero positivo, como mucho 10000",
		},
		Effect: Text{
			En: "How many (token, GitLab URL) entries the pool keeps. It bounds entries, not the calls or sessions they hold: the process bounds those by its descriptor limit (192 held calls and 96 stateful sessions under a hard limit of 1024), and nothing configures that ([Sizing](/gitlab-mcp-server/performance/sizing/))",
			Es: "Cuántas entradas (token, URL de GitLab) mantiene el pool. Acota entradas, no las llamadas ni las sesiones que contienen: esas las acota el proceso por su límite de descriptores (192 llamadas retenidas y 96 sesiones con estado con un límite duro de 1024), y nada lo configura ([Dimensionado](/gitlab-mcp-server/es/performance/sizing/))",
		},
		Description: Text{
			En: "Most (token, GitLab URL) entries the pool keeps, from `1` to `10000`. It bounds entries, not the sessions or calls they hold: the process bounds those by its descriptor limit, 192 held calls and 96 stateful sessions at once under a hard limit of 1024, and no flag moves either. See [Requests held open at once](/gitlab-mcp-server/operations/http-server/#requests-held-open-at-once)",
			Es: "Máximo de entradas (token, URL de GitLab) que guarda el pool, de `1` a `10000`. Acota entradas, no las sesiones ni las llamadas que retienen: esas las acota el proceso según su límite de descriptores, 192 llamadas retenidas y 96 sesiones con estado a la vez bajo un límite duro de 1024, y ningún flag mueve ninguno de los dos. Consulta [Peticiones retenidas a la vez](/gitlab-mcp-server/es/operations/http-server/#peticiones-retenidas-a-la-vez)",
		},
	},
	{
		Variable:    "GITLAB_MCP_SESSION_TIMEOUT",
		Flag:        "session-timeout",
		Transport:   TransportHTTP,
		EnvSection:  EnvHTTPPool,
		FlagType:    "duration",
		FlagDefault: "30m",
		Usage:       "Idle MCP session timeout; applies to --stateless=false only (under the default stateless transport each POST's session ends with its response). A session no client deletes keeps one of the process's session slots until it expires, and with 0 until its credential's pool entry is evicted",
		Default: Text{
			En: "`30m`",
			Es: "`30m`",
		},
		Accepts: Text{
			En: "Duration; `0` disables; at most `24h`",
			Es: "Duración; `0` lo desactiva; como mucho `24h`",
		},
		Effect: Text{
			En: "Idle timeout of a stateful MCP session, so `--stateless=false` only: under the default stateless transport each POST's session ends with its response. A session no client deletes holds one of the process's session slots until it expires, and with `0` until the pool evicts its credential, which startup warns about",
			Es: "Tiempo de inactividad de una sesión MCP con estado, así que solo con `--stateless=false`: con el transporte sin estado predeterminado, la sesión de cada POST termina con su respuesta. Una sesión que ningún cliente borra ocupa uno de los huecos de sesión del proceso hasta que caduca y, con `0`, hasta que el pool expulsa su credencial, de lo que avisa el arranque",
		},
		Description: Text{
			En: "Idle MCP session timeout, at most `24h`; a negative value refuses the start, as the variable does. Applies to `--stateless=false` only, since under the default stateless transport each POST's session ends with its response. A session no client deletes holds one of the process's session slots until it expires, and with `0` until the pool evicts its credential, which startup warns about",
			Es: "Timeout de sesión MCP inactiva, como mucho `24h`; un valor negativo impide el arranque, como con la variable. Solo se aplica con `--stateless=false`, porque con el transporte sin estado por defecto la sesión de cada POST termina con su respuesta. Una sesión que ningún cliente borra ocupa una de las plazas de sesión del proceso hasta que caduca, y con `0` hasta que el pool desaloja su credencial, de lo que avisa el arranque",
		},
	},
	{
		Flag:        "http-idle-timeout",
		FlagType:    "duration",
		FlagDefault: "0",
		Usage:       "HTTP server idle connection timeout; 0 (default) disables idle closure so nothing above the transport closes idle connections; set a positive duration to recycle idle connections sooner",
		Description: Text{
			En: "HTTP server idle connection timeout. `0` disables idle closure, so `--session-timeout` is the effective lifetime; a positive value recycles idle connections sooner, and a negative one is refused",
			Es: "Timeout de conexión inactiva del servidor HTTP. `0` desactiva el cierre por inactividad, así que `--session-timeout` es la vida efectiva; un valor positivo recicla antes las conexiones inactivas, y uno negativo se rechaza",
		},
	},
	{
		Variable:    "GITLAB_MCP_POOL_IDLE_TIMEOUT",
		Flag:        "pool-idle-timeout",
		Transport:   TransportHTTP,
		EnvSection:  EnvHTTPPool,
		FlagType:    "duration",
		FlagDefault: "1h",
		Usage:       "Reclaim a pooled per-token-and-URL credential entry after this long unused, except one with a live subscription (0 to disable)",
		Default: Text{
			En: "`1h`",
			Es: "`1h`",
		},
		Accepts: Text{
			En: "Duration; `0` disables; at most `24h`",
			Es: "Duración; `0` lo desactiva; como mucho `24h`",
		},
		Effect: Text{
			En: "Reclaims a credential's pool entry after this long unused. An entry with a live subscription is never idle by this measure",
			Es: "Recupera la entrada del pool de una credencial tras este tiempo sin uso. Una entrada con una suscripción viva nunca está inactiva según esta medida",
		},
		Description: Text{
			En: "Reclaim a pooled credential entry after this long unused, at most `24h`; `0` keeps entries until the size bound evicts them, and a negative value refuses the start, as the variable does. An entry with a live subscription is never idle by this measure",
			Es: "Recupera una entrada de credencial del pool tras este tiempo sin usarse, como mucho `24h`; `0` mantiene las entradas hasta que el límite de tamaño las desaloje, y un valor negativo impide el arranque, como con la variable. Una entrada con una suscripción viva nunca está inactiva según esta medida",
		},
	},
	{
		Variable:    "GITLAB_MCP_SESSION_REVALIDATE_INTERVAL",
		Flag:        "revalidate-interval",
		Transport:   TransportBoth,
		EnvSection:  EnvHTTPPool,
		FlagType:    "duration",
		FlagDefault: "15m",
		Usage:       "Token re-validation interval; 0 stops the periodic check, but an entry whose credential is older than %s is still rebuilt",
		Default: Text{
			En: "`15m`",
			Es: "`15m`",
		},
		Accepts: Text{
			En: "Duration; `0` stops the periodic check; at most `24h`",
			Es: "Duración; `0` detiene la comprobación periódica; como mucho `24h`",
		},
		Effect: Text{
			En: "How often each pooled credential is checked again, and on stdio how often a fine-grained token's grant and the instance version are read again, so a session follows an instance upgraded under it. With `0` neither happens, though in HTTP mode an entry whose credential is older than an hour is still rebuilt, which checks it again. Note the flag's shorter name",
			Es: "Cada cuánto se vuelve a comprobar cada credencial del pool y, en stdio, cada cuánto se vuelven a leer la concesión de un token de grano fino y la versión de la instancia, para que una sesión siga a una instancia actualizada debajo de ella. Con `0` no ocurre ninguna de las dos cosas, aunque en modo HTTP una entrada cuya credencial tiene más de una hora se reconstruye igualmente, lo que la vuelve a comprobar. Fíjate en el nombre más corto del flag",
		},
		Description: Text{
			En: "How often a pooled credential is re-validated against GitLab, at most `24h`; a negative value refuses the start, as the variable does. `0` stops the periodic check, but an entry whose credential is older than `1h` is still rebuilt, which re-runs the probe and ends any stateful session on it. On stdio the variable sets the interval a fine-grained token's grant is re-read at",
			Es: "Cada cuánto se revalida contra GitLab una credencial del pool, como mucho `24h`; un valor negativo impide el arranque, como con la variable. `0` detiene la comprobación periódica, pero una entrada cuya credencial tenga más de `1h` se reconstruye igualmente, lo que repite la sonda y termina cualquier sesión con estado que tenga. En stdio, la variable fija el intervalo con el que se vuelve a leer la concesión de un token de grano fino",
		},
	},
	{
		Flag:     "resource-documentation",
		FlagType: "string",
		Usage:    "https URL published as RFC 9728 resource_documentation; point it at a page describing your own OAuth application (its client ID and registered redirect URIs). Empty publishes this project's OAuth application page",
		Description: Text{
			En: "https URL published as RFC 9728 `resource_documentation`. Point it at a page describing your own OAuth application (its client ID and registered redirect URIs), so that a client arriving from a `401` challenge finds what it needs: RFC 9728 defines no field for a client identifier, so this is the only sanctioned way to lead a client to one. Like the two below, it is public and refuses the start when it holds a login, a token or a parameter whose name ends like that of a secret. Empty publishes this project's [OAuth application](/gitlab-mcp-server/operations/oauth-app/) page",
			Es: "URL https publicada como `resource_documentation` de RFC 9728. Apúntala a una página que describa tu propia aplicación OAuth (su client ID y sus URI de redirección registradas), para que un cliente que llega desde un desafío `401` encuentre lo que necesita: RFC 9728 no define ningún campo para un identificador de cliente, así que esta es la única forma sancionada de llevar a un cliente hasta uno. Como las dos siguientes, es pública e impide el arranque cuando contiene un login, un token o un parámetro cuyo nombre acaba como el de un secreto. Vacío publica la página [Aplicación OAuth](/gitlab-mcp-server/es/operations/oauth-app/) de este proyecto",
		},
	},
	{
		Flag:     "resource-policy-uri",
		FlagType: "string",
		Usage:    "https URL published as RFC 9728 resource_policy_uri; point it at your own page describing what this deployment does with the data reached through it. Empty publishes no policy link",
		Description: Text{
			En: "https URL published as RFC 9728 `resource_policy_uri`: your page on what this deployment does with the data reached through the tokens it accepts. Empty omits the field, the right default for a deployment with no such page, since an absent optional field is better than a dead link on a consent screen",
			Es: "URL https publicada como `resource_policy_uri` de RFC 9728: tu página sobre lo que hace este despliegue con los datos a los que llega con los tokens que acepta. Vacío omite el campo, el valor correcto para un despliegue sin esa página, porque un campo opcional ausente es mejor que un enlace roto en una pantalla de consentimiento",
		},
	},
	{
		Flag:     "resource-tos-uri",
		FlagType: "string",
		Usage:    "https URL published as RFC 9728 resource_tos_uri; point it at your own terms of service. Empty publishes no terms link",
		Description: Text{
			En: "https URL published as RFC 9728 `resource_tos_uri`: your terms of service. Empty omits the field",
			Es: "URL https publicada como `resource_tos_uri` de RFC 9728: tus condiciones de servicio. Vacío omite el campo",
		},
	},
	{
		Variable:    "GITLAB_MCP_DRAIN_DELAY",
		Flag:        "drain-delay",
		Transport:   TransportHTTP,
		EnvSection:  EnvHTTPPool,
		FlagType:    "duration",
		FlagDefault: "0",
		Usage:       "After SIGTERM, keep the listener open and answer /health with 503 draining for this long before closing it, so a balancer takes the instance out of rotation first (0 closes at once)",
		Default: Text{
			En: "`0`",
			Es: "`0`",
		},
		Accepts: Text{
			En: "Duration, at most `5m`",
			Es: "Duración, como mucho `5m`",
		},
		Effect: Text{
			En: "After `SIGTERM`, keeps the listener open and answers `/health` with `503 draining` for this long before closing it, so a balancer that polls `/health` takes the instance out first. Set it to at least one probe interval; `0` closes at once",
			Es: "Tras `SIGTERM`, mantiene abierto el listener y responde a `/health` con `503 draining` durante este tiempo antes de cerrarlo, para que un balanceador que consulta `/health` saque antes la instancia. Ponlo al menos en un intervalo de sondeo; `0` cierra de inmediato",
		},
		Description: Text{
			En: "After `SIGTERM`, keep the listener open and answer `/health` with `503 draining` for this long before closing it, so a balancer that polls `/health` takes the instance out of rotation first. `0` closes at once, and the most is `5m`. Set it to at least one probe interval; see [Health check](/gitlab-mcp-server/operations/http-server/#health-check)",
			Es: "Tras `SIGTERM`, mantiene el listener abierto y responde `/health` con `503 draining` durante este tiempo antes de cerrarlo, para que un balanceador que sondea `/health` saque antes la instancia de la rotación. `0` cierra al instante, y el máximo es `5m`. Ponlo al menos en un intervalo de sondeo; consulta [Verificación de salud](/gitlab-mcp-server/es/operations/http-server/#verificación-de-salud)",
		},
	},
	{
		Variable:    "GITLAB_MCP_AUTH_MODE",
		Flag:        "auth-mode",
		Transport:   TransportHTTP,
		EnvSection:  EnvHTTPAuth,
		FlagType:    "string",
		FlagDefault: "legacy",
		Usage:       "Authentication mode: legacy (default) or oauth",
		Default: Text{
			En: "`legacy`",
			Es: "`legacy`",
		},
		Accepts: Text{
			En: "`legacy`, `oauth`, in lower case",
			Es: "`legacy`, `oauth`, en minúsculas",
		},
		Effect: Text{
			En: "`legacy` takes a token per request in `PRIVATE-TOKEN` or `Authorization: Bearer`. `oauth` takes only a bearer token, verifies it against GitLab and publishes RFC 9728 protected-resource metadata; it requires `GITLAB_MCP_PUBLIC_URL` and an `https` instance ([HTTP server](/gitlab-mcp-server/operations/http-server/))",
			Es: "`legacy` acepta un token por petición en `PRIVATE-TOKEN` o `Authorization: Bearer`. `oauth` solo acepta un token bearer, lo verifica contra GitLab y publica metadatos de recurso protegido RFC 9728; exige `GITLAB_MCP_PUBLIC_URL` y una instancia `https` ([Servidor HTTP](/gitlab-mcp-server/es/operations/http-server/))",
		},
		Description: Text{
			En: "`legacy` (the `PRIVATE-TOKEN` header, or `Authorization: Bearer`) or `oauth` (RFC 9728 bearer verification), which requires an https `--gitlab-url` for every published instance (http only on loopback) and a valid `--public-url`. See [OAuth mode](/gitlab-mcp-server/operations/http-server/#oauth-mode)",
			Es: "`legacy` (la cabecera `PRIVATE-TOKEN`, o `Authorization: Bearer`) u `oauth` (verificación bearer de RFC 9728), que exige un `--gitlab-url` https para cada instancia publicada (http solo en loopback) y un `--public-url` válido. Consulta [Modo OAuth](/gitlab-mcp-server/es/operations/http-server/#modo-oauth)",
		},
	},
	{
		Variable:   "GITLAB_MCP_PUBLIC_URL",
		Flag:       "public-url",
		Transport:  TransportHTTP,
		EnvSection: EnvHTTPAuth,
		FlagType:   "string",
		Usage:      "Externally reachable origin of this deployment (https). Required with --auth-mode=oauth: it is the RFC 9728 protected-resource identifier",
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "An absolute `https://host[:port][/path]` URL with no `@` except one that opens the path (`/@org`), no trailing slash, no fragment and no query parameter that gives a value to a name that ends like that of a secret (`?private_token=...`); `http` only for `localhost`, `127.0.0.1` or `::1`",
			Es: "Una URL absoluta `https://host[:puerto][/ruta]` sin `@`, salvo la que abre la ruta (`/@org`), ni barra final ni fragmento, ni un parámetro de la query que dé valor a un nombre que acabe como el de un secreto (`?private_token=...`); `http` solo para `localhost`, `127.0.0.1` o `::1`",
		},
		Effect: Text{
			En: "The externally reachable address of the deployment. Required with `oauth`, where it is the RFC 9728 resource identifier; in `legacy` mode it is optional, and its origin is trusted for cross-origin browser requests",
			Es: "La dirección accesible desde fuera del despliegue. Obligatoria con `oauth`, donde es el identificador de recurso RFC 9728; en modo `legacy` es opcional, y su origen es de confianza para peticiones cross-origin del navegador",
		},
		Description: Text{
			En: "Externally reachable origin of this deployment (`scheme://host[:port][/path]`): https (http only for a loopback host), no fragment, no trailing slash and no credential, a query parameter whose name ends like that of a secret (`?private_token=...`) included. **Required with `--auth-mode=oauth`**, where it is the RFC 9728 protected-resource identifier and the metadata URL is derived from it. Optional in legacy mode, where its origin is added to the trusted origins",
			Es: "Origen accesible desde fuera de este despliegue (`scheme://host[:port][/path]`): https (http solo para un host de loopback), sin fragmento, sin barra final y sin credenciales, incluido un parámetro de la query cuyo nombre acaba como el de un secreto (`?private_token=...`). **Obligatoria con `--auth-mode=oauth`**, donde es el identificador de recurso protegido de RFC 9728 y de ella se deriva la URL de metadatos. Opcional en modo legacy, donde su origen se añade a los orígenes de confianza",
		},
	},
	{
		Variable:   "GITLAB_MCP_TRUSTED_ORIGINS",
		Flag:       "trusted-origins",
		Transport:  TransportHTTP,
		EnvSection: EnvHTTPAuth,
		FlagType:   "string",
		Usage:      "Comma-separated absolute origins (scheme://host[:port], e.g. an IP for local deploys) allowed to make cross-origin browser requests; '*' accepts any origin (disables the protection); empty rejects all. The --public-url origin is trusted automatically",
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "List of absolute origins (`scheme://host[:port]`), or `*`",
			Es: "Lista de orígenes absolutos (`esquema://host[:puerto]`), o `*`",
		},
		Effect: Text{
			En: "Origins allowed to make cross-origin browser requests. Empty refuses every cross-origin browser POST except from the `GITLAB_MCP_PUBLIC_URL` origin, which is trusted regardless; `*` accepts any origin and turns the protection off ([Cross-origin protection](/gitlab-mcp-server/operations/security/#cross-origin-protection))",
			Es: "Orígenes a los que se permite hacer peticiones cross-origin desde el navegador. Vacía, rechaza todo POST cross-origin del navegador salvo el del origen de `GITLAB_MCP_PUBLIC_URL`, que es de confianza en cualquier caso; `*` acepta cualquier origen y desactiva la protección ([Protección cross-origin](/gitlab-mcp-server/es/operations/security/#protección-cross-origin))",
		},
		Description: Text{
			En: "Comma-separated absolute origins (`scheme://host[:port]`; an IP is fine for a local deployment) allowed to make cross-origin browser requests. `*` accepts any origin and disables the protection. Empty adds none, though the `--public-url` origin is trusted regardless. A malformed entry refuses startup. See [Cross-origin protection](/gitlab-mcp-server/operations/security/#cross-origin-protection)",
			Es: "Orígenes absolutos (`scheme://host[:port]`; una IP sirve para un despliegue local), separados por comas, autorizados a hacer peticiones cross-origin desde un navegador. `*` acepta cualquier origen y desactiva la protección. Vacío no añade ninguno, aunque el origen de `--public-url` es de confianza de todos modos. Una entrada mal formada impide arrancar. Consulta [Protección cross-origin](/gitlab-mcp-server/es/operations/security/#protección-cross-origin)",
		},
	},
	{
		Flag:     "trusted-proxy-header",
		FlagType: "string",
		Usage:    "HTTP header containing the real client IP (e.g. X-Forwarded-For, X-Real-IP); believed only from the peers named in --trusted-proxies, which it requires",
		Description: Text{
			En: "HTTP header carrying the real client address behind a reverse proxy (e.g. `CF-Connecting-IP`, `X-Forwarded-For`, `X-Real-IP`), so that the authentication budgets charge callers rather than the proxy. Believed only on a connection from an address in `--trusted-proxies`, or from the socket's peer when it names `unix`, which it requires",
			Es: "Cabecera HTTP que lleva la dirección real del cliente tras un proxy inverso (p. ej. `CF-Connecting-IP`, `X-Forwarded-For`, `X-Real-IP`), para que los presupuestos de autenticación carguen a quien llama y no al proxy. Solo se cree en una conexión desde una dirección de `--trusted-proxies`, o desde el par del socket cuando nombra `unix`, que exige",
		},
	},
	{
		Flag:     "trusted-proxies",
		FlagType: "string",
		Usage:    "Comma-separated addresses or CIDR ranges of the reverse proxies whose --trusted-proxy-header is believed (e.g. 127.0.0.1,10.0.0.0/8), and unix for the proxy on a unix-socket --http-addr, where a list without it refuses startup; required with --trusted-proxy-header. Without the two flags every caller on a socket shares one authentication budget. The budgets key an IPv6 caller on its /64",
		Description: Text{
			En: "Comma-separated addresses or CIDR ranges of the reverse proxies whose `--trusted-proxy-header` is believed (e.g. `127.0.0.1,10.0.0.0/8`), and `unix` for the proxy that reaches a unix-socket `--http-addr`, whose peer has no address. A socket listener with addresses and no `unix` refuses startup, and so does `unix` on a TCP listener, since each trusts nobody; without the two flags every caller on a socket shares one budget. From any other peer the header is ignored and the peer itself is charged, so a caller who reaches the listener directly cannot choose the address its failures count against. For `X-Forwarded-For` the value is read from the right, skipping hops that are themselves listed, so the first unlisted hop is the client; a hop that is not an address charges the peer. A header sent as several field lines is read as one list, the lines joined in order, which is what HAProxy's `option forwardfor` produces. Required with `--trusted-proxy-header`, and refused without it",
			Es: "Direcciones o rangos CIDR, separados por comas, de los proxies inversos cuya `--trusted-proxy-header` se cree (p. ej. `127.0.0.1,10.0.0.0/8`), y `unix` para el proxy que llega a un `--http-addr` de socket unix, cuyo par no tiene dirección. Un listener de socket con direcciones y sin `unix` impide el arranque, igual que `unix` con un listener TCP, porque ninguno confía en nadie; sin los dos flags todos los clientes de un socket comparten un presupuesto. Desde cualquier otro par la cabecera se ignora y se carga al propio par, así que quien llega directamente al listener no puede elegir la dirección contra la que cuentan sus fallos. Con `X-Forwarded-For` el valor se lee desde la derecha, saltando los saltos que están en la lista, así que el primer salto que no está en ella es el cliente; un salto que no es una dirección carga al par. Una cabecera enviada en varias líneas de campo se lee como una sola lista, con las líneas unidas en orden, que es lo que produce `option forwardfor` de HAProxy. Obligatoria junto a `--trusted-proxy-header`, y se rechaza sin ella",
		},
	},
	{
		Variable:    "GITLAB_MCP_OAUTH_CACHE_TTL",
		Flag:        "oauth-cache-ttl",
		Transport:   TransportHTTP,
		EnvSection:  EnvHTTPAuth,
		FlagType:    "duration",
		FlagDefault: "15m",
		Usage:       "OAuth token cache TTL",
		Default: Text{
			En: "`15m`",
			Es: "`15m`",
		},
		Accepts: Text{
			En: "Duration from `1m` to `2h`; `0` or a negative value refuses the start, as it does through the flag",
			Es: "Duración de `1m` a `2h`; `0` o un valor negativo impide el arranque, como con el flag",
		},
		Effect: Text{
			En: "How long a verified OAuth identity is reused. The cache holds at most 10000 identities whatever the lifetime, dropping an expired one or else the least recently used, and at most 16 verifications run at once; neither figure is configurable ([The server's identity cache](/gitlab-mcp-server/operations/oauth-app/#the-servers-identity-cache))",
			Es: "Cuánto tiempo se reutiliza una identidad OAuth verificada. La caché guarda como mucho 10000 identidades sea cual sea la duración y, para hacer sitio, descarta una caducada o, si no hay ninguna, la que lleva más tiempo sin usarse; a la vez se ejecutan como mucho 16 verificaciones, y ninguna de las dos cifras es configurable ([La caché de identidades del servidor](/gitlab-mcp-server/es/operations/oauth-app/#la-caché-de-identidades-del-servidor))",
		},
		Description: Text{
			En: "How long a verified OAuth token identity is cached, from `1m` to `2h`; used only with `--auth-mode=oauth`, but `0` or a negative value refuses the start in either mode, as the variable does. The cache holds at most 10,000 identities whatever the TTL, dropping an expired one, or else the one used least recently, when full",
			Es: "Cuánto se guarda en caché la identidad de un token OAuth verificado, de `1m` a `2h`; solo se usa con `--auth-mode=oauth`, pero `0` o un valor negativo impide el arranque en cualquiera de los dos modos, como con la variable. La caché guarda como mucho 10.000 identidades sea cual sea el TTL, y cuando está llena descarta una caducada o, si no la hay, la usada hace más tiempo",
		},
	},
	{
		Variable:   "GITLAB_MCP_OAUTH_CLIENT_UID",
		Flag:       "oauth-client-uid",
		Transport:  TransportHTTP,
		EnvSection: EnvHTTPAuth,
		FlagType:   "string",
		Usage:      "Comma-separated GitLab OAuth application uids whose tokens this deployment admits. Empty (default) admits any credential the instance accepts; setting it also refuses personal access tokens, which belong to no application",
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "List of GitLab OAuth application uids",
			Es: "Lista de uids de aplicaciones OAuth de GitLab",
		},
		Effect: Text{
			En: "Admits only tokens minted for these applications. Empty admits any credential the instance accepts; setting it refuses personal access tokens, which belong to no application. GitLab publishes no audience binding, so this is the recipient check available ([ADR-0019](https://github.com/jmrplens/gitlab-mcp-server/blob/main/docs/development/adr/adr-0019-audience-binding-unavailable-at-the-authorization-server.md), [Admitting only your own application](/gitlab-mcp-server/operations/oauth-app/#admitting-only-your-own-application))",
			Es: "Solo admite tokens emitidos para estas aplicaciones. Vacía, admite cualquier credencial que acepte la instancia; definida, rechaza los tokens de acceso personal, que no pertenecen a ninguna aplicación. GitLab no publica vinculación de audiencia, así que esta es la comprobación de destinatario disponible ([ADR-0019](https://github.com/jmrplens/gitlab-mcp-server/blob/main/docs/development/adr/adr-0019-audience-binding-unavailable-at-the-authorization-server.md), [Admitir solo tu propia aplicación](/gitlab-mcp-server/es/operations/oauth-app/#admitir-solo-tu-propia-aplicación))",
		},
		Description: Text{
			En: "Comma-separated GitLab OAuth application uids whose tokens this deployment admits. Empty admits any credential the instance accepts; setting it also refuses personal access tokens, which belong to no application. It stands in for audience binding, which GitLab does not offer; see [ADR-0019](https://github.com/jmrplens/gitlab-mcp-server/blob/main/docs/development/adr/adr-0019-audience-binding-unavailable-at-the-authorization-server.md)",
			Es: "uids de aplicaciones OAuth de GitLab, separados por comas, cuyos tokens admite este despliegue. Vacío admite cualquier credencial que acepte la instancia; ponerlo rechaza también los tokens de acceso personal, que no pertenecen a ninguna aplicación. Sustituye a la vinculación de audiencia, que GitLab no ofrece; consulta el [ADR-0019](https://github.com/jmrplens/gitlab-mcp-server/blob/main/docs/development/adr/adr-0019-audience-binding-unavailable-at-the-authorization-server.md)",
		},
	},
	{
		Variable:    "GITLAB_MCP_RATE_LIMIT_RPS",
		Flag:        "rate-limit-rps",
		Transport:   TransportBoth,
		EnvSection:  EnvRateLimits,
		FlagType:    "float",
		FlagDefault: "10",
		Usage:       "Per-credential rate limit, in requests/second, on every call that reaches GitLab, plus tools/list on a bucket of its own refilled a tenth as fast; each pooled token and URL pair draws on its own buckets, and a listing is also charged, in tools, to one bucket the whole process shares (0 disables all of them)",
		Default: Text{
			En: "`0` on stdio, `10` in HTTP mode",
			Es: "`0` en stdio, `10` en modo HTTP",
		},
		Accepts: Text{
			En: "A non-negative number, at most 1000; `0` disables",
			Es: "Un número no negativo, como mucho 1000; `0` lo desactiva",
		},
		Effect: Text{
			En: "Per-credential limit, in requests a second, on every call that reaches GitLab (`tools/call`, `resources/read`, `resources/subscribe`, `subscriptions/listen`, `prompts/get`), plus `completion/complete` on a bucket of its own with ten times the rate and the burst, and `tools/list` on a bucket of its own refilled a tenth as fast. A listing is also charged, in the tools it carries, to one bucket the whole process shares (3000 a second, 48000 in hand, not configurable). `0` turns all of them off. On stdio this variable is the only switch ([Rate limiting tool invocations](/gitlab-mcp-server/operations/security/#rate-limiting-tool-invocations))",
			Es: "Límite por credencial, en peticiones por segundo, de toda llamada que llega a GitLab (`tools/call`, `resources/read`, `resources/subscribe`, `subscriptions/listen`, `prompts/get`), más `completion/complete` en un bucket propio con diez veces la tasa y el burst, y `tools/list` en un bucket propio que se rellena diez veces más despacio. Un listado se cobra además, en las herramientas que lleva, a un bucket que comparte todo el proceso (3000 por segundo, 48000 disponibles, no configurable). `0` los apaga todos. En stdio esta variable es el único interruptor ([Limitar la frecuencia de invocación de herramientas](/gitlab-mcp-server/es/operations/security/#limitar-la-frecuencia-de-invocación-de-herramientas))",
		},
		Description: Text{
			En: "Per-credential rate limit, in requests a second, on every call that reaches GitLab (`tools/call`, `resources/read`, `resources/subscribe`, `subscriptions/listen`, `prompts/get`), plus `completion/complete` on a bucket of its own with ten times the rate and the burst, and `tools/list` on a bucket of its own refilled a tenth as fast, with the same burst. A listing is also charged first, in the tools it carries, to one bucket the whole process shares: 3000 tools a second with 48000 in hand, not configurable. `0` turns all of them off, and the most is `1000`. Stdio ignores the flag and says so: there `GITLAB_MCP_RATE_LIMIT_RPS` is the switch, and it defaults to `0`. See [Rate limiting](/gitlab-mcp-server/operations/http-server/#rate-limiting)",
			Es: "Límite de tasa por credencial, en peticiones por segundo, sobre toda llamada que llega a GitLab (`tools/call`, `resources/read`, `resources/subscribe`, `subscriptions/listen`, `prompts/get`), más `completion/complete` en un bucket propio con diez veces la tasa y el burst, y `tools/list` en un bucket propio que se rellena diez veces más despacio, con el mismo burst. Un listado se cobra además primero, en las herramientas que lleva, a un bucket que comparte todo el proceso: 3000 herramientas por segundo con 48000 disponibles, no configurable. `0` los desactiva todos, y el máximo es `1000`. Stdio ignora el flag y lo dice: allí el interruptor es `GITLAB_MCP_RATE_LIMIT_RPS`, que por defecto vale `0`. Consulta [Limitación de tasa](/gitlab-mcp-server/es/operations/http-server/#limitación-de-tasa)",
		},
	},
	{
		Variable:    "GITLAB_MCP_RATE_LIMIT_BURST",
		Flag:        "rate-limit-burst",
		Transport:   TransportBoth,
		EnvSection:  EnvRateLimits,
		FlagType:    "int",
		FlagDefault: "40",
		Usage:       "Token-bucket burst size when --rate-limit-rps > 0",
		Default: Text{
			En: "`40`",
			Es: "`40`",
		},
		Accepts: Text{
			En: "An integer from 0 to 10000",
			Es: "Un entero de 0 a 10000",
		},
		Effect: Text{
			En: "The bucket size while the limit is on. With the limiter on, a burst below 1 refuses the start in both transports",
			Es: "El tamaño del bucket mientras el límite está activo. Con el limitador activo, una ráfaga menor que 1 impide el arranque en los dos transportes",
		},
		Description: Text{
			En: "Token-bucket burst size, at most `10000`. While `--rate-limit-rps` is above `0` it must be at least `1`",
			Es: "Tamaño del token bucket, como mucho `10000`. Mientras `--rate-limit-rps` está por encima de `0` debe ser al menos `1`",
		},
	},
	{
		Variable:    "GITLAB_MCP_AUTH_FAILURE_LIMIT",
		Flag:        "auth-failure-limit",
		Transport:   TransportHTTP,
		EnvSection:  EnvRateLimits,
		FlagType:    "int",
		FlagDefault: "10",
		Usage:       "Failed authentications one address, an IPv6 one by its /64, may produce inside --auth-failure-window before it is blocked for the rest of it (0 disables this budget)",
		Default: Text{
			En: "`10`",
			Es: "`10`",
		},
		Accepts: Text{
			En: "An integer from 0 to 100000; `0` disables",
			Es: "Un entero de 0 a 100000; `0` lo desactiva",
		},
		Effect: Text{
			En: "Failed authentications one address, an IPv6 one by the `/64` it lies in, may produce inside the failure window before it is blocked. `0` turns this budget off rather than blocking on the first failure. Separately, ten `/64`s of one IPv6 `/48` with a credential refused inside the distinct window block the `/48`, a figure no variable sets ([Authentication budgets](/gitlab-mcp-server/operations/security/#authentication-budgets))",
			Es: "Autenticaciones fallidas que puede producir una dirección, una IPv6 por el `/64` en el que está, dentro de la ventana de fallos antes de quedar bloqueada. `0` apaga este presupuesto en lugar de bloquear al primer fallo. Aparte, diez `/64` de un mismo `/48` IPv6 con una credencial rechazada dentro de la ventana de credenciales distintas bloquean el `/48`, una cifra que ninguna variable fija ([Presupuestos de autenticación](/gitlab-mcp-server/es/operations/security/#presupuestos-de-autenticación))",
		},
		Description: Text{
			En: "Failed authentications one address may produce inside `--auth-failure-window` before it is blocked for the rest of it, from `0` to `100000`. `0` turns this budget off rather than blocking on the first failure. An IPv6 address is keyed by the `/64` it lies in, and ten `/64`s of one `/48` with a credential refused inside `--auth-distinct-token-window` block the `/48`, a figure no flag sets. See [Authentication budgets](/gitlab-mcp-server/operations/security/#authentication-budgets)",
			Es: "Autenticaciones fallidas que una dirección puede producir dentro de `--auth-failure-window` antes de quedar bloqueada el resto de la ventana, de `0` a `100000`. `0` desactiva este presupuesto en lugar de bloquear al primer fallo. Una dirección IPv6 se indexa por el `/64` en el que está, y diez `/64` de un mismo `/48` con una credencial rechazada dentro de `--auth-distinct-token-window` bloquean el `/48`, una cifra que ningún flag fija. Consulta [Presupuestos de autenticación](/gitlab-mcp-server/es/operations/security/#presupuestos-de-autenticación)",
		},
	},
	{
		Variable:    "GITLAB_MCP_AUTH_FAILURE_WINDOW",
		Flag:        "auth-failure-window",
		Transport:   TransportHTTP,
		EnvSection:  EnvRateLimits,
		FlagType:    "duration",
		FlagDefault: "1m",
		Usage:       "Window the failure budget counts in, and the step the distinct-token escalation is built from: one window, then ten, then sixty (0 disables the failure budget alone; the escalation then steps by the default)",
		Default: Text{
			En: "`1m`",
			Es: "`1m`",
		},
		Accepts: Text{
			En: "Duration; `0` disables; at most `24h`",
			Es: "Duración; `0` lo desactiva; como mucho `24h`",
		},
		Effect: Text{
			En: "The window the failure budget counts in, and the step the distinct-credential escalation is built from: one window, then ten, then sixty. `0` turns the failure budget off and nothing else: the escalation then steps by the default `1m`",
			Es: "La ventana en la que cuenta el presupuesto de fallos, y el paso con el que se construye la escalada de credenciales distintas: una ventana, después diez, después sesenta. `0` apaga el presupuesto de fallos y nada más: la escalada pasa a avanzar con el `1m` predeterminado",
		},
		Description: Text{
			En: "Window the failure budget counts in, and the step the distinct-credential escalation is built from: one window, then ten, then sixty. At most `24h`; `0` turns the failure budget off and nothing else: the escalation and the IPv6 `/48` aggregate then step by the default `1m`",
			Es: "Ventana en la que cuenta el presupuesto de fallos, y el paso con el que se construye la escalada de credenciales distintas: una ventana, después diez, después sesenta. Como mucho `24h`; `0` desactiva el presupuesto de fallos y nada más: la escalada y el agregado `/48` de IPv6 pasan a avanzar con el `1m` por defecto",
		},
	},
	{
		Variable:    "GITLAB_MCP_AUTH_DISTINCT_TOKEN_LIMIT",
		Flag:        "auth-distinct-token-limit",
		Transport:   TransportHTTP,
		EnvSection:  EnvRateLimits,
		FlagType:    "int",
		FlagDefault: "50",
		Usage:       "Distinct credentials one address, an IPv6 one by its /64, may have refused inside --auth-distinct-token-window before it is blocked, for longer each time (0 disables this budget)",
		Default: Text{
			En: "`50`",
			Es: "`50`",
		},
		Accepts: Text{
			En: "An integer from 0 to 100000; `0` disables",
			Es: "Un entero de 0 a 100000; `0` lo desactiva",
		},
		Effect: Text{
			En: "Distinct credentials one address, an IPv6 one by its `/64`, may have refused inside the distinct window before it is blocked, for longer each time. A person has one token and a fleet behind a NAT has one each, so this count is what only an attack produces",
			Es: "Credenciales distintas que una dirección, una IPv6 por su `/64`, puede ver rechazadas dentro de la ventana de credenciales distintas antes de quedar bloqueada, cada vez durante más tiempo. Una persona tiene un token y una flota tras un NAT tiene uno por máquina, así que este recuento solo lo produce un ataque",
		},
		Description: Text{
			En: "Distinct credentials one address, an IPv6 one by its `/64`, may have refused inside `--auth-distinct-token-window` before it is blocked, for longer each time, from `0` to `100000`; `0` turns this budget off. A person has one token and a fleet behind a NAT has one each, so only a spray reaches this count. A credential the pool already holds is still served from a blocked address",
			Es: "Credenciales distintas que una dirección, una IPv6 por su `/64`, puede tener rechazadas dentro de `--auth-distinct-token-window` antes de quedar bloqueada, cada vez durante más tiempo, de `0` a `100000`; `0` desactiva este presupuesto. Una persona tiene un token y una flota tras un NAT tiene uno cada máquina, así que solo un ataque de rociado de credenciales alcanza este recuento. Una credencial que el pool ya tiene se sigue sirviendo desde una dirección bloqueada",
		},
	},
	{
		Variable:    "GITLAB_MCP_AUTH_DISTINCT_TOKEN_WINDOW",
		Flag:        "auth-distinct-token-window",
		Transport:   TransportHTTP,
		EnvSection:  EnvRateLimits,
		FlagType:    "duration",
		FlagDefault: "10m",
		Usage:       "Window the distinct-credential budget counts in",
		Default: Text{
			En: "`10m`",
			Es: "`10m`",
		},
		Accepts: Text{
			En: "Duration; `0` disables; at most `24h`",
			Es: "Duración; `0` lo desactiva; como mucho `24h`",
		},
		Effect: Text{
			En: "The window the distinct-credential budget counts in",
			Es: "La ventana en la que cuenta el presupuesto de credenciales distintas",
		},
		Description: Text{
			En: "Window the distinct-credential budget counts in, at most `24h`; `0` turns that budget off. The IPv6 `/48` aggregate counts in it too, and in the default window when it is `0`",
			Es: "Ventana en la que cuenta el presupuesto de credenciales distintas, como mucho `24h`; `0` desactiva ese presupuesto. El agregado `/48` de IPv6 también cuenta en ella, y en la ventana por defecto cuando vale `0`",
		},
	},
	{
		Variable:    "GITLAB_MCP_DISCOVERY_RATE_LIMIT_RPS",
		Flag:        "discovery-rate-limit-rps",
		Transport:   TransportHTTP,
		EnvSection:  EnvRateLimits,
		FlagType:    "float",
		FlagDefault: "20",
		Usage:       "Requests a second one client address, an IPv6 one by its /64, may make for the documents served without a credential: the two server cards and the RFC 9728 metadata, one bucket for the three (0 disables it, for a reverse proxy that limits these paths already)",
		Default: Text{
			En: "`20`",
			Es: "`20`",
		},
		Accepts: Text{
			En: "A non-negative number, at most 1000; `0` disables",
			Es: "Un número no negativo, como mucho 1000; `0` lo desactiva",
		},
		Effect: Text{
			En: "Requests a second one client address, an IPv6 one by its `/64`, may make for the documents served without a credential, the two server cards and the RFC 9728 metadata, one bucket for the three. A revalidation and a CORS preflight count; a request past it is refused `429` with `Retry-After: 1` ([Rate limiting the discovery documents](/gitlab-mcp-server/operations/http-server/#rate-limiting-the-discovery-documents))",
			Es: "Peticiones por segundo que una dirección de cliente, una IPv6 por su `/64`, puede hacer a los documentos que se sirven sin credencial, las dos fichas del servidor y los metadatos RFC 9728, con un único cubo para los tres. Una revalidación y una petición previa de CORS cuentan; una petición que lo supera se rechaza con `429` y `Retry-After: 1` ([Limitación de tasa de los documentos de descubrimiento](/gitlab-mcp-server/es/operations/http-server/#limitación-de-tasa-de-los-documentos-de-descubrimiento))",
		},
		Description: Text{
			En: "Requests a second one client address, an IPv6 one by its `/64`, may make for the documents served without a credential: the SEP-2127 server card, the legacy enumerating card and the RFC 9728 metadata, at every path each is published at, one bucket for the three. A revalidation answered `304` and a CORS preflight count; `/health` and the MCP endpoint do not. A request past it is refused `429` with `Retry-After: 1`. `0` turns it off, for a reverse proxy that limits these paths already, and the most is `1000`. See [Rate limiting the discovery documents](/gitlab-mcp-server/operations/http-server/#rate-limiting-the-discovery-documents)",
			Es: "Peticiones por segundo que una dirección de cliente, una IPv6 por su `/64`, puede hacer a los documentos que se sirven sin credencial: la ficha SEP-2127 del servidor, la ficha enumerativa heredada y los metadatos RFC 9728, en cada ruta donde se publica cada uno, con un único cubo para los tres. Una revalidación respondida con `304` y una petición previa de CORS cuentan; `/health` y el endpoint MCP no. Una petición que lo supera se rechaza con `429` y `Retry-After: 1`. `0` lo desactiva, para un proxy inverso que ya limita estas rutas, y el máximo es `1000`. Consulta [Limitación de tasa de los documentos de descubrimiento](/gitlab-mcp-server/es/operations/http-server/#limitación-de-tasa-de-los-documentos-de-descubrimiento)",
		},
	},
	{
		Variable:    "GITLAB_MCP_DISCOVERY_RATE_LIMIT_BURST",
		Flag:        "discovery-rate-limit-burst",
		Transport:   TransportHTTP,
		EnvSection:  EnvRateLimits,
		FlagType:    "int",
		FlagDefault: "200",
		Usage:       "Requests the discovery documents' bucket holds at once (0 disables it)",
		Default: Text{
			En: "`200`",
			Es: "`200`",
		},
		Accepts: Text{
			En: "An integer from 0 to 10000; `0` disables",
			Es: "Un entero de 0 a 10000; `0` lo desactiva",
		},
		Effect: Text{
			En: "Requests that bucket holds at once",
			Es: "Peticiones que ese cubo admite de una vez",
		},
		Description: Text{
			En: "Requests that bucket holds at once, at most `10000`; `0` turns it off too",
			Es: "Peticiones que ese cubo admite de una vez, como mucho `10000`; `0` también lo desactiva",
		},
	},
	{
		Variable:    "GITLAB_MCP_TELEMETRY",
		Flag:        "telemetry",
		Transport:   TransportBoth,
		EnvSection:  EnvTelemetry,
		FlagType:    "bool",
		FlagDefault: "false",
		Usage:       "Export OpenTelemetry traces, metrics and logs over OTLP. Off by default. Endpoint and credentials come from the standard OTEL_EXPORTER_OTLP_* environment variables; see the documentation for a worked example",
		Default: Text{
			En: "`false`",
			Es: "`false`",
		},
		Accepts: Text{
			En: "`true` or `false`, in any case; anything else warns and counts as false",
			Es: "`true` o `false`, sin distinguir mayúsculas; cualquier otra cosa avisa y cuenta como falso",
		},
		Effect: Text{
			En: "Exports traces, metrics and logs over OTLP. `OTEL_SDK_DISABLED=true` vetoes it",
			Es: "Exporta trazas, métricas y registros por OTLP. `OTEL_SDK_DISABLED=true` lo veta",
		},
		Description: Text{
			En: "Export OpenTelemetry traces, metrics and logs over OTLP. `OTEL_SDK_DISABLED=true` vetoes it whatever the flag says. A telemetry pipeline that fails to start is logged, and the server keeps serving",
			Es: "Exporta trazas, métricas y logs de OpenTelemetry por OTLP. `OTEL_SDK_DISABLED=true` lo veta diga lo que diga el flag. Un pipeline de telemetría que no arranca se registra, y el servidor sigue sirviendo",
		},
	},
	{
		Variable:    "GITLAB_MCP_TELEMETRY_IDENTITY",
		Flag:        "telemetry-identity",
		Transport:   TransportBoth,
		EnvSection:  EnvTelemetry,
		FlagType:    "string",
		FlagDefault: "none",
		Usage:       "How much telemetry records about who made a call: none (default, records nobody), pseudonymous (a per-process digest that correlates one caller's calls without naming them), or full (the GitLab instance, user id and username)",
		Default: Text{
			En: "`none`",
			Es: "`none`",
		},
		Accepts: Text{
			En: "`none`, `pseudonymous`, `full`, in any case",
			Es: "`none`, `pseudonymous`, `full`, sin distinguir mayúsculas",
		},
		Effect: Text{
			En: "What telemetry records about who made a call: nobody, a keyed digest that correlates one caller's calls without naming them, or the GitLab instance, user id and username. Identity never reaches a metric. With telemetry on, a value it does not recognize refuses the start ([Recording who made a call](/gitlab-mcp-server/operations/telemetry/#recording-who-made-a-call))",
			Es: "Qué registra la telemetría sobre quién hizo una llamada: nadie, un resumen con clave que correlaciona las llamadas de quien llama sin nombrarlo, o la instancia de GitLab y el id y el nombre de usuario en ella. La identidad nunca llega a una métrica. Con la telemetría activa, un valor que no reconoce impide el arranque ([Registrar quién hizo la llamada](/gitlab-mcp-server/es/operations/telemetry/#registrar-quién-hizo-la-llamada))",
		},
		Description: Text{
			En: "What telemetry records about who made a call: `none` records nobody, `pseudonymous` a per-process HMAC digest that correlates one caller's calls without naming them, `full` the GitLab instance, user id and username. While telemetry is on, a value it does not recognize refuses the start, naming the flag; off, or vetoed by `OTEL_SDK_DISABLED`, nothing is exported under it and it refuses nothing. See [Recording who made a call](/gitlab-mcp-server/operations/telemetry/#recording-who-made-a-call)",
			Es: "Qué registra la telemetría sobre quién hizo una llamada: `none` no registra a nadie, `pseudonymous` un resumen HMAC por proceso que correlaciona las llamadas de una persona sin nombrarla, `full` la instancia de GitLab y el id y el nombre de usuario en ella. Con la telemetría activa, un valor que no reconoce impide el arranque y el error nombra el flag; desactivada, o vetada por `OTEL_SDK_DISABLED`, nada se exporta bajo él y no impide nada. Consulta [Registrar quién hizo la llamada](/gitlab-mcp-server/es/operations/telemetry/#registrar-quién-hizo-la-llamada)",
		},
	},
	{
		Variable:        "GITLAB_MCP_TELEMETRY_IDENTITY_KEY",
		Transport:       TransportBoth,
		EnvSection:      EnvTelemetry,
		NoFlagOnPurpose: true,
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "Any secret",
			Es: "Cualquier secreto",
		},
		Effect: Text{
			En: "The secret the `pseudonymous` policy derives its keys from (HKDF-SHA256). Empty generates one per process, so a digest means something within one process only; set it when replicas must agree or a count has to survive a restart, and keep it away from wherever the telemetry lands. It has no flag because process arguments are readable through `/proc`",
			Es: "El secreto del que la política `pseudonymous` deriva sus claves (HKDF-SHA256). Vacío genera uno por proceso, así que un resumen solo significa algo dentro de un proceso; defínelo cuando varias réplicas deban coincidir o un recuento tenga que sobrevivir a un reinicio, y mantenlo lejos de donde acabe la telemetría. No tiene flag porque los argumentos de un proceso se pueden leer a través de `/proc`",
		},
	},
	{
		Variable:   "GITLAB_MCP_TELEMETRY_IDENTITY_ROTATION",
		Flag:       "telemetry-identity-rotation",
		Transport:  TransportBoth,
		EnvSection: EnvTelemetry,
		FlagType:   "string",
		Usage:      "how long a generated pseudonymisation key lives, e.g. 24h; empty or 0 keeps it for the life of the process",
		Default: Text{
			En: "Empty",
			Es: "Vacío",
		},
		Accepts: Text{
			En: "Duration; empty or `0` keeps the key for the life of the process; at most 30 days (`720h`)",
			Es: "Duración; vacío o `0` conserva la clave toda la vida del proceso; como mucho 30 días (`720h`)",
		},
		Effect: Text{
			En: "How long a generated key lives. With telemetry on, a value that does not parse or is out of range refuses the start. Ignored when `GITLAB_MCP_TELEMETRY_IDENTITY_KEY` is set, whatever it says, so it refuses nothing beside a key; while telemetry is on under `pseudonymous` or `full`, a positive duration set beside the key is named at `WARN`",
			Es: "Cuánto vive una clave generada. Con la telemetría activa, un valor que no se puede interpretar o fuera de rango impide el arranque. Se ignora cuando está definida `GITLAB_MCP_TELEMETRY_IDENTITY_KEY`, diga lo que diga, así que junto a una clave no impide nada; con la telemetría activa y `pseudonymous` o `full`, una duración positiva definida junto a la clave se nombra en `WARN`",
		},
		Description: Text{
			En: "How long a generated pseudonymisation key lives, e.g. `24h`. Empty or `0` keeps it for the life of the process, and 30 days (`720h`) is the ceiling; while telemetry is on, a value that does not parse, is negative or exceeds it refuses the start, naming the flag. Ignored, whatever it says, when `GITLAB_MCP_TELEMETRY_IDENTITY_KEY` is set; while telemetry is on under `pseudonymous` or `full`, a positive duration given beside the key is named at `WARN`",
			Es: "Cuánto vive una clave de seudonimización generada, p. ej. `24h`. Vacío o `0` la mantiene lo que dure el proceso, y 30 días (`720h`) es el techo; con la telemetría activa, un valor que no se puede analizar, que es negativo o que lo supera impide el arranque y el error nombra el flag. Se ignora, diga lo que diga, cuando `GITLAB_MCP_TELEMETRY_IDENTITY_KEY` está definida; con la telemetría activa y `pseudonymous` o `full`, una duración positiva dada junto a la clave se nombra en `WARN`",
		},
	},
	{
		Variable:    "GITLAB_MCP_TELEMETRY_TOOL_NAME",
		Flag:        "telemetry-tool-name",
		Transport:   TransportBoth,
		EnvSection:  EnvTelemetry,
		FlagType:    "string",
		FlagDefault: "auto",
		Usage:       "Whether the tool name is a metric dimension: auto (default; on for the dynamic and meta surfaces, off for individual, where ~1000 tools would exhaust the cardinality limit), on, or off",
		Default: Text{
			En: "`auto`",
			Es: "`auto`",
		},
		Accepts: Text{
			En: "`auto`, `on`, `off`, in any case; anything else is logged at `ERROR` and read as `auto`",
			Es: "`auto`, `on`, `off`, sin distinguir mayúsculas; cualquier otra cosa se registra en `ERROR` y se lee como `auto`",
		},
		Effect: Text{
			En: "Whether `gen_ai.tool.name` and `gitlab_mcp.action` are metric dimensions, the two together, since on individual each tool is one action. `auto` keeps them on the dynamic and meta surfaces and drops them on individual, where about a thousand tools would exhaust the SDK's cardinality limit and fold the long tail into one overflow series. `gitlab_mcp.domain` is kept either way",
			Es: "Si `gen_ai.tool.name` y `gitlab_mcp.action` son dimensiones de las métricas, las dos a la vez, porque en individual cada herramienta es una acción. `auto` las mantiene en las superficies dinámica y meta y las quita en individual, donde un millar de herramientas agotaría el límite de cardinalidad del SDK y plegaría la cola larga en una única serie de desbordamiento. `gitlab_mcp.domain` se mantiene en todos los casos",
		},
		Description: Text{
			En: "Whether `gen_ai.tool.name` and `gitlab_mcp.action` are metric dimensions, the two together: `auto` keeps them on the dynamic and meta surfaces and drops them on individual, where about a thousand tools would exhaust the SDK's cardinality limit; `on` and `off` force it. `gitlab_mcp.domain` is kept either way. A value it does not recognize is logged and read as `auto`",
			Es: "Si `gen_ai.tool.name` y `gitlab_mcp.action` son dimensiones de métrica, las dos a la vez: `auto` las mantiene en las superficies dinámica y meta y las quita en la individual, donde un millar de herramientas agotaría el límite de cardinalidad del SDK; `on` y `off` lo fuerzan. `gitlab_mcp.domain` se mantiene en todos los casos. Un valor que no reconoce se registra y se lee como `auto`",
		},
	},
}

// cliLayout is the command-line reference's tables in page order, each with
// the flags it lists in the order it lists them. Every flag of settingsTable
// is in exactly one, which TestSettingsTable_EveryFlagIsInOneCLITable holds.
var cliLayout = []CLIGroup{
	{
		Section: CLIGeneral,
		Flags: []string{
			"help",
			"version",
			"shutdown",
			"probe",
			"tool-search",
			"check",
			"env-file",
			"transport",
			"http",
		},
	},
	{
		Section: CLIEnvBacked,
		Flags: []string{
			"log-level",
			"upload-max-file-size",
			"yolo-mode",
			"description-substitutions",
			"allow-private-instances",
			"pprof-addr",
			"max-listen-streams",
			"language",
		},
	},
	{
		Section: CLITelemetry,
		Flags: []string{
			"telemetry",
			"telemetry-identity",
			"telemetry-identity-rotation",
			"telemetry-tool-name",
		},
	},
	{
		Section: CLIHTTPListener,
		Flags: []string{
			"http-addr",
			"http-socket-mode",
			"tls-cert",
			"tls-key",
			"allow-plaintext-http",
			"stateless",
			"json-response",
			"max-request-body-bytes",
			"session-timeout",
			"http-idle-timeout",
		},
	},
	{
		Section: CLIHTTPGitLab,
		Flags: []string{
			"gitlab-url",
			"allow-any-gitlab-url",
			"skip-tls-verify",
			"tier",
			"ignore-scopes",
		},
	},
	{
		Section: CLIHTTPSurface,
		Flags: []string{
			"tool-surface",
			"capability-surface",
			"meta-param-schema",
			"embedded-resources",
			"exclude-tools",
			"read-only",
			"safe-mode",
		},
	},
	{
		Section: CLIHTTPAuth,
		Flags: []string{
			"auth-mode",
			"public-url",
			"oauth-cache-ttl",
			"oauth-client-uid",
			"revalidate-interval",
			"resource-documentation",
			"resource-policy-uri",
			"resource-tos-uri",
		},
	},
	{
		Section: CLIHTTPLimits,
		Flags: []string{
			"max-http-clients",
			"pool-idle-timeout",
			"action-timeout",
			"drain-delay",
			"rate-limit-rps",
			"rate-limit-burst",
			"auth-failure-limit",
			"auth-failure-window",
			"auth-distinct-token-limit",
			"auth-distinct-token-window",
			"discovery-rate-limit-rps",
			"discovery-rate-limit-burst",
			"trusted-origins",
			"trusted-proxy-header",
			"trusted-proxies",
		},
	},
}

// httpEquivalences is the environment reference's HTTP mode equivalents in
// page order: which variable and which flag carry the same setting. Every
// setting but the one-shot flags is in exactly one row, which
// TestSettingsTable_EverySettingIsInOneEquivalence holds.
var httpEquivalences = []Equivalence{
	{
		Variables: []string{"GITLAB_MCP_ENV_FILE"},
		Flags:     []string{"env-file"},
		Notes: Text{
			En: "Both transports; the flag wins",
			Es: "Ambos transportes; gana el flag",
		},
	},
	{
		Flags: []string{"http", "transport"},
		Notes: Text{
			En: "The transport is chosen on the command line only",
			Es: "El transporte solo se elige en la línea de comandos",
		},
	},
	{
		Variables: []string{"GITLAB_URL"},
		Flags:     []string{"gitlab-url"},
		Notes: Text{
			En: "A comma-separated value spells the list a repeated flag does",
			Es: "Un valor separado por comas equivale a la lista de un flag repetido",
		},
	},
	{
		Flags: []string{"allow-any-gitlab-url"},
		Notes: Text{
			En: "No variable on purpose: it lets a caller choose the host its token is sent to, so it belongs in the command line that started the process",
			Es: "Sin variable a propósito: deja que quien llama elija el host al que se envía su token, así que pertenece a la línea de comandos que arrancó el proceso",
		},
	},
	{
		Variables: []string{"GITLAB_TOKEN"},
		Notes: Text{
			En: "stdio only. In HTTP mode each request brings its own token",
			Es: "Solo stdio. En modo HTTP cada petición trae su propio token",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_SKIP_TLS_VERIFY"},
		Flags:     []string{"skip-tls-verify"},
	},
	{
		Variables: []string{"GITLAB_MCP_ALLOW_PRIVATE_INSTANCES"},
		Flags:     []string{"allow-private-instances"},
		Notes: Text{
			En: "Both transports; the flag writes the variable",
			Es: "Ambos transportes; el flag escribe la variable",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_TOOL_SURFACE"},
		Flags:     []string{"tool-surface"},
	},
	{
		Variables: []string{"GITLAB_MCP_CAPABILITY_SURFACE"},
		Flags:     []string{"capability-surface"},
	},
	{
		Variables: []string{"GITLAB_MCP_META_PARAM_SCHEMA"},
		Flags:     []string{"meta-param-schema"},
	},
	{
		Variables: []string{"GITLAB_MCP_TIER"},
		Flags:     []string{"tier"},
		Notes: Text{
			En: "Neither set, the tier is detected per credential",
			Es: "Sin ninguno de los dos, el tier se detecta por credencial",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_READ_ONLY"},
		Flags:     []string{"read-only"},
	},
	{
		Variables: []string{"GITLAB_MCP_SAFE_MODE"},
		Flags:     []string{"safe-mode"},
	},
	{
		Variables: []string{"GITLAB_MCP_EMBEDDED_RESOURCES"},
		Flags:     []string{"embedded-resources"},
	},
	{
		Variables: []string{"GITLAB_MCP_EXCLUDE_TOOLS"},
		Flags:     []string{"exclude-tools"},
	},
	{
		Variables: []string{"GITLAB_MCP_IGNORE_SCOPES"},
		Flags:     []string{"ignore-scopes"},
	},
	{
		Variables: []string{"GITLAB_MCP_DESCRIPTION_SUBSTITUTIONS"},
		Flags:     []string{"description-substitutions"},
		Notes: Text{
			En: "Both transports; the flag writes the variable",
			Es: "Ambos transportes; el flag escribe la variable",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_LANGUAGE"},
		Flags:     []string{"language"},
		Notes: Text{
			En: "Both transports; the flag writes the variable. Per process: every credential of an HTTP deployment is asked in the same language",
			Es: "Ambos transportes; el flag escribe la variable. Por proceso: a todas las credenciales de un despliegue HTTP se les pregunta en el mismo idioma",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_YOLO_MODE"},
		Flags:     []string{"yolo-mode"},
		Notes: Text{
			En: "Both transports; the flag writes the variable",
			Es: "Ambos transportes; el flag escribe la variable",
		},
	},
	{
		Variables: []string{"AUTOPILOT"},
		Notes: Text{
			En: "Both transports; loses to a non-empty `GITLAB_MCP_YOLO_MODE`",
			Es: "Ambos transportes; pierde frente a una `GITLAB_MCP_YOLO_MODE` no vacía",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_UPLOAD_MAX_FILE_SIZE"},
		Flags:     []string{"upload-max-file-size"},
		Notes: Text{
			En: "Both transports; the flag writes the variable",
			Es: "Ambos transportes; el flag escribe la variable",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_ACTION_TIMEOUT"},
		Flags:     []string{"action-timeout"},
		Notes: Text{
			En: "Both transports; stdio reads the variable only",
			Es: "Ambos transportes; stdio solo lee la variable",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_ALLOWED_UPLOAD_DIRS", "GITLAB_MCP_ALLOWED_DOWNLOAD_DIRS", "GITLAB_MCP_ALLOWED_IMPORT_DIRS"},
		Notes: Text{
			En: "stdio only: HTTP mode refuses every local path whatever they say",
			Es: "Solo stdio: el modo HTTP rechaza toda ruta local digan lo que digan",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_STDIO_MAX_LINE_BYTES"},
		Notes: Text{
			En: "stdio only. The HTTP counterpart is `--max-request-body-bytes`, which has no variable",
			Es: "Solo stdio. Su equivalente HTTP es `--max-request-body-bytes`, que no tiene variable",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_MAX_LISTEN_STREAMS"},
		Flags:     []string{"max-listen-streams"},
		Notes: Text{
			En: "Both transports; the flag writes the variable",
			Es: "Ambos transportes; el flag escribe la variable",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_LOG_LEVEL"},
		Flags:     []string{"log-level"},
		Notes: Text{
			En: "Both transports; the flag writes the variable",
			Es: "Ambos transportes; el flag escribe la variable",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_PPROF_ADDR"},
		Flags:     []string{"pprof-addr"},
		Notes: Text{
			En: "Both transports; the flag writes the variable",
			Es: "Ambos transportes; el flag escribe la variable",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_MAX_HTTP_CLIENTS"},
		Flags:     []string{"max-http-clients"},
	},
	{
		Variables: []string{"GITLAB_MCP_SESSION_TIMEOUT"},
		Flags:     []string{"session-timeout"},
	},
	{
		Variables: []string{"GITLAB_MCP_POOL_IDLE_TIMEOUT"},
		Flags:     []string{"pool-idle-timeout"},
	},
	{
		Variables: []string{"GITLAB_MCP_SESSION_REVALIDATE_INTERVAL"},
		Flags:     []string{"revalidate-interval"},
		Notes: Text{
			En: "The one pair whose names differ. Both transports; stdio reads the variable only",
			Es: "La única pareja cuyos nombres difieren. Ambos transportes; stdio solo lee la variable",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_DRAIN_DELAY"},
		Flags:     []string{"drain-delay"},
	},
	{
		Variables: []string{"GITLAB_MCP_AUTH_MODE"},
		Flags:     []string{"auth-mode"},
	},
	{
		Variables: []string{"GITLAB_MCP_PUBLIC_URL"},
		Flags:     []string{"public-url"},
	},
	{
		Variables: []string{"GITLAB_MCP_TRUSTED_ORIGINS"},
		Flags:     []string{"trusted-origins"},
	},
	{
		Variables: []string{"GITLAB_MCP_OAUTH_CACHE_TTL"},
		Flags:     []string{"oauth-cache-ttl"},
	},
	{
		Variables: []string{"GITLAB_MCP_OAUTH_CLIENT_UID"},
		Flags:     []string{"oauth-client-uid"},
	},
	{
		Flags: []string{"resource-documentation", "resource-policy-uri", "resource-tos-uri"},
		Notes: Text{
			En: "The RFC 9728 metadata links; flags only",
			Es: "Los enlaces de los metadatos RFC 9728; solo flags",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_RATE_LIMIT_RPS"},
		Flags:     []string{"rate-limit-rps"},
		Notes: Text{
			En: "Defaults differ: `10` in HTTP mode, `0` on stdio, which ignores the flag",
			Es: "Los valores predeterminados difieren: `10` en modo HTTP, `0` en stdio, que ignora el flag",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_RATE_LIMIT_BURST"},
		Flags:     []string{"rate-limit-burst"},
	},
	{
		Variables: []string{"GITLAB_MCP_AUTH_FAILURE_LIMIT"},
		Flags:     []string{"auth-failure-limit"},
	},
	{
		Variables: []string{"GITLAB_MCP_AUTH_FAILURE_WINDOW"},
		Flags:     []string{"auth-failure-window"},
	},
	{
		Variables: []string{"GITLAB_MCP_AUTH_DISTINCT_TOKEN_LIMIT"},
		Flags:     []string{"auth-distinct-token-limit"},
	},
	{
		Variables: []string{"GITLAB_MCP_AUTH_DISTINCT_TOKEN_WINDOW"},
		Flags:     []string{"auth-distinct-token-window"},
	},
	{
		Variables: []string{"GITLAB_MCP_DISCOVERY_RATE_LIMIT_RPS"},
		Flags:     []string{"discovery-rate-limit-rps"},
		Notes: Text{
			En: "HTTP only: a stdio server publishes no discovery document",
			Es: "Solo HTTP: un servidor stdio no publica ningún documento de descubrimiento",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_DISCOVERY_RATE_LIMIT_BURST"},
		Flags:     []string{"discovery-rate-limit-burst"},
	},
	{
		Flags: []string{"trusted-proxies", "trusted-proxy-header"},
		Notes: Text{
			En: "Flags only, and each requires the other",
			Es: "Solo flags, y cada uno exige el otro",
		},
	},
	{
		Flags: []string{"http-addr", "http-socket-mode", "tls-cert", "tls-key"},
		Notes: Text{
			En: "The listener; flags only",
			Es: "El listener; solo flags",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_ALLOW_PLAINTEXT_HTTP"},
		Flags:     []string{"allow-plaintext-http"},
		Notes: Text{
			En: "The one listener setting with a variable, for a container that keeps the image's command",
			Es: "El único ajuste del listener con variable, para un contenedor que conserva el comando de la imagen",
		},
	},
	{
		Flags: []string{"stateless", "json-response", "max-request-body-bytes", "http-idle-timeout"},
		Notes: Text{
			En: "The streamable HTTP transport; flags only",
			Es: "El transporte HTTP streamable; solo flags",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_TELEMETRY"},
		Flags:     []string{"telemetry"},
		Notes: Text{
			En: "Both transports",
			Es: "Ambos transportes",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_TELEMETRY_IDENTITY"},
		Flags:     []string{"telemetry-identity"},
		Notes: Text{
			En: "Both transports",
			Es: "Ambos transportes",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_TELEMETRY_IDENTITY_KEY"},
		Notes: Text{
			En: "Environment only, on purpose: process arguments are readable through `/proc`",
			Es: "Solo en el entorno, a propósito: los argumentos de un proceso se pueden leer a través de `/proc`",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_TELEMETRY_IDENTITY_ROTATION"},
		Flags:     []string{"telemetry-identity-rotation"},
		Notes: Text{
			En: "Both transports",
			Es: "Ambos transportes",
		},
	},
	{
		Variables: []string{"GITLAB_MCP_TELEMETRY_TOOL_NAME"},
		Flags:     []string{"telemetry-tool-name"},
		Notes: Text{
			En: "Both transports",
			Es: "Ambos transportes",
		},
	},
}
