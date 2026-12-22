# Install Lolo on Linux

Download the package for your machine from the [Lolo 8.3.0 release](https://github.com/mathisen99/Lolo/releases/tag/v8.3.0). Run the install command from the directory where you saved it. The package includes the IRC gateway, AI worker, local dashboard and Suno login helper. You don’t need Go.

| System | Install |
| --- | --- |
| Arch Linux, x86-64 | `sudo pacman -U ./lolo-8.3.0-1-x86_64.pkg.tar.zst` |
| Debian or Ubuntu, Intel/AMD 64-bit | `sudo apt install ./lolo_8.3.0-1_amd64.deb` |
| Debian or Ubuntu, ARM 64-bit | `sudo apt install ./lolo_8.3.0-1_arm64.deb` |

On Debian or Ubuntu, `dpkg --print-architecture` tells you which file to pick. To check a download, save `SHA256SUMS` from the same release alongside the package and run `sha256sum --ignore-missing -c SHA256SUMS`. Your package should say `OK`.

## Choose a channel and add your keys

Run these commands as the Unix user that will run Lolo. On a fresh install, copy the two example files into that user’s private config directory.

```sh
install -d -m 700 ~/.config/lolo
test -e ~/.config/lolo/gateway.env || install -m 600 /usr/share/lolo/examples/gateway.env ~/.config/lolo/gateway.env
test -e ~/.config/lolo/worker.env || install -m 600 /usr/share/lolo/examples/worker.env ~/.config/lolo/worker.env
```

- In `gateway.env`, set `IRC_INITIAL_CHANNEL` to a channel you operate, such as `#your-channel`. The default network is Libera.Chat. Set `IRC_NICK` to the nick you want. If it’s registered, fill in `IRC_SASL_USERNAME` and `IRC_SASL_PASSWORD`.
- In `worker.env`, set `OPENAI_API_KEY` and `BOTBIN_TOKEN`. The worker needs both to start. Request a Botbin token with `paste:write` and wait for admin approval. [OpenAI API keys](https://platform.openai.com/api-keys) · [Botbin dashboard](https://botbin.net/dashboard)
- Add `YOUTUBE_API_KEY` for YouTube search, details and comments. For Browserbase rendering, screenshots, PDFs and revision previews, set `BROWSERBASE_API_KEY`. For interactive pages, playable scores or browser games, ask a Botbin admin to enable those publishing features for the account that owns your upload token and issue its `BOTBIN_PAGE_KEY`. [All credentials and worker settings](https://github.com/mathisen99/Lolo#api-keys-and-worker-settings)

## Start Lolo

In a login session with systemd, run the following as the same user. Starting the gateway also starts its worker.

```sh
systemctl --user daemon-reload
systemctl --user enable --now lolo-gateway.service
journalctl --user -u lolo-gateway -u lolo-worker -n 30
```

When the bot joins your channel, try `Lolo, who is here?` using the nick that joined. To keep it running after logout on a server, an administrator can enable lingering for that Unix account with `sudo loginctl enable-linger "$USER"`.

For the dashboard, run `systemctl --user enable --now lolo-dashboard.service` and open [the local dashboard](http://127.0.0.1:8787) on the same machine. On a remote host you can forward that loopback port over SSH. By default Lolo keeps its database and owner claim in `~/.local/state/lolo/`. To use a custom state directory, set the same `LOLO_STATE_DIR` in `gateway.env` and the optional `~/.config/lolo/dashboard.env`. [Claim the owner](https://github.com/mathisen99/Lolo/blob/v8.3.0/docs/operator-guide.md#claim-the-owner-and-manage-users)

Without a systemd user manager, export the worker settings in one terminal and run `lolo-worker`. In another terminal, export the gateway settings and run `lolo-gateway`. Run `lolo-dashboard` in a third terminal if you want it. The optional Python sandbox requires systemd, cgroup v2 and bubblewrap.

## Optional tools

- **Python.** Install bubblewrap and your distro’s Python 3 venv support (`python3-venv` on Debian/Ubuntu). As the bot user, run `python3 -m venv --without-pip ~/.local/share/lolo/venv` to enable standard-library calculations. The packaged worker looks there by default. For the scientific libraries, use a compatible system Python and the lock file at `/usr/share/lolo/python/requirements.txt`. [Python setup and limits](https://github.com/mathisen99/Lolo/blob/v8.3.0/docs/operator-guide.md#images-documents-and-python)
- **Music.** Run `lolo-suno` as the bot user to connect a Suno account. The login completes through a browser on the worker machine. For MP3s and game soundtracks, install FFmpeg in `/usr/bin` or `/bin`. Rebuild the optional downloader from this release and make sure an older copy does not take precedence on the service’s `PATH`. To build the bundled source, install a current Rust toolchain with Cargo and a C compiler, then run this as the bot user.

  ```sh
  cargo install --locked --path /usr/share/lolo/suno-downloader --root "$HOME/.local" --target-dir "$HOME/.cache/lolo/suno-build"
  "$HOME/.local/bin/suno-downloader" --version
  ```

  For Botbin MP3 uploads, set `BOTBIN_TOKEN` in the worker environment and install the `botbin` CLI on the service’s `PATH` or in `~/.local/bin`. If hosting fails, Lolo can still share a Suno link.

## Upgrade or remove Lolo

Version 8.3.0 keeps existing owner claims and adds a song reservation table and indexes at startup. Owners must sign in to IRC services. If your account differs from your nick, set `IRC_OWNER_ACCOUNT` in the gateway environment. Review the [security and usage limits](https://github.com/mathisen99/Lolo/blob/v8.3.0/docs/security.md) before upgrading. Install the newer package with the same package manager, keep your existing config files, then run `systemctl --user daemon-reload` and `systemctl --user restart lolo-worker lolo-gateway`. Restart the dashboard too if you use it. When downgrading, check the release notes for database compatibility.

To remove Lolo, stop its services first with `systemctl --user disable --now lolo-dashboard lolo-gateway lolo-worker`, then use `sudo pacman -R lolo` or `sudo apt remove lolo`. Your settings and channel history stay in your home directory.
