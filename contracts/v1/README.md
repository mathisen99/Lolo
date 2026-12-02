# Gateway–worker contract v1

Both processes serve HTTP/JSON over private Unix sockets. The gateway holds the verified IRC identity, current audience, deadline, authorization rules and delivery state.

| Endpoint | Request | Response |
| --- | --- | --- |
| Worker `POST /v1/requests` | Request ID, current bot nick, channel, asker, network, local time, bounded conversation history, IRC byte limit and granted operations | Matching ID, answer, short summary, usage, optional confirmed paste URL or failure category |
| Worker `POST /v1/pastes` (older gateway versions) | Request ID and original answer | Matching ID and validated Botbin viewer URL |
| Worker `POST /v1/progress` | Pending request ID, public question, queue state and tool names | Matching ID, generated status line and usage |
| Worker `GET /health` | Empty | HTTP 204 |
| Gateway `POST /v1/tools` | Active request ID, model call ID, round, function, operation and phase | Status for this request and actor |

The optional `mentioned_members` array gives the router the display nicks of eligible channel peers named in the current message. The gateway verifies a selected recipient again before delivery.

The gateway includes `tool_access` even when the role has no grants. An empty array grants a function without suboperations. A missing function is denied. The worker supports the original boolean-only advertisement during rolling upgrades. The gateway always constructs its own policy from SQLite and live membership.

A worker sends `authorize` before each provider operation and `finish` with its outcome and sanitized source metadata. A browser redirect is reauthorized. Rendering is a separate model choice. Gateway functions use the execute phase and return the result of a live read or authorized state change. Function results carry call IDs into the following model round. Stateless continuations include encrypted reasoning items. Usage totals include searches, attachment inspection and image operations. The gateway reserves normal users’ image quota during authorization. A successful image finish carries the Botbin raw-file receipt, which the gateway uses for IRC delivery.

The worker and gateway share the IRC formatter. The gateway supplies the payload limit, verifies overflow paste eligibility and tracks confirmed publication for the question. The model receives feedback when a draft cannot fit and chooses how to proceed. Requested and overflow pastes share an uploader keyed by request ID. It retains the result for the four-minute request window, including ambiguous upload failures.

The default worker socket is `$XDG_RUNTIME_DIR/lolo-ai/worker.sock` and the gateway socket is `$XDG_RUNTIME_DIR/lolo-gateway/tools.sock`. Set `LOLO_WORKER_SOCKET` or `LOLO_TOOL_SOCKET` in both services to override either path. Each module builds independently with `GOWORK=off`.

The gateway sets `browser_pages` when it supports full browser publishing. New workers acknowledge with `browser_page` during page authorization. An authorized call receives the `browser` tier. Earlier workers receive `extended` for privileged calls. Unapproved normal requests cannot authorize publication. A separately approved build carries `approved_page_brief` in its facts, and the gateway binds the one-time capability to that build and its original requester.

When the gateway sets `batch_report_close`, the close operation of `manage_reports` accepts comma-separated IDs in the existing `id` string. A successful close returns the selected `ids` and a single-ID receipt also includes `id`. Without the flag the worker advertises one ID per call.

The optional `host_actions` flag enables the owner Bash actions for offline diagnostics, host ping and installed jobs. Without it the worker retains the original command-only diagnostic interface. Reminders are a gateway function advertised through `tool_access`.

The gateway advertises notes, transcripts, file operations, revision requests and page editing through their named grants. File handles and page drafts belong to one worker request. A revision authorization carries the original viewer URL in the call detail so the gateway can check the publication's network, channel and any single-use approval. A successful commit reports that same URL. Publication, a gateway socket write and an echo from the connected IRC peer are separate observations.

## Background game jobs

The optional worker route `POST /v1/game-jobs` accepts a `GameJob` on the
existing private Unix socket. It streams `GameUpdate` objects as NDJSON for
up to the game deadline (currently 40 minutes). The gateway owns admission, task numbers, and IRC delivery.
The worker owns the build, browser checks, audio providers, and publication.
Game work uses a separate execution slot from chat. A game job optionally carries up to four PNG, JPEG or GIF image byte strings (2 MiB total). The gateway persists them with the queued job and deletes them at completion. The bot uses the private /v1/tools/game path only when submitting artwork. Text-only jobs keep their original wire format.

`POST /v1/game-receipts` looks up a stable job ID after a lost publication
response. A receipt contains a confirmed Botbin viewer URL and expiry, or
reports that Botbin has no publication for that ID. Workers that lack the
game configuration keep the existing chat endpoints available.

A gateway advertising channel_context supports archive lookup during model routing, full channel messages and exact message-ID lookups. The worker can reuse returned message content and observed public resource URLs for this request. Publication acknowledgments and citation evidence remain independent.

## Feed watches

A gateway advertises `read_feed` and `manage_feed_watches` through the existing
tool grants. The worker serves two optional private endpoints. `POST /v1/feeds/fetch`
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
