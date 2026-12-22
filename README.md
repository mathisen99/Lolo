# Lolo 8.3

[![CI](https://github.com/mathisen99/Lolo/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/mathisen99/Lolo/actions/workflows/ci.yml)

![A green-screen terminal overlooking the water and a glowing radio tower in Åland.](docs/lolo-banner.webp)

Lolo is an AI bot for IRC that you can run yourself. If someone posted a link yesterday and you can’t remember who, ask Lolo. It can find the link in your channel’s history, read the page and answer questions about it. You can keep asking follow-up questions. If Lolo skips a public mention during a flood or rapid reply loop, you can ask why. [Automatic reply protection](docs/operator-guide.md#automatic-reply-protection)

**Before you install.** I built Lolo to work with Botbin, my file-sharing site. Even for plain IRC chat, Lolo 8.3.0 needs your own OpenAI API key and a Botbin upload token approved by a Botbin admin. Lolo uses that token to share pastes, files and images.

I also built a private publishing API on Botbin for interactive pages and revisions, playable Scrimshaw scores and browser games. If you want any of those, ask me for a publisher key for your Botbin account and tell me which features you want. Use it as `BOTBIN_PAGE_KEY` alongside the upload token from that same account. You can leave it blank for chat and ordinary uploads. [Botbin’s Lolo setup](https://botbin.net/how-to-use#lolo-publishing)

[Run your own](#run-your-own) · [API keys](#api-keys-and-worker-settings) · [IRC and storage settings](#gateway-dashboard-and-socket-settings) · [Feature permissions](#features-and-default-permissions) · [Operator guide](docs/operator-guide.md)

## Try it in a channel

- `Lolo, what did Mira say about backups last week?`
- `Lolo, remind me to ask about the setlist next time I join.`
- `Lolo, where in your code do you set the chat history limit?`
- `Lolo, put $100 of play money on Bitcoin going up in the next minute.`

## What Lolo can do

What you can ask for depends on which services are connected and what your IRC role allows.

### Around the channel

- [**Chat**](docs/operator-guide.md#conversation-and-memory). Ask what you missed, count mentions of a topic or have Lolo answer someone else’s question. After you tag Lolo, it waits 1.5 seconds for a correction or pasted lines from you in the same channel. It remembers your reply preferences. It can check the roster, topic, WHOIS, bot owner or time in another city. The owner can grant admin rights for a single channel, where that admin can set standing reply rules. [Channel rules](docs/operator-guide.md#channel-rules)
- [**Reminders and notes**](docs/operator-guide.md#reminders). Remind yourself or a friend at a set time, on a schedule or on their next join. Move or cancel a reminder, keep personal notes or share bookmarks the channel can look up later.
- [**News**](docs/operator-guide.md#news-feeds-and-ranked-lists). Read RSS, Atom or Hacker News and search past stories. Find a feed alert and its link in the channel where Lolo posted it. Admins can follow topics or public accounts on X and Bluesky and check when a watch last succeeded or will retry.
- **Market prices and paper trading.** Ask for a quote, go long or short with a stop loss, or play a one-minute crypto round. Your first game action opens a persistent $10,000 account for that channel. Weekly standings rank gains and all-time standings rank total wealth. [Rules and playable assets](docs/operator-guide.md#paper-trading-and-market-prices)

### Looking things up

- [**Web research**](docs/operator-guide.md#youtube-and-web-research). Look up a question, split the research between agents, read a page or its data, or grab a screenshot or PDF. Ask for sources afterwards.
- [**YouTube**](docs/operator-guide.md#youtube-and-web-research). Find videos, channels, playlists or streams. Read comments and replies, or find the timestamp for a quote in the captions. Shared subtitle files work too.
- [**Files and numbers**](docs/operator-guide.md#images-documents-and-python). Ask about a PDF, diagram, Office document or dataset. Lolo can run Python in a sandbox to combine files, check the math, make a chart or export the result.
- [**Lolo itself**](docs/operator-guide.md#source-code-and-request-history). Ask what a reply cost, which model, agents or tools worked on it, or where a feature lives in the code. Lolo can link to the exact lines. You can also file bugs and feature requests from IRC.

### Making things

- **Images and music.** Draw or edit an image, animate a GIF or make an SVG. Play a shared Scrimshaw score, compose a new one, or make a Suno song from a prompt, audio or MIDI, with or without vocals. [Images](docs/operator-guide.md#images-documents-and-python) · [Music](docs/operator-guide.md#music-and-scores)
- **Pastes, pages and games.** Share code as a paste, reuse its link in follow-ups, request a page, check approval or revise it at the same URL. The owner can ask Codex to build a simple browser game in one go, choose a preferred framework and track the build. [Pages](docs/operator-guide.md#interactive-pages-and-revisions) · [Games](docs/operator-guide.md#owner-browser-game-pilot)

### Running a channel

Channel admins manage reply rules, shared notes, pages and feed watches in their rooms. Network admins can also manage channel membership and ignored users, close reports and clear reply-loop pauses. The owner can grant either role, set tool permissions and act for a named user on notes, reminders, preferences and paper trades. [Tool permissions](docs/operator-guide.md#tool-permissions-by-feature)

After a disconnect, Lolo reconnects, reclaims its nick and rejoins its channels. It supports TLS, SASL and ZNC. Check uptime, lag and delivery in IRC, or follow requests, costs and game builds in the dashboard. For a longer request, Lolo can post a progress update after 45 seconds. The verified owner can run diagnostics, ping hosts and run Bash or installed jobs as the gateway’s Unix user. Lolo verifies Botbin links returned by shell uploads before sharing them. [Owner commands](docs/operator-guide.md#owner-host-commands)

## Run your own

Prebuilt packages are available for **Arch Linux, Debian and Ubuntu**. [Download Lolo 8.3.0](https://github.com/mathisen99/Lolo/releases/tag/v8.3.0) · [Install and run it](docs/linux-packages.md) · [Other optional integrations](docs/operator-guide.md#keys-and-logins-for-optional-features)

To build from source on Linux, use Go 1.27.4 or newer. On first startup, provide a channel you operate in `IRC_INITIAL_CHANNEL` or restrict the gateway to one room with `IRC_ONLY_CHANNEL`. The worker requires `OPENAI_API_KEY` and `BOTBIN_TOKEN`. [Source quick start](docs/operator-guide.md#quick-start)

**Channel history.** Lolo keeps up to 90 days of public channel chat on the host. Private messages stay out of the archive. When you ask a question, Lolo can send relevant chat to OpenAI to answer it. [How channel history works](docs/operator-guide.md#conversation-and-memory)

## API keys and worker settings

**The worker requires only `OPENAI_API_KEY` and `BOTBIN_TOKEN` to start.** The gateway and dashboard can start independently of the worker and its credentials. Blank keys in the example are placeholders. [Worker environment example](services/ai-worker/.env.example) · [Worker startup](services/ai-worker/cmd/lolo-worker/main.go)

| Worker setting | Purpose and behavior |
| --- | --- |
| `OPENAI_API_KEY` | OpenAI API authentication for Responses (including routing, research and web search), attachment analysis, image generation, feed classification and news embeddings. Use a project key with access to the requested models and APIs. [OpenAI API keys](https://platform.openai.com/api-keys) |
| `BOTBIN_TOKEN` | Botbin bearer token. The built-in uploader sends pastes, generated files, browser captures and images with 24-hour retention. Also used with the publisher key below. Sign in to Botbin, request an upload token with `paste:write` and wait for admin approval. [Botbin dashboard](https://botbin.net/dashboard) |
| `BOTBIN_PAGE_KEY` | Ask the Botbin administrator to enable the publishing features you want and issue a key for the same account as your upload token. The client expects 64 bytes and sends it as `X-Lolo-Publisher` alongside the bearer token. Needed for interactive pages and revisions, Scrimshaw players, game previews, publishing and game receipts. Ordinary file uploads use the bearer token alone. [Botbin publisher setup](https://botbin.net/how-to-use#lolo-publishing) · [Publisher client](services/ai-worker/internal/features/botbin/page.go) |
| `BROWSERBASE_API_KEY` | Browserbase API key for static fetches, JavaScript rendering, persistent tabs, screenshots, PDFs, revision previews and browser-assisted YouTube captions. Direct HTTP metadata, raw byte windows and OpenAI web search work without it. [Browserbase dashboard settings](https://www.browserbase.com/settings) |
| `YOUTUBE_API_KEY` | Google API key with access to YouTube Data API v3. Enables the three YouTube search, lookup and comment tools. Enable the API in the key’s Google Cloud project. The worker omits these tools when the key is empty. [Google setup](https://developers.google.com/youtube/data/guides/authentication) |
| `ELEVENLABS_API_KEY` | Optional key for sound effects during browser-game builds. Allow access to sound generation. Missing or failed effects fall back to local synthesis. [ElevenLabs key settings](https://elevenlabs.io/docs/api-reference/authentication) |
| `OPENAI_MODEL` | Worker fallback for requests received without a gateway model profile. Defaults to `gpt-6.2-sol` with medium reasoning. Current gateways use the saved network default. The owner can enable Astra 6.3 or grant access for individual questions. [Model selection](docs/operator-guide.md#model-selection-and-research-agents) |
| `OPENAI_IMAGE_MODEL` | Default image model for automatic selection, initially `gpt-image-2.6-flare`. The image tool can explicitly select Flare or Sunburst. |
| `LOLO_PYTHON_VENV` | Absolute path to a prepared Python venv for sandboxed calculation and file generation. Manual workers need this set for those operations. Source-checkout units use `~/Projects/Lolo/.venv`. Packaged units use `~/.local/share/lolo/venv`. |
| `LOLO_GAME_CODEX`, `LOLO_GAME_CHROME`, `LOLO_GAME_NODE` | Absolute executable paths for the optional game worker. It needs a local Codex ChatGPT login, a headless browser, Node.js and the two Botbin credentials. Enable the game tools on the gateway too. Bundling npm dependencies requires build-time HTTPS access to esm.sh. |

The pinned OpenAI Go client also honors SDK-level organization and project settings (`OPENAI_ORG_ID`, `OPENAI_PROJECT_ID`) and `OPENAI_CUSTOM_HEADERS`. Lolo sets the provider base URL to `https://api.openai.com/v1/` in code. [Worker client construction](services/ai-worker/internal/openai/generate.go)

**Suno uses a browser sign-in.** As the OS user who runs the worker, run `lolo-suno` after a package install or `./bin/lolo-suno` from a source build and approve the connection. The helper uses a loopback callback and saves a renewable grant under `$XDG_CONFIG_HOME/lolo/suno/account.json` (normally `~/.config/lolo/suno/account.json`). Workers sharing that config can pick up the account on the next request. The [optional downloader](docs/linux-packages.md#optional-tools) ships as Rust source and needs FFmpeg for MP3s and game soundtracks. With the Botbin CLI installed, Lolo automatically uploads finished takes as MP3s. If a cover fails to load or encode, Lolo can still upload the audio. If hosting fails, Lolo shares the Suno link. [Source build](docs/operator-guide.md#1-build-the-programs) · [Suno account](services/ai-worker/internal/features/suno/account.go) · [MP3 hosting adapter](services/ai-worker/internal/features/suno/hosting.go)

**Public feeds** use RSS/Atom, the Hacker News API, FxTwitter for X accounts, and Bluesky’s public AppView. They require no separate provider keys. Account-watch polling and term matching run without a paid model call. News classification and semantic archive search use OpenAI under the gateway’s budgets. [Feed and account watches](docs/operator-guide.md#news-feeds-and-ranked-lists)

## Gateway, dashboard and socket settings

| Setting | Default and scope |
| --- | --- |
| `IRC_TLS_ADDRESS`, `IRC_NICK` | Gateway upstream `host:port` and preferred nick. Defaults are `irc.libera.chat:6697` and `Lolo`. The upstream hostname identifies the network in SQLite even when using a bouncer. |
| `IRC_SASL_USERNAME`, `IRC_SASL_PASSWORD` | Both unset for guest registration, or both set for required SASL PLAIN over TLS. An authentication refusal ends that gateway run. |
| `IRC_BOUNCER_ADDRESS`, `IRC_BOUNCER_USERNAME`, `IRC_BOUNCER_PASSWORD` | Optional ZNC TLS listener `host:port`, `user/network` and password. Set all three together. Configure upstream SASL in ZNC and unset the local SASL credentials for this mode. |
| `IRC_BOUNCER_CERT_SHA256` | Optional verified SHA-256 leaf-certificate fingerprint for the ZNC listener, in hex with optional colons. Without a pin, normal TLS certificate verification applies. |
| `IRC_INITIAL_CHANNEL` | First channel for a new network. Set this or `IRC_ONLY_CHANNEL` on first launch. Later starts restore the network’s saved membership. |
| `IRC_ONLY_CHANNEL` | Restricts the gateway to one allowed channel. Takes precedence over `IRC_INITIAL_CHANNEL` and supplies the channel for first launch. |
| `IRC_OWNER_ACCOUNT` | Expected owner’s IRC services account, defaulting to the claimed nick. The full stored identity must also match. See the [security review](docs/security.md). |
| `LOLO_PUBLIC_REQUESTS_DAILY` | Non-owner channel requests per network per UTC day. Defaults to 300. Set to 0 for no daily ceiling. |
| `IRC_PRIVATE_OWNER_CLAIM` | Defaults to false. True permits one-time private `VERIFY <code>` on an authenticated connection under the configured bot nick. |
| `LOLO_PUBLIC_TRADING_NETWORK` | Optional gateway setting. Set to `Libera` or `Rizon` to publish public game standings and trades for that network. Gateways using the same Botbin publisher account share a permanent scoreboard link. Its worker uses the existing page publisher credentials. |
| `LIVECOINWATCH_API_KEY` | Gateway key for crypto lookups and regular paper positions. One-minute and five-minute quick rounds use Kraken’s public USD trade history. Use one free key per independent gateway budget. Nordic stocks use delayed Nasdaq reports. Ten U.S. companies use delayed EUR trades from Tradegate BSX. Both stock feeds are keyless. [Live Coin Watch API](https://www.livecoinwatch.com/tools/api) |
| `LOLO_STOCK_SPLITS` | Optional space-separated confirmed splits for playable shares. Each entry contains ticker, effective Helsinki date, new shares, old shares, separated by commas. |
| `LOLO_STATE_DIR` | Primary gateway and dashboard state directory. Defaults to `$XDG_STATE_HOME/lolo` or `~/.local/state/lolo`. Contains `lolo.sqlite3`, gateway lock, trace control socket and a pending owner’s claim file. |
| `LOLO_RIZON_STATE_DIR` | Dashboard’s second database directory. Defaults to the primary state path with `-rizon` appended. |
| `LOLO_WORKER_SOCKET`, `LOLO_TOOL_SOCKET` | Set consistently on both processes. Defaults are `$XDG_RUNTIME_DIR/lolo-ai/worker.sock` and `$XDG_RUNTIME_DIR/lolo-gateway/tools.sock`. With no runtime directory, the base for both is `~/.local/state`. Use private parent directories and a separate pair per instance. |
| `LOLO_FEED_DAILY_INPUT`, `LOLO_FEED_DAILY_OUTPUT` | Gateway background news classification allowance per network and UTC day. Defaults to 20,000 input and 2,000 output tokens. Zero in either permits local matching only. |
| `LOLO_NEWS_EMBED_TOKENS` | Combined archive query and indexing input allowance per network and UTC day, default 16,000. Zero selects keyword-only retrieval. |
| `LOLO_GAME_JOBS` | Exactly `1` enables the owner-only game tools and background job runner. Disabled by default. |

The instance templates run one gateway and one worker per named network. The dashboard reads two explicitly labelled sources, Libera and Rizon. [Gateway environment example](services/irc-gateway/.env.example) · [Direct IRC, ZNC and Rizon setup](docs/operator-guide.md#rizon-and-libera)

## Features and default permissions

The gateway checks the identity of the person who asked. A normal member can use tools marked for members below. Channel admins can moderate their assigned rooms. Network admins can also use network-wide moderation tools. The verified owner can also use the owner tools. Ignored identities cannot start requests. An owner may change the network’s minimum role for individual tools and operations within the limits of each rule.

| Feature | Tools | Default access and scope |
| --- | --- | --- |
| Conversation and reply preferences | `history_search`, `address_reply`, `reply_preferences` | Members can search this channel, ask Lolo to answer the original speaker, and set their own reply preferences. Network admins and the owner can manage another member’s preferences. |
| Channel rules | `channel_rules` | Members can list the current room’s rules. Admins and the verified bot owner can set, replace or remove them. Saved rules apply to everyone who asks except the verified bot owner. |
| IRC lookups | `channel_state`, `irc_whois`, `owner_info`, `local_time` | Members can check the channel topic and roster, a member’s public WHOIS, Lolo’s creator and network owner, or the time in a named zone. Network-wide WHOIS starts at admin. |
| Reminders and notes | `manage_reminders`, `manage_notes` | Members can manage their reminders and channel bookmarks, and list or search their own notes across channels on the same network. Moderators can also edit shared notes. |
| Market lookups and paper trading | `market_data`, `trading_game` | Members can look up public prices and manage their own fictional positions. Each operation has its own permission. |
| Research and citations | `search_web`, `read_page`, `answer_sources`, `delegate` | Members can search, inspect public web resources, retrieve an earlier answer’s recorded sources and delegate research within their grants. Rendered reads and captures use Browserbase. |
| YouTube and transcripts | `search_youtube`, `lookup_youtube`, `read_youtube_comments`, `read_transcript` | Members can search the YouTube catalog, inspect details and comment threads, and read timestamped captions. The catalog and comment tools require a YouTube API key. |
| Documents, code and data | `read_attachment`, `work_file`, `run_python`, `create_paste` | Members can inspect shared attachments, transform request files, run offline Python and publish a file or paste. Python needs the sandbox environment. Its bounded network reads start at owner. |
| Artwork and music | `make_image`, `create_song`, `create_scrimshaw` | Members can create or edit images, generate songs through the connected Suno account, or open shared and original Scrimshaw scores in Botbin’s dedicated music player. |
| Interactive pages | `request_page_approval`, `request_page_revision`, `page_request_status`, `review_page_request`, `publish_page`, `revise_page` | Members can request a build or change and check their requests. Admins can review pending requests, publish directly, or preview and commit a revision. Approval authorizes one specific build or change. Requires the Botbin publisher. |
| Games | `create_game`, `read_game_task` | With the game worker configured, the owner can queue a small browser game and check its build or publication status in the originating channel. |
| Feeds and social accounts | `read_feed`, `search_feed_archive`, `manage_feed_watches` | Members can read a feed or search this room’s observed news. Admins can create, inspect, edit, pause, resume or remove ongoing news and social watches. |
| Lolo’s code and activity | `inspect_source`, `task_activity`, `bot_status` | Members can get the repository and version, inspect reviewed source, check recent tool activity in this channel, and look up connection and delivery status. |
| Models and spending | `model_info`, `model_settings`, `get_usage` | Members can inspect model choices, their grants and their spending. The owner can set defaults, grant or revoke model allowances, and inspect other users’ or network-wide usage. |
| Feedback | `manage_reports` | Members can file bugs and feature requests. Admins can list and close reports. |
| Channel moderation | `change_channel`, `change_user_role`, `list_ignored_users`, `reply_protection` | Admins can change channel membership, manage ordinary roles, inspect the ignore list and clear temporary pauses. The owner can also grant or remove admin status. |
| Permissions and host operations | `list_tool_permissions`, `change_tool_permission`, `owner_bash`, `publish_host_image` | The verified owner can inspect or change access rules, run host diagnostics, ping, execute installed jobs, use the host shell or publish a requested host screenshot to Botbin. |

The owner can set `tool` or `tool.operation` to `normal`, `admin`, `owner`, `off` or `default`. The tool and its operation must both allow the request. The gateway also checks room membership and any required approval. [Permission examples](docs/operator-guide.md#claim-the-owner-and-manage-users) · [Tool definitions and operation rules](contracts/toolspec)

[MIT license](LICENSE)

<details>
<summary>For contributors · repository layout and source snapshot</summary>

### Repository layout

Paths beginning with `cmd/` or `internal/` are relative to `services/irc-gateway/`.

| Directory | Responsibility |
| --- | --- |
| `services/ai-worker/internal/features/` | AI capabilities, including source inspection, media and web reads. Give each new AI feature its own package. |
| Worker `cmd/`, `internal/transport`, `internal/openai`, `internal/meter` | Worker and Suno CLI entry points, HTTP handlers, model calls and provider accounting. |
| `services/ai-worker/suno-downloader/` | Optional Rust helper for Suno MP3s and game soundtracks. |
| `services/ai-worker/python/` | Dependency inputs and lockfile for the Python sandbox. |
| `deploy/systemd/` and `deploy/packages/` | Source-checkout user units, distribution package build and packaged service units. |
| `contracts/v1/`, `contracts/unixhttp/`, `contracts/toolspec/` and `contracts/modelpolicy/` | Process interfaces, private socket transport, permission-scoped tool definitions and supported model profiles. |
| `cmd/lolo-gateway` and `cmd/lolo-dashboard` | Separate process entry points and configuration. |
| `internal/irc` | TLS session, registration, keepalive, channel requests, membership and reconnects. |
| `internal/addressing` | IRC case mapping, exact masks and channel validation. |
| `internal/numerics` | All numeric replies from 000 to 999, with known aliases and Libera’s Solanum definitions. [Catalog sources](services/irc-gateway/internal/numerics/README.md) |
| `internal/irc/tool_*.go` and `internal/actions` | Model-selected gateway tools, role checks and authorized IRC actions. |
| `internal/trading` | Public stock and crypto prices, paper positions, timed settlement, weekly gains and all-time channel standings. |
| `internal/newsindex` and worker `internal/features/newsembed` | Budgeted public feed indexing, scoped retrieval and provider embeddings. |
| `internal/state` | SQLite schema, access transactions, journal and retention. |
| `internal/billing`, `internal/feedwatch`, `internal/hostops` | Gateway accounting, feed polling and host operations. |
| `internal/control` | Private Unix socket for time-limited channel traces. |
| `internal/dashboard` | Read-only HTTP API, event stream, dark viewer and [ImageGen artwork](services/irc-gateway/internal/dashboard/ARTWORK.md). |
| `internal/workerclient`, `internal/conversation` and shared `contracts/ircformat` | Private worker transport, speaker-labelled context and IRC-native answer rendering. |

### Continuous integration

[CI](.github/workflows/ci.yml) runs on pull requests and pushes to `main`. It checks Go formatting, verifies dependencies, builds and vets each module with `GOWORK=off`, and runs the race detector. The Go tests also compare Lolo’s embedded source with the reviewed files. IRC replays use local providers and fixture credentials. The Rust downloader tests use FFmpeg on `PATH` to check cover art and audio duration with a locally generated tone.

To run the main test suites from the repository root, use the following commands. The workflow includes the environment settings for the optional IRC replays.

```sh
go test -race ./contracts/... ./services/irc-gateway/... ./services/ai-worker/...
cargo test --locked --manifest-path services/ai-worker/suno-downloader/Cargo.toml
```

### Building release packages

From a clean checkout, run `python3 deploy/packages/build.py /tmp/lolo-packages` with Go and nFPM 2.49.0 on your PATH. This builds two Debian packages, one Arch package and `SHA256SUMS`. Each package includes the four Go executables and the optional downloader source. Test the package-manager installs before publishing the artifacts on the matching GitHub release.

### Updating the public source snapshot

1. Review the complete file for secrets and private information. Add or update its SHA-256 and repository-relative path in the [public manifest](services/ai-worker/internal/features/selfsource/public.sha256), keeping paths sorted.
2. Run `go generate ./services/ai-worker/internal/features/selfsource` from the repository root.
3. Run `go test ./services/ai-worker/internal/features/selfsource` to check the embedded bytes against the manifest and checkout. Include the manifest and regenerated snapshot together.

[Gateway–worker contract](contracts/v1/README.md) · [Project instructions](AGENTS.md) · [Source repository](https://github.com/mathisen99/Lolo)

</details>
