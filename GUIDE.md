# DistantGaze — user guide

Local, cross-platform server development workspace for Ubuntu and Debian, using SSH/SFTP with an optional server agent.

**First public release (unsigned).** Native platform acceptance and release signing are pending.

Licensed under the [Apache License 2.0](LICENSE).

[Русский](GUIDE.ru.md) · [Project overview](README.md)

## Start here

Use windows-amd64 for Windows x64, darwin-amd64 for Intel Macs, darwin-arm64
for Apple Silicon and linux-amd64 or linux-arm64 for Linux. Compare the archive
digest with a trusted SHA256SUMS before extraction. A checksum alone cannot
authenticate an unsigned download. Follow OS security warnings.

Extract a fresh unsigned development bundle. Launch Start.exe on Windows,
Start.app on macOS, or Start on Linux (executable permission and xdg-open
required). Keep app/ beside the launcher. Choose system storage or portable
app/data on a private local disk. On Linux without Zenity or KDialog use
a terminal or pass `-storage system` or `-storage portable`. These options select
separate databases and do not move existing data. Reopen Start to sign in again.
Closing a tab leaves Core running. Use Settings → Stop Core to quit.

Double-click the launcher to start the local Core and open your default
browser. Client packages include the UI and require no Go, Node, Python or
Docker installation. The server needs OpenSSH, a user account and SFTP for file
operations. Access follows that account's permissions. Settings controls theme,
language, scaling and notifications.

## Connect

Create a profile or select an SSH config file to preview explicit Host entries.
Test the connection and verify the SHA-256 fingerprint independently before
trusting a server. A changed key blocks login. Disconnect before resetting
trust. A connection probes SFTP and basic system capabilities. The explorer and
interactive terminals use separate SSH channels. No server agent is required. If the numeric SSH UID cannot be verified, only read-only Explorer navigation is available; protected documents, drafts, terminals, workspace restoration and remote mutations require a verified identity.

## Files and terminals

Use the context menu for file actions. Delete moves items to a private trash
directory in the remote home when a same-filesystem rename is possible.
Permanent removal has a separate confirmation and bounded directory traversal.
Undo checks contents before reversal. External writes can still race an SFTP
operation. Refresh after an interrupted operation before retrying. Staging
directories may remain after loss of connectivity. Archive support is ZIP.

Use + to start a PTY. Select Bash integration before starting a terminal to
enable the Readline directory switch. It uses a temporary private directory
in the remote home, Bash and readable Linux procfs. If the shell cannot be
confirmed idle, a new terminal opens. Closing a tab or losing the SSH link
ends its PTY. Choose tmux explicitly for persistent remote processes.
Activity records protocol operations and opaque path references, not terminal
input. FFmpeg is optional for thumbnails. Previews are limited to 25 MiB. Large downloads stream to a browser file picker
when available, or through an authenticated, single-use native browser
attachment (including Safari).

## Editor and Git

Double-click a text file or choose Editor from the context menu. Monaco keeps
one buffer per verified SSH resource. Save compares a content version; Save As
never silently replaces an existing file. External changes require review.
UTF-8 and BOM-marked UTF-16 are supported up to 8 MiB; binary or unsupported
text is available through Preview/Download. Existing-file replacement needs
the server's system Python 3 metadata probe and refuses ACLs, extended
attributes or hard links rather than losing them. Save As is still available.
Optional encrypted drafts require an unlocked vault; active buffers survive
an SSH disconnect. A Core restart requires reconnection and vault unlock
before protected recovery.

Git uses the selected SSH account's actual Git executable and repository
identity. Follow selects the containing worktree; Pin keeps a chosen repo.
The Git tool provides Changes, History, Graph, Branches, Stashes, Remotes/Tags
and conflict operations. Review the current diff and confirm executable or
destructive Git actions. Branch switching is clean-worktree only: commit or
stash first. Read probes suppress external diff, signing verification and
fsmonitor, and refuse executable filter configuration. Nested submodule state
is conservative: parent destructive operations are blocked until handled
separately. Bare repositories have history but no editable worktree.

Mutation versions include Git refs, index, effective configuration and tracked
file bytes (bounded to 2,048 paths, 16 MiB per file and 64 MiB total). A larger
or inaccessible worktree may display status but refuse mutation. Requests
within this Core serialize per Git common directory; an independent terminal,
Core or SSH client can still race the final Git operation. Refresh and
reconcile before retrying an interrupted operation. The default pull is
fast-forward only, and force push requires an explicit expected remote SHA.

GitHub is optional. The Remotes/Tags panel can verify a classic or fine-grained
personal access token (PAT) over HTTPS to api.github.com, storing it only in the
local encrypted vault. Browse authorized repos and PRs, explicitly create a
private-by-default repository or PR, then add a Git remote and push separately.
The Core never forwards that token to SSH/Git. Remote clone/push require the
server account's own access; credential helpers, arbitrary transport protocols,
URL rewrites and automatic agent forwarding are not used by the adapter.
Removing the local token is not server-side revocation; follow the GitHub token
settings link to revoke it. OAuth device sign-in is not configured in this
development build; the PAT fallback is optional. Real GitHub account tests
require a separately authorized test account.

## Language tools and Docker

Turn on **Spell RU/EN** for local dictionary checks. Large documents are
sampled and the marker list is capped at 200. Enable language services only
for trusted projects. An LSP runs as your SSH user and receives document
contents, including unsaved edits. Install the required server executable in
a supported system directory such as /usr/bin or /usr/local/bin. Options include
Pyright, typescript-language-server, gopls, clangd, rust-analyzer, the VS Code
HTML/CSS/JSON servers, yaml-language-server and bash-language-server.

Open **＋ Docker**, select an accessible Unix socket context and optionally a
Compose project. The tool manages containers, images, networks and volumes,
with separate Exec, logs and statistics. The server needs a Docker Engine
accessible to the SSH account and the Docker CLI. Compose operations also
require the trusted Compose plugin. Prefer rootless Docker. Access to a shared
privileged daemon can grant host-level control. Review resource lists before
confirming changes. If a write result is unknown, inspect daemon state before
unlocking writes. Canceling a client does not prove a daemon build stopped.

## Remote Chromium

Open **＋ Chrome** within a connected workspace, create or select a profile,
then start the remote browser. Chromium runs on the SSH server, not on the
local machine. The canvas uses bundled noVNC 1.7.0 (no CDN). Keyboard capture,
fit, resolution, fullscreen and explicit clipboard controls are in the tab.
Closing or detaching the tab leaves the owned browser running; reconnect to
it from another authorized connection to the same SSH user. Stop terminates
only that managed session and preserves its profile. Purging a stopped profile
requires separate confirmation.

The supported agentless Linux adapter requires an unprivileged user, systemd
user manager with D-Bus and working cgroup v2 memory/CPU controllers,
`/usr/bin/python3` (3.9+), `/usr/lib/chromium/chromium`, Xtigervnc with private
Unix socket support, xauth, xrandr, xprintidle and system libX11; xclip enables explicit
clipboard reads and writes. Chromium's renderer sandbox must be demonstrably active.
The browser uses a private desktop runtime without shared D-Bus portals or
system desktop integration; file dialogs use Chromium's own fallback. This
prevents Chromium from migrating into an uncapped desktop app scope.
No system package installation, sudo, Docker, external graphic port or remote
debugging server is used by DistantGaze. Other distro/browser layouts are
not silently substituted; the tab reports missing prerequisites.

One managed browser is allowed per Linux UID; 512–2048 MiB RAM and 1–2 CPU
are enforced in a user-systemd cgroup (default 2048 MiB/2 CPU). The application
cannot guarantee a combined server-wide quota without a coordinator and
shows this explicitly. The independent worker stops after 30 minutes without
X input; the tab warns in the final two minutes. If a launch was interrupted
after the startup acceptance boundary, refresh status before retrying.

The private remote `~/.distantgaze-browser/` directory contains separate
profiles and the user's default downloads directory. **Downloads** opens it
in the existing explorer. No profile, cookies, or website credentials are
automatically copied locally or logged. A user can still explicitly choose
another download destination permitted by their SSH account. Isolation is
Linux account/UID permissions plus Chromium's own renderer sandbox; server
administrators and processes running as that same UID are not a separate
confidentiality boundary.

## Local data and recovery

Unlock the vault before choosing to remember credentials. System mode uses
Keychain, Windows Credential Manager or Linux Secret Service. In portable mode the first unlock creates a master
password. Losing it prevents recovery. Leave storage disabled to enter
credentials on demand. Only enable automatic login on a trusted device.

System data lives in DistantGaze under %LOCALAPPDATA% on Windows,
~/Library/Application Support on macOS, or $XDG_DATA_HOME (default
~/.local/share) on Linux. Portable data lives in app/data. SQLite stores
profiles, paths, workspace state and activity. The vault protects secrets
and drafts. Protect the whole directory and backups from other users.

Before updating, stop Core, save unsaved work and back up the entire closed
data directory and app/storage. Extract the new build separately. Choose the
same mode and, for portable storage, restore app/data before launch. To roll
back, stop Core, set aside the upgraded directory and restore the old binary
and matching complete backup. Keep the original OS keyring or portable master
password. Switching storage modes omits vault contents including encrypted
drafts. Never open upgraded data with an older binary.

### Development

Go 1.27.5, Node 24.19.0 and npm 11.17.0. Run from the repository root.
Build the embedded UI before Go commands. No standalone dev HTTP server.

```sh
go mod download
npm --prefix frontend ci --ignore-scripts
npm --prefix frontend run generate
npm --prefix frontend run build
go run ./core/cmd/distantgaze -storage system
```

Use `make lint test` or run `go vet ./...`, `go test ./...`,
`npm --prefix frontend run typecheck` and `npm --prefix frontend test`.
Run `node packaging/package.mjs` after the UI build for a native bundle,
archive and SHA256SUMS under dist/. Use `make candidates` from a clean
checkout for all five clients and both unsigned agent architectures. Each
output directory is single-use. The manifest records commit, tool versions,
lock hashes, artifact hashes and pending native gates. CycloneDX inventories
cover Go modules and frontend runtime dependencies. Cross-builds do not
establish native compatibility. Never redistribute a used portable directory.

### Offline storage switch

Stop Core, then run the packaged executable with `-migrate-to portable` or
`-migrate-to system` and confirm. On macOS use `app/DistantGazeCore`.
Use a writable bundle with an existing app/storage selection and a fresh
destination. The old database remains the backup. The destination requires
fresh credentials. If the switch fails the original selection remains in
effect. Reopen with `-storage system` or `-storage portable` to access the
retained original explicitly. Both copies contain private profile information.

## Synchronization and logs

SSH polling periodically refreshes visible resources. Docker events and the
[optional signed Linux agent](AGENT.md) can accelerate updates. In Agent,
review the target, version and hash before installation. Unsigned clients
without a trusted bundle keep polling. Check state after interruptions.
Changes between polls may be missed. Resolve conflicting editor buffers before saving.

Logs shows local actions grouped by session start date. Two hours without
user activity start a new session on the next action. Retention is 14 days
after sessions and pending work finish. Terminal input is not recorded.
Other-user audit requires a configured administrator feed, reader access
and explicit consent. Filesystem events alone cannot identify the writer.
Disabling viewing does not stop the independent collector.

There is no required cloud service. Optional GitHub requests, remote
processes and sites opened in Chromium have their own network access.
Report suspected security issues privately to the maintainer. Include the
commit and sanitized reproduction steps. Omit credentials, paths containing
personal data, logs and browser profiles.

## Monitoring, forwards and workspace continuity

Monitor uses actual Linux `/proc`, filesystem `statvfs` and readable thermal
sensors under the connected SSH identity. CPU/network rates need two samples;
unavailable or inaccessible counters are not shown as zero. Group/ACL-only
mount access is conservatively unavailable when permission is not established.
The chart is a bounded session history, not a remote monitoring daemon.

Tunnels bind only IPv4 `127.0.0.1`; select an explicit remote host and port,
confirm, then open the optional HTTP(S) link using **localhost**. Do not
substitute the Core's `127.0.0.1` hostname in the same browser: cookies are not
port-scoped. The forwarded raw socket is accessible to local processes and
uses the remote service's own authentication (the service may receive its
localhost cookies). Nothing opens automatically, no credentials are forwarded,
and no public/reverse/SOCKS listener is created. Stopping closes the local
listener and clients, not the remote service process. Disconnect never restores
forwards automatically.

Transfers are queued per verified connection account; 1–4 streams can be
admitted (default 2), FIFO by actual request admission. Upload writes remain
serialized to protect collision/history state. Progress counts acknowledged
or written bytes and records SHA-256. A native download receipt confirms bytes
delivered, not the browser's final on-disk save. Retry is explicit, checks the
current source version/destination, and requires separate overwrite confirmation.
The version describes metadata, not a guarantee of unchanged same-size,
same-timestamp content; a retry recalculates SHA-256. Byte-position resume and
automatic cross-server transfers are unavailable. Unknown outcomes need
reconciliation; restart pauses queued tasks and never replays active transfers.
The local source must be selected again when it is not retained by the browser.
Remote OpenSSH channel limits may reject concurrent requests; use fewer streams.

The command palette (Ctrl/Command+Shift+P or Commands) invokes the same typed
workspace actions and confirmations; terminal, editor and remote-browser
shortcuts remain their own. Density and reduced motion are in Settings.
The saved workspace remembers ordered server tabs, view/split, selected tools,
editor paths/cursors, encrypted-draft references and inert terminal descriptors.
Restore after verified reconnection is explicit. No saved shell command, browser
session grant, password or document content is included; terminal/browser starts
require their normal explicit actions. Declining restoration retains the previous
snapshot until Save workspace is explicitly selected. Protected drafts remain
in the vault and are recovered separately, without replacing an open buffer.

### Memory limits for remote files

The pinned SFTP client accumulates a directory listing before application limits apply. The ZIP reader allocates central directory metadata before the entry count check. Avoid opening untrusted, exceptionally large directories or archives until these allocation limits are enforced earlier. Peak memory use has not been measured.

GitHub re-verification compares the credential, login, available numeric account ID and reported OAuth scope set. Legacy vault records require re-verification. Missing or empty scope evidence and fine-grained tokens cause a new grant on each verification, hiding previous receipts. The user endpoint cannot reveal all repository permissions or detect every permission change. Check remote outcomes before retrying.
