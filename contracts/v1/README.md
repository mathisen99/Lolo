# Gateway–worker contract v1

Both processes serve HTTP/JSON over private Unix sockets. The gateway holds the verified IRC identity, current audience, deadline, authorization rules and delivery state.

## Routes

| Server and route | Input and result |
| --- | --- |
| Worker `POST /v1/model-requests` | Current routed chat. A `Request` with `model_default` carries the asker, bounded dialogue, grants and delivery budget. A `Reply` has the matching ID, answer and summary, usage, optional paste URL and source URLs, or a failure or silent decision. |
| Worker `POST /v1/requests` | Same handler and reply type. The gateway chooses this path for requests without a model default. The worker retains the legacy non-routed path. |
| Worker `POST /v1/pastes` | Compatibility upload using a request ID and original answer. Returns the ID and confirmed Botbin viewer URL. |
| Worker `POST /v1/progress` | Public question, queue, active tool or answering state, and optional presentation preferences. An active tool may carry a public subject and the domain of an authorized page read. Returns an optional status line, usage or failure for that ID. |
| Worker `GET /health` | HTTP 204 while listening. |
| Worker `POST /v1/game-jobs`, `POST /v1/game-receipts` | Optional streamed game build and publication reconciliation by job ID. |
| Worker `POST /v1/feeds/fetch`, `POST /v1/feeds/free-account` | Feed snapshot or public account timeline, respectively. Return items, validators, retry information or a bounded failure. The first path also accepts social reads from older gateways. |
| Worker `POST /v1/feeds/classify` | Batch of news candidates. Returns relevance/duplication decisions and provider usage. |
| Worker `POST /v1/news/embeddings` | Batch of archive texts. Returns vectors and measured input when available. |
| Gateway `POST /v1/tools` | Active request, call ID, phase, round and applicable function, operation and arguments. Returns status, result data, counts and optional resource or source URLs. The optional `progress_subject` is separate from execution arguments. The gateway checks it against the originating public question. Model lifecycle and scope-check receipts also use this route. |
| Gateway `POST /v1/tools/game` | Larger request envelope for an authorized `create_game` execution with attached artwork. |
| Gateway `POST /v1/meter` | Begin or finish a billing operation by request and receipt ID. Returns a JSON boolean for acceptance or authorization denial. Invalid input or a storage conflict returns an HTTP error. |

The two chat routes share two worker slots and return HTTP 429 when both are busy. The worker honors the earlier of the supplied deadline and its transport limit (six minutes, or up to twenty minutes for a routed owner request). Progress has its own slots and a ten-second worker timeout. The gateway routes current mentions to the worker with its stored per-network model default. It owns model and tool authorization even when a worker is upgraded independently. [Gateway client](../../services/irc-gateway/internal/workerclient/client.go) · [Worker handlers](../../services/ai-worker/internal/transport) · [Gateway handlers](../../services/irc-gateway/internal/irc/tool_server.go)

## Request lifecycle and compatibility

With `participation` set, the router can return a matching `silent` reply. With `channel_context` and a history grant, it can use up to two `route_recall` calls before submitting a `model_route` proposal. The gateway validates the plan, recipient, allowances and limits. `model_launch`, `model_explain` and `model_finish` track subsequent executions. A review of a previous answer uses inspection grants.

The `history_paging` flag enables paged history views. `channel_context` adds exact message-ID lookups and full returned message content. Observed `resource_urls` can be reused in the request, while `source_urls` carry citation evidence.

The optional `mentioned_members` array gives the router the display nicks of eligible channel peers named in the current message. The gateway verifies a selected recipient again before delivery.

The worker returns `failure: "provider_refusal"` for an explicit provider policy rejection, a filtered answer, or a model refusal. After the gateway has accepted the mention, it explains the refusal in IRC and records the outcome for `task_activity`. A `provider_configuration` failure gets a neutral explanation. Raw provider diagnostics stay private.

The gateway includes `tool_access` even when the role has no grants. An empty `tool_access` object grants nothing. Within the object, an empty array advertises a function without suboperations. A missing function is denied. The worker supports the original boolean-only advertisement during rolling upgrades. The gateway always constructs its own policy from SQLite and live membership.

Worker-side tool calls use `authorize` and `finish` to report the authorized operation and outcome. Provider billing uses the separate meter endpoint. An early tool input rejection can record a `preflight` status. Scope-check result phases record bounded diagnostic reasons. Only the normal execution path performs a gateway mutation. A browser redirect is reauthorized. Rendering is a separate model choice. Gateway functions use the execute phase and return the result of a live read or authorized state change. Function results carry call IDs into the following model round. Stateless continuations include encrypted reasoning items. Usage totals include searches, attachment inspection and image operations. The gateway reserves normal users’ image quota during authorization. A successful image finish carries the Botbin raw-file receipt, which the gateway uses for IRC delivery.

The worker and gateway share the IRC formatter. The gateway supplies the payload limit, verifies overflow paste eligibility and tracks confirmed publication for the question. The model receives feedback when a draft cannot fit and chooses how to proceed. Requested and overflow pastes share an uploader keyed by request ID. It retains the result, including ambiguous failures, for six minutes after the upload attempt finishes.

The default worker socket is `$XDG_RUNTIME_DIR/lolo-ai/worker.sock` and the gateway socket is `$XDG_RUNTIME_DIR/lolo-gateway/tools.sock`. Set `LOLO_WORKER_SOCKET` or `LOLO_TOOL_SOCKET` in both services to override either path. If `XDG_RUNTIME_DIR` is unset, both defaults use `~/.local/state` as the base directory. Each module builds independently with `GOWORK=off`.

The gateway sets `browser_pages` when it supports full browser publishing. New workers acknowledge with `browser_page` during page authorization. An authorized call receives the `browser` tier. Earlier workers receive `extended` for privileged calls. Unapproved normal requests cannot authorize publication. A separately approved build carries `approved_page_brief` in its facts, and the gateway binds the one-time capability to that build and its original requester.

When the gateway sets `batch_report_close`, the close operation of `manage_reports` accepts comma-separated IDs in the existing `id` string. A successful close returns the selected `ids` and a single-ID receipt also includes `id`. Without the flag the worker advertises one ID per call.

With `network_personal_notes`, the worker includes a `channel` field in `manage_notes`. For personal list and find, an empty channel searches the verified author’s notes across the gateway network. A named channel narrows that lookup. Shared notes and mutations use the request channel. Reads return `notes` in descending ID order with an optional `next_before` cursor for the next call’s `id`. Workers omit the field with older gateways. Calls without the field retain the original room scope and list result.

The optional `host_actions` flag enables the owner Bash actions for offline diagnostics, host ping and installed jobs. The separate `host_shell` flag selects the owner host shell schema. With neither flag, the worker retains the original command-only diagnostic interface. Reminders are a gateway function advertised through `tool_access`.

The optional `facts.channel_rules` map carries the standing rules applicable to the authenticated asker in the request’s network and case-folded channel. Progress requests carry the same optional map as `channel_rules`. For a verified bot owner the gateway omits both maps and sets `facts.channel_rules_exempt` on the chat request. Selecting a different reply recipient preserves the asker's scope. The `channel_rules` tool can still list the room’s saved rules and exposes only the actions in its grant. Workers accept older requests without the exemption field.

The gateway advertises notes, transcripts, file operations, revision requests and page editing through their named grants. File handles and page drafts belong to one worker request. A revision authorization carries the original viewer URL in the call detail so the gateway can check the publication's network, channel and any single-use approval. A successful commit reports that same URL. Publication, a gateway socket write and an echo from the connected IRC peer are separate observations.

## Background game jobs

The optional worker route `POST /v1/game-jobs` accepts a `GameJob` on the
existing private Unix socket. It streams `GameUpdate` objects as NDJSON for
up to the game deadline (currently 40 minutes). The gateway owns admission, task numbers, and IRC delivery.
The worker owns the build, browser checks, audio providers, and publication.
The gateway requests optional stage activity using `?activity=1`. A worker can stream up to 64 bounded activity records alongside stage changes. Game work uses a separate execution slot from chat. A game job optionally carries up to four PNG, JPEG or GIF image byte strings (2 MiB total). The gateway persists them with the queued job and deletes them at completion. The bot uses the private `/v1/tools/game` path only when submitting artwork. Text-only jobs keep their original wire format.

`POST /v1/game-receipts` looks up a stable job ID after a lost publication
response. A receipt contains a confirmed Botbin viewer URL and expiry, or
reports that Botbin has no publication for that ID. Workers that lack the
game configuration keep the existing chat endpoints available.

## Feed watches

A gateway advertises `read_feed` and `manage_feed_watches` through the existing
tool grants. The worker serves private routes for snapshots, social accounts and classification. `POST /v1/feeds/fetch`
takes a public feed URL or the Hacker News top-list identifier, a position limit,
optional HTTP validators and previously fetched ranked entries. The reply contains
publisher positions, titles, links, short summaries and updated validators, or an
unchanged result or sanitized failure. Ranked XML watch setup can supply its interactive request ID for a one-time check of publisher ordering metadata. Failed reads leave the previous snapshot intact.

Hacker News items carry an optional integer `Score` in points. For watch polls the gateway omits validators and previously fetched items so the worker reads the current ranks and scores together. A watch requires an observed score of at least 30 within its cutoff. Older workers and stored notices that omit the score cannot trigger an HN alert.

`POST /v1/feeds/classify` accepts a topic and up to six new candidates with
possible related headlines. Its ordered decisions identify relevance and
confidently repeated developments. The gateway reserves its network's background
allowance before calling this endpoint and records the worker's token receipt.
Watch IDs, delivery claims, channel checks and scheduling stay with the gateway.

Account watches also accept `x:HANDLE` and `bluesky:FULL.HANDLE` on the fetch endpoint. A successful response includes the optional `AccountSource` field with the verified stable X user ID or Bluesky DID. The gateway saves and polls that identity. A worker that cannot confirm the identity cannot establish or refresh a social watch. Existing URL and Hacker News requests keep their v1 wire form. X uses the unauthenticated FxTwitter profile and stable-ID timeline endpoints. New gateways call `POST /v1/feeds/free-account` for social accounts. An older worker without that endpoint returns an error. The gateway never retries on the legacy route. Social fetches accept older gateways’ `Known` data and read a fresh bounded timeline. The gateway evaluates social terms locally. Retry delays and bounded failure codes are shared with the existing watch scheduler.

### Feed archive retrieval

`search_feed_archive` is an additive, grant-scoped gateway tool for the originating room. Returned URLs are observed resources. Page reads supply citation evidence. The optional feed item `Published` field carries publisher time in Unix seconds. A missing field uses first observation.

`POST /v1/news/embeddings` accepts a versioned space and up to eight texts. The response carries the space, status, actual provider input tokens when known, and normalized 512-dimensional float32 little-endian vectors in input order. JSON encodes the BLOBs as base64. A missing endpoint or an invalid response leaves lexical search available. The gateway owns daily reservations and attributed receipts.

### Market data and paper trading

The gateway advertises `market_data` and `trading_game` with operation-scoped grants on the existing tool callback. Each call uses the authenticated request's network, channel and identity. The read-only market tool may also be granted to a research agent. The worker's normal mutation scope check covers joining, checking refill eligibility, placing orders, manual exits and stop changes. The first valid game interaction creates the player and persistent room bankroll in the same transaction. The tool result includes `new_player` and `starting_cash_usd`. Inspections during review cannot enroll players. Standings accept current or previous for weekly equity gains and all_time for current wealth. Positions and cash carry forward. Monday refills only a zero-cash account with no open orders and excludes the refill from weekly gains. A successful placement returns a durable order ID, pending status and its provider URL in both data.price_source and source_urls. The gateway includes the feed link in the IRC confirmation. Pending portfolio entries carry the same provider reference before their first price arrives. Stakes may be play dollars, a percentage of available cash or all. Regular positions accept optional leverage, limit and take_profit fields. Successful leveraged placements include a risk_notice for the IRC receipt. The game rules expose max_orders_per_minute and max_open_or_pending. The gateway returns game_order_rate_limit with retry_at or game_active_order_limit with max_open_or_pending when a new order exceeds a player’s channel limits. The gateway advertises trading_order_terms for the extended schema and also accepts the original field set. A current worker uses the original schema against an older gateway. Stock receipts identify venue, quote currency, data source and publication delay. Settlement calculates a play-dollar return from the same listing at entry and exit. New quick bets support 60 seconds by default or 300 seconds. Their receipt identifies Kraken and the scheduled boundaries. History exposes the boundary trade timestamps or the reason for a refund. Settlement records its public outcome against the originating request. Market observations supply verified source URLs. Workers and gateways that lack these grants continue using their existing tool set.

An opted-in gateway sends a typed, player-visible snapshot to the worker at `POST /v1/trading-board`. The worker publishes it under its Botbin account and returns the verified scoreboard URL. The `trading_game.scoreboard` inspection returns the shared link without creating a game account. Private identity and request fields stay in the gateway.

The `publish_host_image` worker tool requires a gateway grant for the main agent of a verified owner with host shell access. Authorization and completion use the existing tool phases. A successful completion supplies the Botbin viewer URL as the publication receipt. Older gateways omit the grant.

A gateway sets `channel_admin_scopes` on a verified owner's request to advertise the `scope` and `channel` fields of `change_user_role`. An empty channel selects the originating room. The worker uses the two-field schema when the flag is absent. On an upgraded gateway, a legacy admin grant defaults to the originating room and a legacy network-role change cannot clear existing channel grants.
