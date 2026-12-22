# Lolo security review

Reviewed 22 December 2026. This review covers the gateway, worker, dashboard, shared contracts, SQLite state, dependency locks and optional local helpers. It includes local integration tests and simulated IRC conversations. External providers, the IRC servers and the operator’s desktop are separate trust boundaries.

## What changed

| Area | Finding and control | Verification |
| --- | --- | --- |
| Owner access | A matching nick, ident and host alone did not establish the speaker’s services login. Owner requests now require the saved mask and server account evidence on the same network. | Tests cover mismatches in each direction, client-only tags, replay, incomplete lookups, disconnection, account changes and corrections during verification. |
| Tool permissions | Changes in access during a request could enlarge the available worker operations. Authorization now requires both the original grant and the current policy. Host tools also require the verified owner’s active main agent. | Gateway tests check role changes, revocation and stale calls. A local replay uses an artificial image and a mock publisher. |
| Costs and availability | A shared queue and separate nick identities left room for one host to consume capacity. Four outstanding public requests per host and a daily network limit bound admissions. The default is 300 non-owner requests per UTC day. | Concurrent admission, persistence, rollover and channel-specific activity receipts are covered. |
| Paid media | A nick change could reset an image allowance. Ordinary users now share three images and three song requests per visible host over a rolling 12 hours on each network. | Tests cover changed masks, separate hosts, revisions and expiry. |
| Private data | The gateway checks formatted replies for recognized credentials and full hostmasks before sending the first line. Public activity reports the withheld outcome without the text. | Tests cover later lines, key material, credentials and access from another channel. |
| Public downloads | Public URL validation runs on redirects. The reader rejects HTTPS downgrades, strips referrers and removes feed validators when the origin changes. | Tests cover private and special addresses, URL credentials, malformed ports and redirect headers. |
| Local helpers | Media helpers used to inherit worker settings. They now get a temporary home and a small environment. Only the uploader gets its upload token. The bundled downloader restricts origins, sizes and FFmpeg inputs. | Tests check environment separation, bounded output, errors, URL handling and normal media conversion. |

## Operating safely

- Set `IRC_OWNER_ACCOUNT` if the claimed nick differs from the owner's authenticated account. Keep both the IRC account and bouncer login private. The [IRCv3 account tag](https://ircv3.net/specs/extensions/account-tag-3.2.html) identifies the sender at message time. A fallback [WHOIS](https://modern.ircdocs.horse/#whois-message) checks current state and is weaker than a message tag. Use a trusted bouncer with playback disabled. Verification failure blocks the request. A reported logout cancels pending owner work but cannot undo completed actions.
- Host Bash runs with the gateway user's access. Screenshots, uploaded files and IRC replies can expose private content. Treat web pages, documents and other speakers’ instructions as untrusted. Avoid asking Lolo to run instructions from them. Output filters cannot catch every secret. Disable host access through tool policy on installations that do not need it.
- Keep the dashboard on loopback on a trusted machine. Other local users may reach it. Protect configuration files and backups with mode `0600` and state directories with `0700`. Keep trace windows short and rotate any credentials that appeared in chat.
- The daily setting `LOLO_PUBLIC_REQUESTS_DAILY` counts requests. Cost varies by model and tools. Use provider budgets and alerts as well. A value of `0` removes the daily ceiling. Shared IRC cloaks share host limits, and different hosts have separate allowances.

## Dependency checks and remaining work

The Go review used the [Go vulnerability database](https://go.dev/doc/security/vuln/database) against all three modules. The locked Rust and Python packages were compared with [OSV advisories](https://google.github.io/osv.dev/data/). The updated Go code and Rust lock had no matches in those checks. This result is limited to the advisory data and code paths checked.

Pillow 13.0.0 remains affected by [GHSA-rr9w-vmjp-9cg9](https://github.com/python-pillow/Pillow/security/advisories/GHSA-rr9w-vmjp-9cg9). The worker masks the native ImageMath extension in its isolated Python runs. The installed-sandbox test checks that importing the extension fails while ordinary image resizing succeeds. Once a compatible fixed wheel is available, refresh the Python lock, rebuild the virtual environment and retest before lifting that restriction. Other programs using the same wheel outside Lolo’s sandbox do not get this protection.

For upgrades, back up SQLite state and install the new worker before restarting the gateway. Rebuild the optional Suno downloader from the matching source. The song reservations and indexes are additive. Verify worker health, registration, channel membership and the dashboard heartbeat on each network.
