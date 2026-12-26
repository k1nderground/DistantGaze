# DistantGaze

Local, cross-platform server development workspace for Ubuntu and Debian, using SSH/SFTP with an optional server agent.

**Development status:** private, pre-alpha. The application is not yet a release.

Licensed under the [Apache License 2.0](LICENSE).

## Local foundation

[Русский](README.ru.md)

The local app stores display preferences and notifications. SSH and server tools
are unavailable at this stage. No server, account, agent or telemetry is required.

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
