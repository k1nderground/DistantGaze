# DistantGaze Foundation

The native bundle includes Go (BSD-3-Clause), gofrs/flock (BSD-3-Clause),
Gorilla WebSocket (BSD-2-Clause), modernc.org/sqlite (BSD-3-Clause) with
SQLite (public domain), React, React DOM and Scheduler (MIT).
The packaging script collects license and notice files from the local Go
toolchain, resolved Go modules and frontend runtime packages in app/licenses.
Development tools include TypeScript (Apache-2.0) and Vite (MIT).
This pre-alpha package is unsigned. A full distribution license audit is pending.

Windows access control uses golang.org/x/sys (BSD-3-Clause).

SSH, agent and Argon2id use golang.org/x/crypto (BSD-3-Clause). SFTP uses
github.com/pkg/sftp (BSD-2-Clause) and github.com/kr/fs (BSD-3-Clause).
System vault integration uses github.com/zalando/go-keyring (MIT), wincred,
godbus/dbus and shellescape. See bundled module license files.
Windows OpenSSH agent pipe access uses Microsoft go-winio (MIT).

Interactive terminals use @xterm/xterm 6.0.0, addon-fit 0.11.0 and addon-search
0.16.0 (MIT). The build adds CSP nonces to xterm style elements.
Streaming SHA-256 verification uses @noble/hashes 2.0.1 (MIT).

Monaco Editor 0.58.0 (MIT), bundled browser editor and local language workers.
