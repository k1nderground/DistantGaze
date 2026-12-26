# DistantGaze

Local, cross-platform server development workspace for Ubuntu and Debian, using SSH/SFTP with an optional server agent.

**Development status:** private, pre-alpha. The application is not yet a release.

Licensed under the [Apache License 2.0](LICENSE).

## Local foundation

[Русский](README.ru.md)

Create a profile or select an SSH config file to preview explicit Host entries.
Test the connection and verify the SHA-256 fingerprint independently before
trusting a server. A changed key blocks login. Disconnect before resetting
trust. A connection probes SFTP and basic system capabilities. There is no
file manager or terminal yet. No server agent is required.

Unlock the vault before choosing to remember credentials. System mode uses
the OS credential store. In portable mode the first unlock creates a master
password. Losing it prevents recovery. Leave storage disabled to enter
credentials on demand. Only enable automatic login on a trusted device.

Extract a fresh unsigned development bundle. Launch Start.exe on Windows,
Start.app on macOS, or Start on Linux (executable permission and xdg-open
required). Keep app/ beside the launcher. Choose system storage or portable
app/data on a private local disk. On Linux without Zenity or KDialog use
a terminal or pass `-storage system` or `-storage portable`. These options select
separate databases and do not move existing data. Reopen Start to sign in again.
Closing a tab leaves Core running. Use Settings → Stop Core to quit.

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
archive and SHA-256 file under dist/. Never redistribute a used portable directory.

### Offline storage switch

Stop Core, then run the packaged executable with `-migrate-to portable` or
`-migrate-to system` and confirm. On macOS use `app/DistantGazeCore`.
Use a writable bundle with an existing app/storage selection and a fresh
destination. The old database remains the backup. The destination requires
fresh credentials. If the switch fails the original selection remains in
effect. Reopen with `-storage system` or `-storage portable` to access the
retained original explicitly. Both copies contain private profile information.
