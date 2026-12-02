# Lolo 8.0

![A green-screen terminal overlooking the water and a glowing radio tower in Åland.](docs/lolo-banner.webp)

Lolo is an AI bot for IRC that you can run yourself. If someone posted a link yesterday and you can’t remember who, ask Lolo. It can find the link in your channel’s history, read the page and answer questions about it.

**Before you install.** I built Lolo to work with Botbin, my file-sharing site. Even for plain IRC chat, Lolo 8.0.0 needs your own OpenAI API key and a Botbin upload token approved by a Botbin admin. Lolo uses that token to share pastes, files and images.

I also built a private publishing API on Botbin for interactive pages and revisions, playable Scrimshaw scores and browser games. If you want any of those, ask me for a publisher key for your Botbin account and tell me which features you want. Use it as `BOTBIN_PAGE_KEY` alongside the upload token from that same account. You can leave it blank for chat and ordinary uploads. [Botbin’s Lolo setup](https://botbin.net/how-to-use#lolo-publishing)

[Run your own](#run-your-own) · [Operator guide](docs/operator-guide.md)

## Try it in a channel

- `Lolo, what did Mira say about backups last week?`
- `Lolo, remind me to ask about the setlist next time I join.`
- `Lolo, where in your code do you set the chat history limit?`

## What Lolo can do

What you can ask for depends on which services are connected and what your IRC role allows.

### Around the channel

- [**Chat**](docs/operator-guide.md#conversation-and-memory). Ask what you missed, count mentions of a topic or have Lolo answer someone else’s question. It remembers your reply preferences. It can check the roster, topic, WHOIS, bot owner or time in another city.
- [**Reminders and notes**](docs/operator-guide.md#reminders). Remind yourself or a friend at a set time, on a schedule or on their next join. Move or cancel a reminder, keep personal notes or share bookmarks the channel can look up later.
- [**News**](docs/operator-guide.md#news-feeds-and-ranked-lists). Read RSS, Atom or Hacker News and search past stories. Admins can follow topics or public accounts on X and Bluesky. In Rizon’s `#robots`, Lolo can follow stylometer’s market reports with one line of ticker names, percentage moves and counts.

### Looking things up

- [**Web research**](docs/operator-guide.md#youtube-and-web-research). Look up a question, split the research between agents, read a page or its data, or grab a screenshot or PDF. Ask for sources afterwards.
- [**YouTube**](docs/operator-guide.md#youtube-and-web-research). Find videos, channels, playlists or streams. Read comments and replies, or find the timestamp for a quote in the captions. Shared subtitle files work too.
- [**Files and numbers**](docs/operator-guide.md#images-documents-and-python). Ask about a PDF, diagram, Office document or dataset. Lolo can run Python in a sandbox to combine files, check the math, make a chart or export the result.
- [**Lolo itself**](docs/operator-guide.md#source-code-and-request-history). Ask what a reply cost, which model, agents or tools worked on it, or where a feature lives in the code. Lolo can link to the exact lines. You can also file bugs and feature requests from IRC.

### Making things

- **Images and music.** Draw or edit an image, animate a GIF or make an SVG. Compose a playable Scrimshaw score or make a Suno song from a prompt, audio or MIDI, with or without vocals. [Images](docs/operator-guide.md#images-documents-and-python) · [Music](docs/operator-guide.md#music-and-scores)
- **Pastes, pages and games.** Share code as a paste, request a page, check approval or revise it at the same URL. The owner can also build a 2D browser game and track its progress. [Pages](docs/operator-guide.md#interactive-pages-and-revisions) · [Games](docs/operator-guide.md#owner-browser-game-pilot)

### Running a channel

Admins manage channels and ignored users, review page requests, close feedback reports and clear spam or reply-loop pauses. The owner chooses admins, sets tool permissions and controls access to models. [Tool permissions](docs/operator-guide.md#tool-permissions-by-feature)

After a disconnect, Lolo reconnects, reclaims its nick and rejoins its channels. It supports TLS, SASL and ZNC. Check uptime, lag and delivery in IRC, or follow requests, costs and game builds in the dashboard. The verified owner can run diagnostics, ping hosts and run Bash or installed jobs as the gateway’s Unix user. [Owner commands](docs/operator-guide.md#owner-host-commands)

## Run your own

Choose your IRC channel and put your keys in the worker’s private settings.

| Setting | Where to get it |
| --- | --- |
| `OPENAI_API_KEY` (required) | [Create an OpenAI API key](https://platform.openai.com/api-keys). |
| `BOTBIN_TOKEN` (required) | Sign in and request an upload token with the `paste:write` permission. [Botbin dashboard](https://botbin.net/dashboard) |
| `YOUTUBE_API_KEY` (optional) | For YouTube search, video details and comments, enable the YouTube Data API v3 and create a Google API key. [Google setup guide](https://developers.google.com/youtube/data/getting-started) |

Prebuilt packages are available for **Arch Linux, Debian and Ubuntu**. [Download Lolo 8.0.0](https://github.com/mathisen99/Lolo/releases/tag/v8.0.0) · [Install and run it](docs/linux-packages.md) · [Other optional integrations](docs/operator-guide.md#keys-and-logins-for-optional-features)

To build from source on Linux, you’ll need Go 1.27.4 or newer. [Source quick start](docs/operator-guide.md#quick-start)

**Channel history.** Lolo keeps up to 90 days of public channel chat on the host. Private messages stay out of the archive. When you ask a question, Lolo can send relevant chat to OpenAI to answer it. [How channel history works](docs/operator-guide.md#conversation-and-memory)

[MIT license](LICENSE)

<details>
<summary>For contributors · repository layout and source snapshot</summary>

### Repository layout

Paths beginning with `cmd/` or `internal/` are relative to `services/irc-gateway/`.

| Directory | Responsibility |
| --- | --- |
| `services/ai-worker/internal/features/` | AI capabilities, including source inspection, media and web reads. |
| `contracts/v1/` and `contracts/toolspec/` | Process interfaces and permission-scoped tool definitions. |
| `cmd/lolo-gateway` and `cmd/lolo-dashboard` | Separate process entry points and configuration. |
| `internal/irc` | TLS session, registration, keepalive, channel requests, membership and reconnects. |
| `internal/addressing` | IRC case mapping, exact masks and channel validation. |
| `internal/numerics` | All numeric replies from 000 to 999, with known aliases and Libera’s Solanum definitions. [Catalog sources](services/irc-gateway/internal/numerics/README.md) |
| `internal/irc/tool_*.go` and `internal/actions` | Model-selected gateway tools, role checks and authorized IRC actions. |
| `internal/market` and `internal/irc/market.go` | Stylometer bulletin parsing, decimal comparisons and delivery in Rizon `#robots`. |
| `internal/newsindex` and worker `internal/features/newsembed` | Budgeted public feed indexing, scoped retrieval and provider embeddings. |
| `internal/state` | SQLite schema, access transactions, journal and retention. |
| `internal/control` | Private Unix socket for time-limited channel traces. |
| `internal/dashboard` | Read-only HTTP API, event stream, dark viewer and [ImageGen artwork](services/irc-gateway/internal/dashboard/ARTWORK.md). |
| `internal/workerclient`, `internal/conversation` and shared `contracts/ircformat` | Private worker transport, speaker-labelled context and IRC-native answer rendering. |

### Building release packages

From a clean checkout, run `python3 deploy/packages/build.py /tmp/lolo-packages` with Go and nFPM 2.49.0 on your PATH. This builds the four executables, both Debian architectures, the Arch package and `SHA256SUMS`. Test the package-manager installs before publishing the artifacts on the matching GitHub release.

### Updating the public source snapshot

1. Review the complete file for secrets and private information. Add or update its SHA-256 and repository-relative path in the [public manifest](services/ai-worker/internal/features/selfsource/public.sha256), keeping paths sorted.
2. Run `go generate ./services/ai-worker/internal/features/selfsource` from the repository root.
3. Run `go test ./services/ai-worker/internal/features/selfsource` to check the embedded bytes against the manifest and checkout. Include the manifest and regenerated snapshot together.

[Gateway–worker contract](contracts/v1/README.md) · [Project instructions](AGENTS.md) · [Source repository](https://github.com/mathisen99/Lolo)

</details>
