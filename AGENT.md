# DistantGaze Agent · Linux amd64 / arm64

## Установка

Без агента Core опрашивает сервер по SSH. Агент ускоряет обновление открытых каталогов и Git. Он работает от имени обычного SSH-пользователя до закрытия канала, без службы и открытых портов. В настройках подключения откройте «Агент», сравните версию, архитектуру, путь и SHA-256 с доверенным релизом и подтвердите установку. Для обновления используйте ту же вкладку. Откат переключает на предыдущий проверенный файл. «Остановить» возвращает опрос по SSH. «Удалить» удаляет текущую и предыдущую зарегистрированные версии. Старые копии после нескольких обновлений могут остаться в каталоге.

Для ручной установки используйте только подписанный комплект из доверенной сборки Core.

1. На сервере выполните `uname -m`. Для x86_64 выберите amd64, для aarch64 — arm64. Сверьте SHA-256 файла из `app/agent` с проверенным манифестом. 
2. От имени пользователя подключения создайте в домашней директории новый каталог `.distantgaze-agent` с правами 0700. Если он существует, убедитесь в его владельце и правах. Не используйте символьные ссылки.
3. Через SFTP поместите туда бинарный файл под именем `agent-<sha256>` с полным хешем в нижнем регистре и правами 0700. Не заменяйте существующий файл. Проверьте сумму на сервере через `sha256sum`.
4. Обновите статус в Core, выберите «Подключить установленный агент» и подтвердите параметры. Core проверит подпись локального манифеста, хеш удалённого файла и версию протокола. При отсутствии доверенного комплекта продолжайте работу через SSH.

## Manual installation

SSH polling works without the agent. Use only a trusted Core release with a signed Linux bundle. Match `uname -m` to amd64 (x86_64) or arm64 (aarch64). Check the digest in the verified manifest. As the SSH account, create a private directory `~/.distantgaze-agent` with mode 0700. Use SFTP to copy the matching executable from `app/agent` as `agent-<sha256>` using the full lowercase digest. Set mode 0700, verify ownership and run `sha256sum` on the copy. Avoid symlinks and existing files. In Agent, refresh status, choose Adopt verified installation and confirm the preview. The process uses SSH stdio and exits on disconnect. Update replaces the active version after negotiation. Roll back selects the previous version. Stop returns to polling. Remove deletes the current and previous registered binaries. Older copies may remain.

## Release packaging

Build each target from the repository root, substituting arm64 for the second build.

```sh
mkdir -p dist/agent
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/agent/dg-agent-linux-amd64 ./core/cmd/dg-agent
```

For each binary, supply a sibling `.json` file with lowercase fields `arch`, `version` (matching the binary, initially 0.7.0), `protocol` (1), `size` in bytes and `sha256` in lowercase hex. Sign the exact manifest bytes offline with Ed25519. Place the 64 raw signature bytes in a sibling `.sig` file. Keep private keys outside the build. Provide the independently trusted public key as standard base64 of 32 raw bytes in `DG_AGENT_PUBLIC_KEY` to `node packaging/package.mjs --all --signed-agent` after building the UI in a fresh checkout. The packager verifies both sets and pins the key in Core. Both the flag and the explicit public key are required. The default build ignores ambient signing keys. Unsigned standalone binaries are for independent verification and offline signing only.

## Аудит / Administrator-managed audit

Только администратор настраивает источники и разрешает чтение. В Logs добавьте профиль по ключу политики, проверьте UID, каталог и источник. Удаление профиля отключает просмотр в Core. Сбор на сервере администратор выключает отдельно. Наблюдение за каталогом не устанавливает автора. Покрытие зависит от правил и потерь источника.

Use one dedicated non-root collector identity and one exclusive reader group per scope. The server administrator must authorize collection separately from GUI access. Build the Linux executable from `./core/cmd/dg-collector`. Provision a root-owned policy such as `/etc/distantgaze/audit/demo.json` in root-controlled directories without group or other write access. Use actual numeric UIDs for the subject, SSH reader and collector respectively.

```json
{"key":"demo","uid":2001,"reader":2002,"collector":2003,"user":"codex","directory":"/srv/demo","source":"auditd"}
```

Create `/var/lib/distantgaze-audit` under root ownership without group or other write access. Give its `demo` subdirectory to the collector with mode 2750 and a dedicated group containing only the collector and authorized reader. Use that group as the collector's primary group. Restrict its service umask to 0027. Keep the SQLite index private. Never reuse a policy key or directory for a different scope. Revoke group access and terminate existing reader sessions when revoking authorization.

Run `dg-collector demo` under supervision with stdin connected only to an administrator-filtered feed. For Linux Audit the administrator must bind the unique rule key to the precise directory, UID and approved syscalls, then deliver only matching raw SYSCALL lines. The collector relies on this mapping, checks the key and UID, and discards command arguments. It records ingestion time. For source `shell` or `agent` provide an authorized scoped adapter emitting one JSON object per line, for example `{"uid":2001,"key":"demo","action":"command","result":"OK"}`. Actions can be command or file-change, results OK or FAILED. These reports do not prove actor identity. Never pipe full system logs, shell history or terminal input. Only metadata is projected. Collection continues without Core while the service and feed are running.
