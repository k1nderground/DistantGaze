<p align="center"><img src="site/assets/banner.svg" width="100%" alt="DistantGaze"></p>

<p align="center"><strong>Your remote server, in one local workspace.</strong><br>SSH/SFTP explorer, terminals, code editor, Git, Docker and Linux server tools.</p>

<p align="center">
<a href="https://github.com/k1nderground/DistantGaze/releases/latest"><img src="site/assets/download-en.svg" alt="Download DistantGaze"></a>
<a href="https://k1nderground.github.io/DistantGaze/"><img src="site/assets/website-en.svg" alt="Project website"></a>
<a href="https://t.me/cardboardrockets"><img src="site/assets/community-en.svg" alt="Cardboard Rockets community"></a>
</p>
<p align="center"><code>v0.1.0</code> · First public release · Unsigned · <a href="LICENSE">Apache-2.0</a> · <a href="README.ru.md">Русский</a></p>

<p align="center"><a href="site/assets/workspace-git.png"><img src="site/assets/workspace-git.png" width="100%" alt="Actual DistantGaze workspace with the remote file explorer, staged Git changes and terminal panel"></a></p>
<p align="center"><em>Actual DistantGaze session: a synthetic Debian SSH workspace with a staged file and its Git diff. Product revision 26896f5; no mockups or real server data.</em></p>

<p align="center"><a href="#quick-start">Quick start</a> · <a href="#workflows">Workflows</a> · <a href="#release-boundaries">Release boundaries</a> · <a href="GUIDE.md">Full guide</a></p>

## What is DistantGaze?

A desktop-oriented development and administration workspace for Ubuntu and Debian servers. The local Go Core opens a browser UI and connects through your SSH account. Keep files, terminal sessions, code, Git and server tools in a single working layout, with separate server tabs and independent tool instances. The server agent is **optional**; ordinary SSH/SFTP works without it or a hosted service.

## Quick start

1. **Download.** Choose the archive for your system from the [latest release](https://github.com/k1nderground/DistantGaze/releases/latest). Compare its SHA-256 with a trusted copy of `SHA256SUMS`; a checksum is not a signature.
2. **Open.** Extract the whole directory and run the launcher below. Keep `app/` beside it. The launcher opens the local Core in your default browser. Choose system or private portable storage.
3. **Connect.** Add a server profile or preview an SSH config, verify the host fingerprint independently, then open the workspace. Your SSH user's permissions and the server's installed tools determine what is available.

| Client target | Archive | Launcher |
| :-- | :-- | :-- |
| Windows x64 | `DistantGaze-windows-amd64.zip` | `Start.exe` |
| macOS Intel | `DistantGaze-darwin-amd64.zip` | `Start.app` |
| macOS Apple Silicon | `DistantGaze-darwin-arm64.zip` | `Start.app` |
| Linux x86-64 | `DistantGaze-linux-amd64.tar.gz` | `Start` |
| Linux ARM64 | `DistantGaze-linux-arm64.tar.gz` | `Start` |

> [!IMPORTANT]
> This is the first public release; its binaries are unsigned. A target archive is not proof of native compatibility. Signing, notarization and the complete native platform/browser/credential-store acceptance matrix remain open. Respect OS security warnings; do not disable protections to run it. Linux requires executable permission and `xdg-open`.

The client includes its UI, with no Go, Node, Python or Docker runtime installation required on your workstation. The server needs OpenSSH, SFTP and a permitted account. See the [full startup, storage and recovery guide](GUIDE.md). Closing the browser tab leaves Core running; select **Settings → Stop Core** to exit.

## Workflows

| Tool | What you can do |
| :-- | :-- |
| Explorer / transfers | Navigate, manage files, queue uploads/downloads with hashes, preview supported files and ZIP archives. |
| Terminal | Explicit SSH PTY sessions, split layout, search, optional Bash integration or tmux. |
| Editor / language tools | Monaco, version-aware saving, local RU/EN spellcheck, optional encrypted drafts and explicitly enabled remote LSP. |
| Git / GitHub | Actual Git repositories over SSH; Changes, diff, History, Graph, branches, stashes and selected mutations with confirmation. Optional local-vault PAT for GitHub metadata and PRs. |
| Docker / Chromium | Manage accessible Docker resources and Compose; explicit Exec, logs and stats. Remote Chromium uses a private, bounded Linux runtime when prerequisites are met. |
| Monitor / tunnels / continuity | Real server metrics, confirmed loopback-only forwards, receipt history, command palette and explicit workspace restoration. |

<table><tr><td width="54%"><a href="site/assets/monitor-dark.png"><img src="site/assets/monitor-dark.png" width="100%" alt="Dark server monitor showing real RAM and mounted filesystem measurements"></a><br><em>Live monitoring: unavailable values stay unavailable.</em></td><td width="46%"><a href="site/assets/terminal-narrow.png"><img src="site/assets/terminal-narrow.png" width="100%" alt="Narrow actual terminal displaying marker output from the synthetic SSH server"></a><br><em>Live SSH terminal in a narrow layout.</em></td></tr></table>

The screenshots are actual isolated synthetic sessions. Light/dark, Russian/English, scale and density are adjustable. The product uses the remote user's tools and access, not an unrestricted administrator account.

## Release boundaries

- **Trust:** verify the SSH host and numeric user identity. Without verified UID, only read-only Explorer navigation is available. Remote operations require actual access; unknown results must be reconciled, not automatically repeated.
- **Optional tools:** Docker, Compose, LSP and remote Chromium require appropriate remote prerequisites. The Chromium adapter supports specific unprivileged Linux configurations; no automatic installation or privileged fallback. Real GitHub account verification is not claimed.
- **Agent:** the default unsigned package uses SSH polling. Agent install/adoption requires a trusted signed bundle; never install raw unsigned agent binaries as trusted agents. See [Agent guide](AGENT.md).
- **Local data:** system or portable storage; optional encrypted vault/drafts. Keep the whole data directory private and make backups before upgrading. No required cloud account. Credentials are not forwarded to Git/SSH by the GitHub adapter.
- **Validation:** isolated Linux ARM64 Core/Chromium, synthetic OpenSSH workflows, dark/light and keyboard/PTY behavior have been exercised on product revision `26896f5`. This is not a guarantee of native operation on every listed OS or production readiness. See each release's manifest and notes.

## Documentation

- [Full English guide](GUIDE.md) / [Руководство на русском](GUIDE.ru.md): remote prerequisites, files and terminals, Git, Docker, Chromium, security boundaries, migrations, limits and development commands.
- [Optional Linux agent and audit](AGENT.md).
- [Security reporting](SECURITY.md) and [third-party notices](THIRD_PARTY_NOTICES.md).

## Community

This is a personal repository. Discuss usage and share feedback with the [Cardboard Rockets community](https://t.me/cardboardrockets); use [GitHub Issues](https://github.com/k1nderground/DistantGaze/issues) for reproducible non-sensitive defects or feature requests. Report security issues privately as described in [SECURITY.md](SECURITY.md), not in public threads.

Source and documentation are available under the [Apache License 2.0](LICENSE). Third-party components retain their own licenses.
