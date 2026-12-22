# Lolo operator guide

## Quick start

For a prebuilt Arch, Debian or Ubuntu package, follow the [Linux installation guide](linux-packages.md). The commands below build from source on Linux with Go 1.27.4 or newer. Run them from the repository root.

### 1. Build the programs

```sh
mkdir -p bin
(cd services/irc-gateway && GOWORK=off go build -o ../../bin/ ./cmd/...)
(cd services/ai-worker && GOWORK=off go build -o ../../bin/ ./cmd/...)
```

This builds the IRC gateway, AI worker, local dashboard and optional Suno login helper.

For MP3 hosting and game soundtracks, install FFmpeg in `/usr/bin` or `/bin` and build the optional downloader with a current Rust toolchain, Cargo and a C compiler.

```sh
cargo build --locked --release --manifest-path services/ai-worker/suno-downloader/Cargo.toml --target-dir bin/suno-build
install -m 755 bin/suno-build/release/suno-downloader bin/suno-downloader
```

After updating the downloader source, repeat the Cargo build and install steps above. Rebuilding the Go worker alone leaves the old downloader in place.

### 2. Start the worker

The worker needs `OPENAI_API_KEY` and `BOTBIN_TOKEN` to start, even for plain IRC chat. Create your own OpenAI API key and request a Botbin upload token with `paste:write` from your dashboard. A Botbin admin reviews the request. [OpenAI API keys](https://platform.openai.com/api-keys) · [Botbin dashboard](https://botbin.net/dashboard)

Create a private file for the worker’s settings. The following preserves an existing configuration.

```sh
install -d -m 700 ~/.config/lolo
test -e ~/.config/lolo/worker.env || install -m 600 services/ai-worker/.env.example ~/.config/lolo/worker.env
```

Fill in the two required values in that file. For a manual start, use shell-compatible assignments and quote special characters. Start the worker in its own terminal from the repository root.

```sh
(
  set -a
  . ~/.config/lolo/worker.env
  exec ./bin/lolo-worker
)
```

Add any keys for the features you want before starting the worker. [Optional keys and logins](#keys-and-logins-for-optional-features) · [Worker environment example](../services/ai-worker/.env.example)

### 3. Join your channel

In a second terminal under the same Unix account, replace `#your-channel` with a channel you operate. Lolo defaults to the nick `Lolo` on Libera.Chat over TLS. To use a registered account, export both `IRC_SASL_USERNAME` and `IRC_SASL_PASSWORD` in this terminal. [Gateway settings](../services/irc-gateway/.env.example)

```sh
IRC_INITIAL_CHANNEL='#your-channel' ./bin/lolo-gateway
```

Watch for the bot to join, then say `Lolo, who is here?` in your IRC client. If the nick is taken, mention the nick that joined. Later starts use the saved channel list. Set `IRC_ONLY_CHANNEL` for a single-channel installation.

### 4. Open the dashboard

Run `./bin/lolo-dashboard` in a third terminal to see connection status, requests and tool activity. The dashboard listens on loopback. Use `-port 8788` to choose another port. [Open the local dashboard](http://127.0.0.1:8787)

Before enabling administration, claim the owner identity for your network. The owner can run Bash as the gateway’s Unix user. [Owner setup and permissions](#claim-the-owner-and-manage-users) · [Owner host commands](#owner-host-commands)

For systemd installs from source, the user units under `deploy/systemd` assume a checkout in `~/Projects/Lolo`. Adjust the executable, working directory and Python environment paths if you install elsewhere. [User service templates](../deploy/systemd)

For prebuilt packages, the installed units use binaries in `/usr/bin` and the worker venv in `~/.local/share/lolo/venv`. [Package installation](linux-packages.md)

### Keys and logins for optional features

| To use | Set up |
| --- | --- |
| YouTube search, video and channel details, playlists and comments | Set `YOUTUBE_API_KEY` to a Google API key for the YouTube Data API v3. Public captions work without this key. [Google setup guide](https://developers.google.com/youtube/data/getting-started) |
| Browser-backed page reads, screenshots and PDFs | Set `BROWSERBASE_API_KEY` with the key from your [Browserbase settings](https://www.browserbase.com/settings). |
| Publishing and revising interactive pages, sharing playable Scrimshaw scores and publishing browser games | Ask Mathisen for the publishing features you want on your Botbin account. Set `BOTBIN_PAGE_KEY` to the key he issues and use a `BOTBIN_TOKEN` from the same account. [Botbin’s Lolo setup](https://botbin.net/how-to-use#lolo-publishing) |
| Crypto prices and paper trading | Set `LIVECOINWATCH_API_KEY` in the gateway environment for crypto lookups and regular positions. Quick bets use Kraken’s public trade history. Each independent gateway needs its own free API budget. Nordic stocks use delayed Nasdaq reports. The U.S. companies use delayed Tradegate BSX reports in EUR. [Live Coin Watch API](https://www.livecoinwatch.com/tools/api) |
| Suno songs | Run `lolo-suno` from a package install or `./bin/lolo-suno` from a source build and sign in to the Suno account you want Lolo to use. |
| Browser game builds and sound effects | Sign in to the local Codex CLI for game builds. Add `ELEVENLABS_API_KEY` if you want generated sound effects. [ElevenLabs API key setup](https://elevenlabs.io/docs/help-center/technical/how-do-i-authorize-myself-using-an-api-key) |

For a registered IRC nick, set `IRC_SASL_USERNAME` and `IRC_SASL_PASSWORD` on the gateway. A ZNC setup uses its own bouncer login. [Gateway settings](../services/irc-gateway/.env.example)

## Rizon and Libera

Lolo can attach to one ZNC network per gateway. Keep `IRC_TLS_ADDRESS` set to the original upstream address so roles, channel membership settings and history retain their database identity. Set `IRC_BOUNCER_ADDRESS`, `IRC_BOUNCER_USERNAME` (`user/network`) and `IRC_BOUNCER_PASSWORD` in the private gateway environment. Configure the IRC account and required upstream SASL in ZNC, then remove the two `IRC_SASL_*` settings from the local gateway environment. The listener uses normal TLS certificate verification by default. For a self-signed listener, set `IRC_BOUNCER_CERT_SHA256` to its certificate fingerprint verified on the server. Use a dedicated bot account with channel and query buffers set to zero to avoid replaying offline commands. ZNC keeps its IRC connections when the local gateway detaches. Lolo can answer again once the gateway and worker are online.

In the example Rizon configuration, the gateway connects over verified TLS to `irc.rizon.net:6697` as `Lolo`. Its channel policy permits only `#robots`. The two network instances run separate workers, tool sockets, SQLite databases, and owner claims. The dashboard combines both histories and live streams on the existing URL. Each row shows its network and each connection has its own status.

The Rizon user services use the `lolo-gateway@.service` and `lolo-worker@.service` templates in `deploy/systemd/`. Starting `lolo-gateway@rizon.service` also starts its worker. The worker reads the shared provider credentials in `~/.config/lolo/worker.env` and receives instance-specific socket paths. The Rizon gateway reads `~/.config/lolo/rizon.env` (mode 0600) with its own `IRC_TLS_ADDRESS`, `IRC_SASL_USERNAME`, `IRC_SASL_PASSWORD`, `IRC_ONLY_CHANNEL=#robots` and `IRC_PRIVATE_OWNER_CLAIM=true`. Its default state directory is `~/.local/state/lolo-rizon`. Set `LOLO_RIZON_STATE_DIR` on the dashboard when using a custom directory.

After Lolo identifies and joins Rizon, read `~/.local/state/lolo-rizon/owner.pass` locally. On Rizon, send `/msg Lolo VERIFY <code>` using that value. The bot privately confirms the claim and consumes the code. Ownership binds to the full sender identity observed by Rizon, including the ident and current cloak. A later cloak change can be repaired with the existing local rebind command against the Rizon instance.

## Channel AI

Run the worker with `OPENAI_API_KEY` and `BOTBIN_TOKEN` in its private environment. Set `BROWSERBASE_API_KEY` to enable browser-backed page reads. A new network starts with `gpt-6.2-sol` at medium reasoning. Current gateways send the model profile saved for that network. `OPENAI_MODEL` supplies the worker fallback when a request omits a gateway profile. The gateway and worker use `$XDG_RUNTIME_DIR/lolo-ai/worker.sock`, or `~/.local/state/lolo-ai/worker.sock` when the runtime directory is unset. Set `LOLO_WORKER_SOCKET` in both processes to override it. The gateway’s tool authorization endpoint uses `$XDG_RUNTIME_DIR/lolo-gateway/tools.sock`, with `~/.local/state/lolo-gateway/tools.sock` as its fallback. `LOLO_TOOL_SOCKET` overrides it for both processes. Both sockets and their directories are private to the Unix user.

The optional systemd [user service](../deploy/systemd/lolo-worker.service) reads `~/.config/lolo/worker.env` (mode 0600). `systemctl --user restart lolo-worker` updates the worker independently. To run it manually with exported credentials, use `./bin/lolo-worker`. [Worker settings](../services/ai-worker/.env.example)

### Conversation and memory

Mention Lolo’s current nick in a joined channel. Reply tags identify the parent message when the reply also mentions Lolo. AI conversation starts with a channel mention. The optional private owner-verification message is described under Rizon setup. [IRCv3 replies](https://ircv3.net/specs/client-tags/reply)

You can address Lolo while replying to another participant. For example, `Mira: Lolo what do you think of this design?` asks Lolo to answer you. In `Mira: what do you think of Lolo’s design?`, the question is for Mira. The same distinction applies when the other nickname belongs to an ignored bot.

After you tag Lolo, you can paste output or send a quick correction in the same channel without tagging it again. Lolo groups your lines in order and starts answering after 1.5 seconds of quiet from you. A continuous paste gets up to five seconds from the first tag. Tag Lolo again to start a separate question. If the combined text exceeds 8 KiB when encoded for the worker, the request ends with `question_too_long` in its activity log.

Lolo treats the current mention as the question to answer. Earlier messages help when someone refers back to a speaker, link or topic. A new question can start its own discussion in the same room.

The gateway keeps 100 recent messages per channel in memory for 30 minutes and saves eligible public conversation in a separate SQLite table for 90 days. Speaker identities are tied to the channel and verified nick, ident and host. This includes public messages from ignored senders. Their mentions cannot start a request. Private messages, commands, replay and detected credentials are excluded. For discussion of a JOIN with possible channel-key parameters, Lolo can answer from the visible part of the message. Ambiguous parameters are withheld, and that mention can only use read-only tools.

Ask “what do you remember about me?” for first-hand statements from your verified identity, or “what did Mira say about backups last week?” for a topical search in this channel. Lolo can also check the clock, current channel and roster, the verified owner, and public WHOIS details. Any eligible speaker can request WHOIS for a member. Admins and the owner can request any exact network nick. History searches report the exact number of matching archived messages and the local time window searched. Lolo can request just the count, page through the newest or oldest matches, or sample messages across the period. Nearby lines are labeled separately. Dates default to `Europe/Mariehamn`. Supply a timezone for another location.

### Replies, progress and pastes

Each gateway can run two questions at once, including two in the same channel. Up to twelve more wait in arrival order. A faster answer can arrive first, and the gateway keeps each answer’s IRC lines together. The model first decides whether to participate. It reads the recent channel dialogue and current mention in order and can search older messages to resolve an indirect reference. It then chooses whether to reply and whom to address. A speaker can refer Lolo to someone else’s question without naming its author. A `no_reply` decision ends the turn silently. If a connection drops or the provider returns a temporary server error during routing, Lolo can retry once within the original deadline. Each attempt appears in the provider call count. Completed history lookups are reused. The dashboard records the decision and routing usage. The gateway verifies the recipient’s identity, applies their presentation preferences, and prefixes the first line of the final answer with their nick. Progress updates go to the channel without tagging participants. The asker authorizes tools and pays for the request.

After 45 seconds, Lolo can send one progress update describing what it is doing. During a page read it can include the public site. While writing an answer it can describe that work too. A change of step cancels an outdated update. A ready answer takes priority.

Progress has its own activity and token usage entries in the dashboard.

The final answer uses up to three IRC messages. The worker checks the draft against the same IRC formatter used for delivery. If it exceeds the format, the model can publish a 24-hour Botbin paste or write a shorter answer. A single code block becomes a source file with its language extension and MIME type. An unrecognized or missing language label produces a plain text file. Explanations with code and answers with several examples retain their Markdown layout. A useful code sample, dataset or reference can accompany a self-contained answer as a companion paste. Its access rule inherits the overflow rule until the owner sets an override. If Botbin fails, the gateway sends the short version. [Botbin upload guide](https://botbin.net/commands)

Follow-ups can reuse a Botbin paste from the current room’s conversation, a retrieved answer or a confirmed tool result. Lolo checks the exact, case-sensitive viewer link before sending it. If a draft mistypes a link after reading a paste, the worker can make one text-only correction within the remaining budget. Reusing the link leaves its original expiry unchanged.

If the AI provider declines a request after Lolo has decided to answer, Lolo reports the refusal in IRC. Its activity log records the outcome as `provider_refusal`.

### Interactive pages and revisions

Owners and admins can request a 24-hour interactive Botbin page. Other speakers can ask Lolo for a page and receive a brief and an approval ID. In the same channel, an admin or owner can say “Lolo, approve page request 7” or decline it. Approval queues that one build under the requester's identity and usage budget. Pending approvals expire in 24 hours. Pages support browser-side HTML, CSS, inline events, modules, dynamic imports, HTTPS libraries and CORS-enabled APIs. Botbin applies its authenticated upload size and account quotas. The requester can check the decision and published link. Moderators can list pending requests.

Revisions use the original viewer URL and expiry. Normal users request fresh approval for that specific page and change. The worker can inspect source, preview a draft at desktop or mobile width, try a visible control and check the screenshot before committing.

### Music and scores

Ask “Lolo, make a pirate tavern theme in Scrimshaw” to get an instrumental track with a 24-hour Botbin player. For an existing track, ask “Lolo, can you play the score they just fixed?” Lolo can use a raw score link from the room and return a native player for that version. Each request can publish one player. The player synthesizes the score in the browser, with a live piano roll, instrument muting, and a copyable score. The `create_scrimshaw` permission defaults to normal on each network and uses the Botbin page publisher credentials. Requests use no Suno credits.

Anyone with the `create_song` permission (normal by default) can ask for a sung or instrumental Suno track. Lolo uses the channel context for lyrics and style, requests a generation from the connected account, and shares links to available takes. If every take of an original song fails or Suno explicitly rejects its content, Lolo can try one new original brief with the same vocal or instrumental format. Both submissions can use credits. A still-processing or completed take keeps its link. A connection error with an uncertain submission stops the retry. Suno may make two takes and charges its normal generation credits. Lolo waits for finished takes and uploads them to Botbin as public MP3s. The worker looks for `suno-downloader` beside its own executable first. It also checks the service’s `PATH` and then `~/.local/bin` for both the downloader and the configured `botbin` CLI. [Packaged installation](linux-packages.md#optional-tools) · [Source build](#1-build-the-programs) If a take is still processing when the wait expires or an upload fails, Lolo shares its Suno link. Links also appear in the requester's recent request status. The owner can change the tool's minimum role on each network.

For example, ask “Lolo, make a 20-second instrumental chiptune called Midnight on IRC.” With MP3 hosting configured, Lolo returns a Botbin link for each finished take. If FFmpeg rejects the artwork, the downloader retries with the same audio and tags, leaving out the cover. This retry uses no additional Suno credits.

Lolo selects the newest eligible Suno flagship for text and audio-reference songs. MIDI uses v6-wild, which Suno requires for scores. For new songs, ask for a vocal gender, sounds to exclude, Weirdness and Style Influence (0–100), or Variety (0–4). Lolo can choose settings to fit the request. Ask for Max Mode by name to use its higher credit rate.

For an existing track, include a complete Suno song URL the connected account can remix, or paste a direct public HTTPS download link to your own MP3 or WAV (up to 8 MiB). Describe what to preserve or change. For MIDI, include your own .mid or .midi file link (up to 256 KiB) and describe the arrangement. Lolo uploads linked files to the connected Suno account. For an owner request, a raw Botbin file URL returned by a successful Bash command can be used as the source in the same request. For example, “Lolo, play the melody from https://example.com/score.mid as an instrumental synthwave track” or “Lolo, make an acoustic cover of <Suno song link>.”

To connect or reconnect Suno, run `lolo-suno` (or `./bin/lolo-suno` from a source build) on the desktop that runs the workers. Approve the browser prompt. Both workers pick up the private, renewable grant in `~/.config/lolo/suno/account.json` on the next question. [Suno connector](https://suno.com/mcp)

### YouTube and web research

Ask for a passage from a video by topic or timestamp. Lolo can read publicly accessible YouTube captions, linked SRT or WebVTT subtitles, and timestamped text shared in a public channel message.

Channel mentions can use public YouTube search, video and channel details, playlist contents, live or upcoming broadcasts, and paged comment threads and replies. Configure `YOUTUBE_API_KEY` in the worker environment. Each of the three read tools has its own access rule. Search pages are reused for two minutes. The usage ledger counts actual requests by API method. Comment summaries describe the sample read, including its sort order. [YouTube Data API](https://developers.google.com/youtube/v3)

The worker can search the live web, read a public page in Browserbase, or publish a requested Botbin paste. It can read two sources concurrently, inspect the results and use them in later calls. For a public link in the conversation it can read HTTP metadata or an 8 KiB byte window directly from the origin. It can also choose a static Browserbase fetch or a short-lived JavaScript session. A static fetch reports when important material may require rendering.

The model budget applies across the whole question, including delegated research. A search can discover pages, open results and locate passages. The worker budgets up to three provider actions per search from the same tool allowance. A legacy request without a shared budget allows one. Findings identify cited sources separately from candidate links.

Anyone can ask for sources in the question or in a follow-up. Lolo keeps the public links it used with the delivered answer in that channel’s 90-day history.

For an older answer without recorded sources, it can look for corroboration and identify it as a fresh lookup. Independent child tasks receive separate allocations. The coordinator keeps capacity to verify findings, publish and answer. Image generation has its own provider usage. Two questions can run concurrently on a gateway, with space for 12 waiting questions.

### Request activity

For routed GPT-6 family requests, 30-minute cache breakpoints cover the reusable instructions and selected channel history. The current question and timestamp come last. The roster and topic are available through the channel state tool. The model requires 1,024 matching prefix tokens, so short conversations can legitimately show zero cache usage. The OpenAI usage event records cache reads (`cached`) and writes (`cache_write`) in tokens. [OpenAI prompt caching](https://developers.openai.com/api/docs/guides/prompt-caching)

Open [AI activity](http://127.0.0.1:8787/?component=ai) for the asker, channel, sanitized question, queue and worker activity, tool names and bounded activity details, result counts and lookup durations, Botbin decisions, failures, and the reply lines actually sent. Expand a request to follow its chronological timeline. **All events** opens the underlying gateway log. Public AI question and reply text is searchable for 24 hours. The usage event totals all model calls. Tool events carry the round, call ID and outcome. Operational metadata lasts seven days. Other public messages follow the existing channel trace setting. Private message bodies and credentials stay excluded.

## Paper trading and market prices

Start with any game action in a channel. Your first trade, bet or game inquiry opens your account with **$10,000 in play money** for that room. Lolo tells you about the starting balance and carries out the request in the same reply. You can ask about a quote, compare assets, or ask how a market moved without opening a game account. Lolo can use its existing research tools for related news.

| What you want to do | One way to ask |
| --- | --- |
| Join the game | “Lolo, count me in for trading this week.” |
| Play a quick round | “Lolo, $100 play money says Bitcoin will be higher in one minute.” |
| Open a position with an exit rule | “Lolo, short Nokia with $250 for two hours and a 3% stop loss.” |
| Manage it later | “Lolo, change the stop on position #12 to 2%.” or “Lolo, close #12.” |
| Check results | “Lolo, how much play money do I have available?” or “Who won last week?” or “Who are the richest players here overall?” |
| Look something up | “Lolo, compare Bitcoin and Ether.” or “When did Nokia last trade, and at what price?” |

**Quick rounds** are available on Bitcoin, Ether and Solana for **one minute** (the minimum and default) or **five minutes**, with a stake up to $1,000. The next ten-second clock boundary after acceptance is the entry. Expiry is exactly the chosen duration later. For each boundary Lolo takes the first Kraken USD trade at or after that time, within the following minute. After a slow response or restart, Lolo can look up the same exchange trades. A win returns twice the stake, a loss returns zero, and a flat price returns the stake. If a boundary has no eligible trade or its history stays unavailable for 15 minutes, Lolo refunds the stake and explains why in the channel. [Kraken public trade history](https://support.kraken.com/articles/360029077772-python-code-to-retrieve-historical-time-and-sales-trading-history-)

**Regular positions** are available on those three cryptocurrencies, Nokia and KONE B, plus NVIDIA (NVDA), Apple (AAPL), Microsoft (MSFT), Amazon (AMZN), Alphabet Class A (GOOGL), Meta (META), Tesla (TSLA), AMD, Intel (INTC) and Broadcom (AVGO). At the default 1× leverage, a $200 long earns $20 on a 10% rise. A short earns the same on a 10% fall. Your maximum loss is your stake. Choose a duration or leave it open until you close it or its stop executes. A stop can be a percentage adverse move or an absolute price in the asset's quote currency. It executes at the first qualifying observed price, which can pass the stop level.

**Order sizing and exits.** Use a fixed play-dollar stake, a percentage of available cash, or all in. Isolated leverage from 1× to 10× applies to regular positions. For example, “Lolo, long ₿, all in, leverage 3x, week” uses the available balance as collateral for three times that exposure and starts a seven-day timer at fill. A 5% rise earns 15% on the committed stake. A move that consumes the stake liquidates the position. A limit long buys at or below the requested price and a limit short sells at or above it. Closing an unfilled limit cancels it on the next eligible observation. A take-profit target can be an absolute quote price or a favorable percentage move from entry. You can update or remove stops and targets by position ID.

Every accepted position above 1× includes its maximum play-dollar loss and the price rise or drop from entry that would use up the stake. At 10×, a 10% drop uses up the whole stake on a long. A 10% rise does the same on a short.

Each player can place five orders per rolling minute and hold ten open or pending orders in a channel. Quick bets and regular positions share both limits. Closing or cancelling an order frees its slot once settled. The original placement still counts for its full minute. Players at either limit can check their portfolio, request an exit or edit a stop or take-profit target.

**Stock prices** come from Nasdaq Nordic for Helsinki and from Tradegate BSX in Germany for the U.S. companies. Both feeds publish roughly 15 minutes after the exchange trade. Tradegate quotes and absolute order prices are in euros. A $100 play-money long at 1× returns $110 if the share moves from €100 to €110. This game tracks the listing’s percentage return and assumes no separate EUR/USD position. [Tradegate delayed trades](https://mfs.deutsche-boerse.com/DGAT-posttrade)

A stock entry, exit or stop change uses a trade on the specified listing strictly after Lolo accepted the instruction. A timer begins at the fill and can expire while the exchange is closed, in which case settlement waits for the next eligible trade. Positions use the share's percentage change, so a euro-denominated quote still pays in play dollars. If the exchange archive rotates past a missing trading session, pending orders are refunded and open positions close at their last recorded mark. Stock history describes the available samples and their actual date range. [Nasdaq Nordic trade reports](https://tradereports.nasdaq.com/shares/trade-reports/post-trade)

**Crypto lookups and regular positions** use gateway observations of Live Coin Watch's USD data. A quote can include market cap, rank, volume, and changes. Search also supports Nordic listings and cryptocurrency symbols beyond the playable catalog. Open positions and stakes survive gateway restarts. [Live Coin Watch](https://www.livecoinwatch.com)

Your wallet follows your verified IRC account within the channel. Guests use their full IRC identity.

**Public scoreboard.** Ask Lolo for the trading scoreboard to get the shared Botbin link. Anyone can watch without joining. Choose a network and channel to see that league’s weekly gains, all-time wealth, previous week’s scores, pending and open trades, and the 30 latest settlements. The biggest win and loss use net play dollars earned or lost on one completed trade over the life of the league. Refunded, cancelled and administrative exits are excluded from records and win rates. Player nicknames and game statistics are public in participating networks. The board checks for updates every 30 seconds.

Your cash and open positions carry over from week to week in the same channel. The **all-time leaderboard** ranks players by total wealth, including the marked value of open positions. Each channel has its own accounts and standings.

The **weekly crown** goes to the player with the largest gain in play dollars during the week. Lolo compares the current marked portfolio with its value at the start of the week, or $10,000 for a first-time player. Players qualify by placing or carrying a position. Tied leaders share the crown. Each Monday at midnight in Europe/Mariehamn the final scores are recorded using the latest available marks. An account with exactly zero cash and no open positions receives $10,000 for the new week. The refill counts as opening capital and earns no points.

### Recovering a paper wallet

Verify the player's network account using server WHOIS and identify the original wallet ID in the instance's `paper_accounts` table. Compare its orders with the scoreboard. Stop that instance's gateway and run the local command with its usual network and state directory. To preview a recovery on a test network, for example:

```sh
lolo-gateway wallet recover --room '#example' --account Player --keep 12 --retire 15
```

Add `--apply` to commit the checked recovery, then start the gateway. Omit `--retire` when only the original wallet exists. Retirement requires an untouched starting balance, a matching legacy nick and ident, and no orders, receipts, pending notices or completed scoring history. A repeated recovery reports that it has already been applied. The binding is scoped to the trading game and the channel. IRC owner and admin roles use the full network identity.

## Reminders

Anyone can ask “Lolo, remind me in 20 minutes to check the oven” or “Lolo, tell Mira to bring the cables when she next joins”. Lolo confirms the reminder with an ID. Ask to list your reminders or cancel one by ID in the same channel. Scheduled times default to Europe/Mariehamn unless you specify a timezone.

The gateway stores reminders across restarts and delivers them publicly in the original channel on the original network. If the recipient is away when the time arrives, delivery waits for their return. Lolo binds a known recipient to their verified identity. For a previously unknown nick, delivery goes to whoever next uses that nickname in the channel. Each sender and each channel recipient can have up to 20 pending reminders. Timed reminders support interval, daily, weekly, fortnightly and monthly repeats. Senders can reschedule by ID. Verified recipients can list and stop repeats addressed to them. After an absence, one delivery catches up and the schedule advances to the next future occurrence.

### Notes and bookmarks

Ask “Lolo, list all my notes” in any channel Lolo has joined. Lolo lists personal notes and bookmarks saved under your verified IRC identity across channels on the same network. You can also search by text or ask for your notes from a particular channel. The reply is public in the channel where you ask. To update or forget a note, ask in the channel where you saved it. Shared notes can be read in their own channel and edited or removed there by the author or a moderator.

## Owner host commands

Anyone can ask for Lolo’s gateway uptime, time since IRC registration, reconnect count, latest measured IRC round-trip latency, or host uptime. A worker restart preserves the gateway and IRC clocks.

The verified owner can ask Lolo to run Bash directly on the host. Commands start in the home directory and run with the local user's normal file, network, and user-service access. For example, “Lolo, use Bash to run Codex in ~/Projects/Lolo, ask it to summarize the latest test failures, and report back. Allow ten minutes.” Lolo launches the installed Codex CLI with GPT-6.2 Sol and high reasoning by default. The verified owner can request a different model or effort. Host commands share the IRC request's time budget. Replies are public in the original channel and host output is bounded and checked for credentials. When a shell upload returns a Botbin viewer link, Lolo verifies the link before including it in its reply.

A verified owner can ask “Lolo, upload the screenshot I just requested and give me its link.” The worker can publish an image whose absolute path the owner supplied or the host command returned. It sends the verified Botbin viewer link to the channel.

The same tool can run offline diagnostics, send one ICMP ping, or run a named Bash job installed in `~/.config/lolo/host-jobs/<name>.bash`. Diagnostics can read live Linux system counters and service resource accounting. Installed jobs run as the local user and must belong to that user, with no group or world write access.

## Automatic reply protection

A network accepts up to **300 non-owner channel requests per UTC day** by default. Change `LOLO_PUBLIC_REQUESTS_DAILY` in the gateway environment or set it to `0` to disable this ceiling. It covers new requests, including those that produce no reply. Background jobs have separate controls. A host can have four non-owner questions running or queued across the network. People sharing a host or cloak share this allowance. The verified owner is exempt from these two limits.

Flood protection pauses an identity on its 13th mention in a rolling minute, across channels, until it has been quiet for 30 minutes. A channel receiving more than 24 mentions in two minutes pauses for two minutes.

For automated reply loops, the gateway checks how quickly the speaker returns after a delivered answer. Six consecutive follow-ups from the same identity in the same room, each arriving within two seconds of Lolo’s reply and all within ten minutes, trigger a 30-minute pause. A slower response, an intervening speaker, or a break in the alternating turns breaks the chain. Progress and multi-line answers count as at most one delivered reply. The verified owner is exempt from this loop check.

Eligible public mentions received during a pause stay in channel history. `task_activity` reports why each was skipped, including after the pause expires. A skipped mention starts no model work and produces no IRC reply. Moderators can list active pauses or clear a user’s pause.

For example, ask `Lolo, why did you skip my question earlier today?` to look up its recorded outcome.

## Model selection and research agents

New networks start on Sol with medium reasoning. The gateway stores the owner’s per-network default in SQLite. Every question takes a snapshot, so changes in another channel apply to future questions. A metered Luna routing call interprets the authenticated mention before the main model starts.

| Model | Normal and admin access for one question |
|---|---|
| `gpt-6-luna` | Every supported effort |
| `gpt-6.1-terra` | None, low, medium |
| `gpt-6.2-sol` | Low, medium |
| `gpt-6.2-astra` | Owner allowance |
| `gpt-6.3-astra` | Owner allowance |

All listed models support low, medium, high, xhigh and max. Luna and Terra also support none. The verified owner can choose any supported combination. An owner-selected default authorizes that combination for the main answer. A named allowance can be manual or automatic. Allowances follow the verified network identity across channels. One question spends one use of a given allowance, including parallel agents and subsequent tool rounds. A definitive rejection releases the use when all associated submissions were rejected. An uncertain or pending submission retains it.

For example, the owner can say “Lolo, allow Mira to request Astra medium for five questions”, “Lolo, revoke Mira’s Astra medium allowance”, or “Lolo, make `gpt-6.3-astra` with medium reasoning your default”. For one question, “Astra” still selects 6.2. Specify “Astra 6.3” to request the newer model. A channel member can say “Lolo, use Luna high for this answer”. The model interprets these requests in context.

The main agent can delegate focused research, inspect the findings and assign follow-up work. Normal and admin requests get two child launches in total, one level deep. Autonomous research uses Luna. Other child models require the asker’s explicit choice and the same model permissions. Children can read public sources and run offline Python within the asker’s tool access. Findings, source links and verification receipts go back to the main agent for the IRC answer.

A standard question shares six minutes, 16,384 text output tokens, 24 tool calls and twelve rounds of tool work. The coordinator is guided to leave a round for delivery when a separate tool call is needed. Agent launches count toward the tool-call cap. Children return unused capacity when they finish, and can return observed sources if a draft is incomplete. A verified owner question defaults to 65,536 output tokens and honors an explicitly smaller total. The owner coordinator can use up to 16,384 tokens on its initial model calls. If one generation is cut short, the coordinator can retry with more room inside the remaining question budget, preserving completed tool results and private draft chunks. With host access enabled, owner work has up to 20 minutes, 96 calls and 24 rounds by default. Explicit smaller limits still apply. The owner can request a different model mix and nested agents. The worker queues Responses calls into six shared slots. Owner service ceilings are 96 tool calls, 24 rounds, 16 child launches, four levels, 20 minutes and 65,536 output tokens. Ask “Lolo, which models worked on my previous answer?” to inspect recorded executions. The dashboard and usage ledger include routing, progress, research, tools and final-answer costs.

## Images, documents and Python

The sandbox masks Pillow’s native `ImageMath` extension while the pinned wheel is affected by [GHSA-rr9w-vmjp-9cg9](https://github.com/python-pillow/Pillow/security/advisories/GHSA-rr9w-vmjp-9cg9). Ordinary image operations remain available.

| Ask in a joined channel | What happens |
| --- | --- |
| `Lolo, draw a red fox carrying a lantern.` | Creates one PNG using GPT Image 2.6 Flare and returns a direct, 24-hour Botbin link. |
| `Lolo, draw a transit map with precisely aligned station labels as a landscape SVG.` | Selects Sunburst for the detailed layout and returns an editable SVG. |
| `Lolo, use Flare to animate a blinking lantern as a four-frame GIF.` | Honors the requested model and delivers an animated GIF. |
| `Lolo, make the lantern blue in that image.` | Edits the linked original from the question or recent channel context. PNG, JPEG and WebP sources are supported. |
| `Lolo, what does the diagram on page two of Mira’s PDF show?` | Opens the relevant shared file and gives the question and contents to the vision-capable model. A file link by itself can be used in a later mention. |
| `Lolo, what is 17% of 483?` | Lolo chooses a suitable calculation method. When it verifies a result with Python, it uses the recorded result. Numerical examples support a proof but cannot establish it on their own. |

Normal users share separate limits of three image submissions and three song requests per visible IRC host per network over a rolling 12 hours. Switching rooms or nicknames does not reset them. A revision within a song request shares its reservation. Network admins and the verified owner are exempt from these media limits. Reading an image or document is separate. SQLite reserves a slot before work starts, releases it for a rejected input before provider submission, and keeps the reservation when a submitted job has an uncertain outcome. Flare is the default. Lolo chooses Sunburst for demanding compositions, exact text or precise edits. You can name either model explicitly. `OPENAI_IMAGE_MODEL` sets the operator’s default for ordinary requests. The dashboard records the selected model, format, size and quality at authorization.

Available outputs are PNG, JPEG, WebP, animated GIF and static SVG. SVG is for new vector images. GIFs can also be made from a still reference. Ask for portrait, landscape or particular supported dimensions, quality, a transparent PNG/WebP or vector, or GIF frame count and timing. Lolo validates incompatible options before reserving an image slot. Each delivered file has its actual MIME type and extension. [OpenAI image generation](https://developers.openai.com/api/docs/guides/image-generation)

Lolo can keep one public browser tab open during a question, follow a URL, scroll, and expand a named disclosure. It can capture the current viewport or the full page as a PNG and print the page as a PDF. Captures use the rendered-page permission. Sharing one uses the file publication permission and returns a 24-hour Botbin viewer link. Each capture can be up to 8 MiB. A tab closes when the question finishes or switches to another origin. A static read can identify additional asset hosts for the browser. The capture receipt identifies omitted hosts when they affect the rendering.

The attachment reader accepts public HTTP(S) links to PNG, JPEG, WebP, GIF, PDF, DOCX, PPTX, XLSX and UTF-8 text such as CSV or JSON. Use a direct file URL. Each fetch is capped at 8 MiB and plain text at 64 KiB. The worker passes file contents to a separate model call and returns its findings to the conversation. [OpenAI file inputs](https://developers.openai.com/api/docs/guides/file-inputs)

Python runs on Linux with a systemd user manager, cgroup v2 and bubblewrap. To prepare the read-only venv from this checkout:

```sh
uv venv --python /usr/bin/python3 .venv
uv pip sync --python .venv/bin/python --only-binary :all: services/ai-worker/python/requirements.txt
```

The source service template uses the checkout’s `.venv`. The packaged worker defaults to `~/.local/share/lolo/venv`. The pinned libraries include NumPy, SciPy, SymPy, pandas and Pillow. Extend `services/ai-worker/python/requirements.in`, regenerate the lock with the `uv pip compile` invocation at the top of `requirements.txt`, and sync the venv between jobs.

Each Python call gets a fresh scratch directory, a 15-second runtime, a 384 MiB memory limit and 8 KiB of captured output. Normal users and admins run offline. The owner can refer to a public URL from the current mention, a retrieved channel message, or a confirmed tool result and ask Python to use its data. In network mode, `lolo_http.get(url)` reads bytes through a per-run broker. It accepts up to four GETs of up to 32 MiB each to the supplied URLs and checks public destinations on redirects. The worker's credentials, home directory and IRC sockets stay outside the sandbox. Set `LOLO_TEST_VENV` to the absolute venv path to include real sandbox and owner-network checks in the test suite.

## News feeds and ranked lists

Anyone with the `read_feed` permission can ask Lolo to read a public RSS or Atom feed once. Admins and the owner can set up ongoing watches through channel mentions. For example, “Lolo, when an AI or LLM story enters Hacker News’s top 10, post it to #your-channel.” A watch uses the first 1–50 publisher positions, with 10 as the default. Hacker News uses its official ranked list. For RSS and Atom, ranked watch setup checks that the publisher describes a ranking in its feed metadata. An ordinary news feed uses its published sequence.

Each watch has its own source, topic and destination on the current IRC network. The destination must be a joined, permitted channel. Setup confirms a watch ID and quietly records the current list unless you ask for current matches. Ask Lolo to list, inspect, edit, pause, resume or remove a watch by ID. Inspection distinguishes the latest attempt from the last successful fetch. It shows consecutive failures, the next scheduled check, the last written alert, source errors and classification deferrals. Resuming takes a fresh quiet baseline. [Hacker News API](https://github.com/HackerNews/API#new-top-and-best-stories)

A Hacker News watch posts a matching story once it has at least **30 points** and is within the watch’s rank cutoff on the same check. Lolo checks scores again on each poll, even when the list order stays the same. One-off reads and the channel’s feed archive include lower-scoring stories.

To find a previous alert, ask in the destination channel, “Lolo, what was the link in your reset alert yesterday?” After an IRC write succeeds, Lolo saves the displayed excerpt and any links in that channel’s searchable 90-day history, subject to the usual privacy filters. This includes alerts from public accounts. The separate news archive still excludes social posts. Earlier alerts missing from channel history are not backfilled.

A Hacker News alert shows the story’s position when Lolo checked the ranked list, with the check time in UTC. The front page can move before you open it. **Article** opens the publisher and **Comments** opens that exact submission on Hacker News. An HN text post or an unusually long article URL gets the discussion link alone. The channel’s delivery event records the HN item ID, observed rank and full check timestamp.

Active watches share one fetch per source about every five minutes. Publisher retry delays and failed reads can lengthen the interval. Lolo matches saved terms locally, then batches plausible ambiguous stories using the low-cost helper model. Topic decisions survive restarts. Each destination receives a given article once. Lolo also compares recent related coverage across publishers and can announce a materially new development. News delivery uses the paced IRC writer. A write interrupted after submission retains an uncertain receipt to prevent replay.

The gateway defaults to 20,000 input and 2,000 output tokens per network per UTC day for background classification. Set `LOLO_FEED_DAILY_INPUT` and `LOLO_FEED_DAILY_OUTPUT` in the gateway environment to adjust the cap. Setting either to zero allows local matching only. Clear matches continue when the allowance runs out. Unresolved stories are reconsidered while they remain eligible. The spending ledger attributes provider usage to FeedWatch. One-off reads and watch setup use the usual conversation budget.

### Watching public accounts on X and Bluesky

An admin or owner can say **“Lolo, monitor @ExampleDev on X and notify us whenever they post about resets.”** For Bluesky, give the full handle, such as **“Lolo, watch @bsky.app on Bluesky for service announcements.”** Lolo resolves the handle to a stable account ID, confirms the watch ID, and uses the current channel unless another joined destination is requested. Ask it to list, inspect, pause, resume, edit, or remove the watch by ID. Setup and resume start quietly. Explicitly asking for current matches at setup includes the first snapshot.

Each alert contains the platform, author, a short excerpt, and a direct link to the matching post. Authored replies and quote commentary are eligible. Reposts and media-only updates are skipped. The watch reads up to 50 recent authored posts per check by default. Busy accounts can outgrow that window between polls or during an outage. Both platforms read at most three timeline pages per check. The gateway deduplicates by public account and post ID per destination. Account-watch text stays out of the searchable news archive and its embeddings.

If FxTwitter’s profile lookup returns a missing profile or a server error, a saved X watch can verify its pinned account ID against public posts on that account’s timeline. A protected or conflicting profile stops the check. Failed X checks retry after 5 minutes, then 10, then every 15 minutes. A longer delay requested by the provider takes precedence.

Background account checks use public endpoints and local term matching. X watches read the public FxTwitter feed and Bluesky watches read the public Bluesky API. Neither requires credentials. Lolo honors rate limits and retries temporary failures. A third-party feed can lag or omit posts. [FxTwitter API](https://api.fxtwitter.com/2/openapi.json) · [Bluesky public author feeds](https://docs.bsky.app/docs/api/app-bsky-feed-get-author-feed)

Lolo uses its normal chat model when you ask it to set up or edit a watch. It saves topic words, phrases and aliases. The gateway then checks those alternatives locally against up to 1,740 UTF-8 bytes of each observed post. Matching ignores case and punctuation and uses whole words. An empty set of alternatives uses the literal topic. A watch with no topic includes every eligible post. You can ask Lolo to inspect or edit the terms if it misses a way the author describes an update. Social polling, matching and alert delivery make zero paid API calls.

### Searching stories that a channel has seen

Lolo can choose `search_feed_archive` when answering a question or delegating research. It searches that channel’s observed headlines and publisher excerpts across feeds, with an optional exact source filter. The default is five results from seven days. The maximum is ten results from thirty days. Publisher time determines recency where supplied, otherwise the date is the first local observation. The model can open a discovered URL for article evidence. Both `read_feed` and `search_feed_archive` must be allowed for the speaker.

A quiet initial watch and each successful refresh contribute all observed items within the destination’s cutoff, including stories that miss its topic. An authorized one-off Hacker News read also contributes its observed positions. Other one-off feeds contribute only when an authorized active watch in the same room already subscribes to that source. This keeps private subscription paths from a one-off request out of the index. The archive accepts ordinary public feed URLs and simple feed-format selectors, strips known trackers, and omits uncertain article URLs while keeping the observed headline. Only publisher titles and excerpts are embedded. PMs, channel history, reader identities and watch topics stay outside the corpus.

Each network uses its own existing SQLite database. Startup seeds eligible rooms from the most recent retained source snapshot, within their watch cutoffs. The gateway retains up to 2,000 rows per room for 30 days after last observation. Pausing or removing a watch stops its collection. Existing room observations expire normally. Matching text shares one vector per network and model version. Changed text gets a new vector. Orphan vectors are pruned. The separate seven-day watch comparison and alert delivery rules continue to govern announcements.

The gateway merges independent FTS5 and cosine-similarity rankings over the same room, source and dates. Exact headline phrases receive extra weight. Go scores normalized 512-dimensional float32 vectors in the versioned `text-embedding-3-small` space. An older worker, an unavailable provider, an empty vector index or an exhausted allowance leaves keyword retrieval available. A database upgraded by this gateway can be reopened by the preceding release.

Set `LOLO_NEWS_EMBED_TOKENS` in the gateway instance environment and restart that gateway to change its combined query and indexing allowance. The default is 16,000 input tokens per network per UTC day, at most **$0.00032/day** at the rate in the gateway’s price table. Set it to **0** for keyword-only operation with no embedding submissions. On Rizon edit `~/.config/lolo/rizon.env` and run `systemctl --user restart lolo-gateway@rizon.service`. Background work submits at most eight changed texts per minute. Searches and the worker endpoint each have two concurrent slots. A request reserves a conservative byte-based token upper bound. Measured provider input settles at list price. An ambiguous timeout retains its reservation for that UTC day. Failed batches back off and unfinished claims can resume after five minutes. [OpenAI embedding model](https://developers.openai.com/api/docs/models/text-embedding-3-small)

The dashboard ledger distinguishes `openai.news_embedding_query` on a channel request from `openai.news_embedding_index` under FeedArchive. Channel task activity includes the search tool, provider call and token counts. Operators can check the last 30 days of embedding-only accounting without reading search text.

```sql
SELECT day, kind, status, count(*) AS requests, sum(tokens) AS measured_input,
       sum(cost_nano) AS measured_nanodollars, sum(coalesce(tokens,reserved)) AS allowance_used
FROM news_embed_usage GROUP BY day, kind, status ORDER BY day DESC;
```

## Claim the owner and manage users

Sign in to your **own IRC services account** before addressing Lolo as owner. Each owner request requires both the stored `nick!ident@host` for the network and a matching services identity. The account defaults to the claimed nick. If your nick is `Operator_` and your account is `Operator`, set `IRC_OWNER_ACCOUNT=Operator` in that gateway’s private environment. This setting does not grant ownership. The bot’s SASL login is separate.

Lolo uses the server’s account tag. If a bouncer omits it or the network lacks the capability, Lolo checks the nick, ident, host and account in a fresh server WHOIS response. On Rizon it also accepts the network’s identified-nick reply for the expected nick. A mismatch or missing proof leaves the request unanswered. Keep bouncer playback off. A reported logout or identity change cancels pending owner work. If the bot is silent, check your account and cloak before changing the claim.

Owner Bash and screenshot publication remain available. Host commands run with the gateway user’s privileges. Command results and published links can reach everyone in the channel. Keep sensitive windows and secrets out of requests. See the [security review](security.md) for limits and operating precautions.

Package installs put `lolo-gateway` on your PATH. In this section, replace `./bin/lolo-gateway` with `lolo-gateway` when using a package. The existing owner claim persists across upgrades. For first setup, stop the gateway and run `./bin/lolo-gateway owner claim 'YourNick!ident@your.cloak'` locally against the configured network and state directory.

The worker builds the model’s instruction prompt from the same definitions it uses to advertise tools for that turn. The model sees each available tool’s purpose and permitted operations and chooses from them in context. For a change to channel membership, identity roles or permissions, a separate model call checks that the verified speaker requested the proposed action. The gateway checks the current role and resolves the identity again before execution. IRC membership changes report the actual server acknowledgement or rejection when available.

Only the verified owner can grant or remove admin rights. “Lolo, make Mira an admin for this channel” grants access here. The owner can also name a channel. “Lolo, restrict Mira’s admin rights to this channel only” replaces any network-wide or other channel admin grants on this IRC network. “Lolo, remove Mira as admin in this channel” revokes just this grant. For access across the IRC network, explicitly ask for network-wide admin.

Channel admins can set reply rules, moderate shared notes, manage watches and review or publish pages in their assigned channel, subject to the configured tool permissions. Network roles, ignores, other users’ preferences and bot membership are managed separately. Each channel grant follows the verified full IRC identity and survives restarts.

| Example channel mention | Default access | Effect |
| --- | --- | --- |
| `Lolo, join #channel` or `Lolo, leave this channel` | Network admin or owner | Update saved membership and send the IRC request. |
| `Lolo, make Mira an admin for this channel` | Owner | Let Mira moderate this room using her verified IRC identity. |
| `Lolo, mark Mira ignored` | Network admin or owner | Ignore an ordinary user. Only the owner can change an admin’s role. |
| `Lolo, ExampleNick is a bot` | Network admin or owner | Ignore that current member’s verified identity across channels. Use `Lolo, mark ExampleNick normal` to undo it. |
| `Lolo, who is on the ignore list?` | Network admin or owner | Read saved nicknames for this network, including offline entries. |
| `Lolo, remove user Mira` | Network admin or owner | Remove a role assignment with the same identity checks. |
| `Lolo, show tool permissions` | Owner | List the current tool and operation rules. |
| `Lolo, make rendered page reads admin-only` | Owner | Set a minimum role. Use `normal`, `admin`, `owner`, `off`, or `default` with any rule from the list. |

Normal users initially have search, page reads, timestamped transcripts, pastes, image creation and editing, attachment reading and offline Python. Page reads support finding passages and continuing the same retained document. Transcript reads support publicly accessible YouTube captions, linked SRT or VTT, and timestamped text from an observed public message. An imported attachment and generated PNG, CSV, JSON, plain text or PDF can pass between tools by request-scoped handle and be published to Botbin. The Python sandbox can read several selected request files and write one result per call. Basic and rendered page reads, requested and overflow pastes, and image creation and editing have separate settings. A tool-wide rule and its operation rule must both allow the action.

An identity consists of the network, nick, ident and host. Nicks use the network’s IRC case mapping. A mention may name an exact `nick!ident@host` or a nick the gateway can currently resolve to one verified, unambiguous mask. A nick or host change requires its own role assignment. A channel speaker is recorded as `normal` on first speech, including after deletion. Other participants can refer to an ignored sender’s remarks in a question. The owner is protected from all IRC role edits.

To recover from an owner nick or cloak change, stop the gateway and run the following locally against the same network and state directory. Then restart the gateway.

```sh
./bin/lolo-gateway owner rebind 'YourNick!ident@your.cloak'
```

### Managing another user’s records as owner

The verified owner can name the user whose records to read or change. For example, “Lolo, list Mira’s notes”, “Lolo, forget note 12 for Mira”, “Lolo, cancel Mira’s reminder 7”, or “Lolo, open a $100 BTC long for Mira”. Paper trades use Mira’s bankroll in the current channel. Reminder recipients can be named separately. The owner can also inspect a user’s archived messages, previous requests, page or game status, usage and model grants, and change their reply preferences. Replies appear in the channel where the owner asks.

Lolo checks the owner’s full identity on the current network. It resolves a target by live identity, exact identity supplied by the owner, or a unique previously observed identity for an offline nick. When several offline identities match, specify the exact identity. Personal note IDs can be managed across channels on this network. Archived IRC messages support recall.

## Tool permissions by feature

The README lists every registered tool, its default role and what it can do. For example, a member can request a page revision, an admin can approve it in the same room, and the gateway tracks delivery under the original requester. To check a live network’s overrides, the owner can ask Lolo to list its permissions. [Complete tool and role index](../README.md#features-and-default-permissions) · [Permission examples](#claim-the-owner-and-manage-users)

The gateway also handles registration, reconnects, nick recovery, paced delivery, automatic reply protection and scheduled alerts. The dashboard reads gateway events independently of the AI worker.

## Channel rules

A Lolo admin or the verified owner can say “Lolo, refuse questions about politics and religion in this channel from now on.” Lolo applies that rule to questions from ordinary members and admins in this room on this network. The verified bot owner can ask about excluded topics. The exemption follows the person who asked, including when Lolo addresses its reply to someone else. The rule survives restarts and takes precedence over personal reply preferences. Anyone can ask “Lolo, what rules do you follow here?” To change or remove a rule, ask in the same room, for example “Lolo, remove the rule about politics and religion.”

## Bug reports, feature requests and reply preferences

Tell Lolo about a problem with the bot or suggest an improvement in a channel mention. Lolo can file either kind of report and return its ID. Admins and the owner can ask to list open or closed reports, filter by kind, or close one or more reports by ID in one message. A follow-up can refer to reports Lolo just listed. A batch closes together once every selected ID is found on the network. Reports are saved for the IRC network and survive restarts.

A standing request such as “Lolo, always reply to me in English” saves a preference for that verified nick, ident and host across channels on the network. A request for a single reply applies only to that turn. Ask what rules are saved, change one, or ask Lolo to forget it. Admins and the owner can do the same for another verified user. Saved preferences guide the content and style of answers and progress updates. Tool permissions are enforced independently.

## Source code and request history

Ask “Lolo, where can I download you?” for the official Linux packages, “Lolo, where is your repository?” for the project URL, or “Lolo, which lines set the recent-history limit?” for a link to the implementation. The model can search reviewed source and read an exact line range. A worker built from a clean Git checkout links to the full build commit, so later edits on `main` preserve the original citation. A dirty or unstamped build can still cite local paths and line numbers. For an official source archive, builders can supply its verified public commit with `-ldflags="-X lolo.local/ai-worker/internal/features/selfsource.archiveRevision=<full-commit-sha>"` when building the worker.

Lolo can find requests by topic, time order, or a request or message ID, and page through their recorded activity. The activity tool covers seven days on the current network and channel through the moment of lookup. It shows when a request started or had to wait. It can recover the outcome and unexpired link for a game already announced in this channel. The gateway checks that the asker is still present before delivery. It includes public mentions, publicly answered requests, and the asker's own attempts there. It reports recorded tool starts, provider usage, lifecycle events, and recognized outcome codes. Raw commands, logs, arguments, credentials, and tool output are excluded. Earlier requests without message links can still be found by time or request ID.

## Development logs

The viewer follows committed events and supports severity, component, channel, numeric, connection and free-text filters. Requests appear newest first and update as work progresses. Scrolling back or expanding a request holds your place. **Jump to live** brings in new requests. The stream resumes from its last event ID after a disconnect. Run state and a heartbeat distinguish a clean stop from an interrupted process.

Open **Games** and expand the matching IRC task number to follow a browser game build. The local dashboard shows Codex progress messages, command status, and game file activity, followed by browser testing, audio, and publication. Completed tasks link to the playable Botbin page while the link is retained. Codex commentary follows the dashboard's 24-hour text retention and excludes raw commands, tool output, and reasoning. Task stages follow the seven-day event history.

`lolo.sqlite3` stores roles, channel intent, run history, access audits, channel memory and structured events. Its WAL allows the viewer to read while the gateway writes. Set `LOLO_STATE_DIR` to change the directory for both processes. The default is `$XDG_STATE_HOME/lolo` when set, otherwise `~/.local/state/lolo`. The directory is mode 0700. A process lock prevents two gateways from using it at once.

The dashboard retains seven days of event history. The gateway writes structured diagnostics to stderr, records raw numeric codes and symbolic names, and reports queue overflow. Normal logging records chat metadata. An explicit trace captures eligible public text for one channel, for a duration between one second and one hour.

```sh
./bin/lolo-gateway trace start '#your-channel' --for 10m
./bin/lolo-gateway trace stop
```

The gateway keeps its trace socket in the state directory and refuses to replace a regular file there. Trace bodies are visible in the local dashboard for at most 24 hours. PM bodies, authentication payloads, channel keys and owner verification arguments are excluded. The terminal omits all message bodies. The gateway prunes expired data on startup and every five minutes while running. The dashboard enforces the age limits when reading history, including while the gateway is offline.

The dashboard serves read-only JSON and server-sent events. `/api/networks` lists the configured labels. `/api/feed/requests`, `/api/feed/games` and `/api/feed/events` merge the two histories. `/api/networks/Libera/status` and `/api/networks/Libera/stream` have matching Rizon routes. Primary-only routes are `/api/status`, `/api/requests`, `/api/events` and `/api/stream`. Requests are restricted to local Host values and same-origin browser requests. [HTTP handlers](../services/irc-gateway/internal/dashboard/server.go) · [Combined feed](../services/irc-gateway/internal/dashboard/feed.go)

## Checking a manual setup

The worker answers `GET /health` with HTTP 204 once it is listening. This checks the process and its socket. A successful tool call in the Requests view verifies its provider access. Run the following in a shell with the worker’s runtime and socket settings.

```sh
worker_socket="${LOLO_WORKER_SOCKET:-${XDG_RUNTIME_DIR:-$HOME/.local/state}/lolo-ai/worker.sock}"
curl --unix-socket "$worker_socket" -sS -o /dev/null -w '%{http_code}\n' http://localhost/health
```

For a template instance, substitute its actual socket, for example `$XDG_RUNTIME_DIR/lolo-rizon-ai/worker.sock`. A missing socket usually means the worker exited or the gateway is using a different path. Check the worker journal for startup errors. A missing page publisher, an unavailable browser, or a YouTube key restriction can affect one tool while the health check still succeeds. Use the Requests view for the affected mention. A publication receipt, the gateway’s IRC socket write and an echo from the connected IRC peer are three distinct observations.

## Spending

Ask Lolo in a channel, for example “What did my last question cost?” or “Show my token usage this month.” The owner can also ask for a network-wide breakdown or a known user's spending. The gateway resolves nick and hostmask and applies the same identity across channels. Dates follow Europe/Mariehamn. Each report excludes its own request.

SQLite stores a receipt for each provider operation, including progress messages, model rounds, attachment analysis, image edits and SVG authoring. The dashboard streams the list-price cost per operation. Reports show known USD, unpriced or unresolved activity, and when tracking began. Prices are versioned at settlement in integer nanodollars. Cash invoices may include account adjustments. Search uses the provider's billable request counter. [OpenAI pricing](https://developers.openai.com/api/docs/pricing) · [Prompt cache accounting](https://developers.openai.com/api/docs/guides/prompt-caching) · [Image and SVG pricing](https://developers.openai.com/api/docs/guides/image-generation)

Browserbase receipts count fetches, sessions and observed session time. Botbin uploads record bytes, YouTube Data API calls record requests by method, and Python records local invocations and elapsed time. The ledger’s OpenAI dollar amounts use the pricing table shipped in this checkout. Subscription charges, Suno credits and other external account charges require the provider’s own records.

## Developer checks

Run the gateway checks in its module. Tests use disposable databases, simulated IRC connections and local sockets.

```sh
cd services/irc-gateway
GOWORK=off go test -race ./...
GOWORK=off go vet ./...
GOWORK=off go mod verify
```

To replay recipient selection, lookup recovery and commit-pinned source citations across the gateway and worker, set `LOLO_REPLAY_WORKER_SOURCE` to the absolute path of the worker module to test, then run `go test -count=1 -run 'Test(Worker|Source)BinaryChannelReplay$' ./services/irc-gateway/internal/irc` from the repository root. The fixture builds a temporary worker against a loopback model endpoint and uses a simulated IRC channel.

To exercise news discovery, article citations and social watches through the normal channel path, set `LOLO_REPLAY_NEWS_WORKER_SOURCE` to the absolute path of the current worker module and run `go test -count=1 -run 'Test(News|SocialWatch)BinaryChannelReplay$' ./services/irc-gateway/internal/irc`. The replay uses a loopback model, embedding and article fixture. Run `go test -run '^$' -bench BenchmarkNewsSearch ./services/irc-gateway/internal/newsindex` to measure local retrieval over 2,000 fixture headlines.

To replay market lookups, first-trade onboarding and channel activity, set `LOLO_REPLAY_TRADING_WORKER_SOURCE` to the absolute worker module path and run `go test -count=1 -run "^TestTradingBinaryChannelReplay$" ./services/irc-gateway/internal/irc` from the repository root. The fixture uses local market and model data.

To check the contracts, gateway and worker together from the repository root, run `go test -race ./contracts/... ./services/irc-gateway/... ./services/ai-worker/...`.

## Owner browser-game pilot

Mention Lolo in a joined IRC channel and describe the playable game you want.
For example, “Lolo, make a two-player memory game we can play on one keyboard. Use Preact.”
The model can use the owner-only game tool to queue a build and return its task
number. Ask naturally about that number or your latest game in the same channel.
Ordinary IRC questions continue while the build runs. Lolo posts the verified
Botbin link when it is ready. Anyone with the unlisted link can play for 24 hours. If you lose the link, ask for it in the channel where Lolo posted the game.

The game worker authors with GPT-6.2 Sol at high reasoning through the locally
signed-in Codex CLI. Ask for a simple game that fits in one build. Codex chooses
the controls, renderer and framework, or follows your framework preference.
It can use browser APIs directly, bundle versioned npm libraries or use the
viewer’s Phaser global. For a larger production, choose a smaller playable
version first. The publisher accepts up to 256 KiB of bundled game script,
64 KiB each of markup and CSS, and 8 MiB for the whole game bundle.
The owner can reference earlier channel artwork in a game request. Lolo snapshots up to four selected PNG, JPEG or GIF files (2 MiB combined) with the queued job. Botbin embeds the originals, and the browser check exercises their use during play.

When the publisher or browser finds a problem in a game, Codex receives the
failed check and repairs the same files. This repeats until the checks pass,
with no fixed number of repairs or overall build timer.
The worker exercises the game’s declared player inputs in Chrome and checks that the final action changes gameplay. A game can be silent, supply its own audio or use Scrimshaw music. The worker can generate up to four ElevenLabs
effects per game. Missing effects use local synthesis. Ask for a Suno soundtrack
in your request to use Suno with Scrimshaw as the fallback.

Up to four game builds can wait per network. Workers sharing the local game scratch directory serialize builds with a file lock.

Enable the pilot with `LOLO_GAME_JOBS=1` in the gateway environment. Configure
build-time HTTPS access to esm.sh for npm imports. Set up the worker's private `game-worker.env` with absolute `LOLO_GAME_CODEX`,
`LOLO_GAME_CHROME`, and `LOLO_GAME_NODE` paths and an optional
`ELEVENLABS_API_KEY`. The Codex CLI needs a local ChatGPT login. The worker
uses its existing Botbin publisher credentials. Lolo’s normal model routing
interprets the IRC request. Codex handles the longer build through the local
ChatGPT login.
