# Installing the inbound adapter on a host

The adapter is one binary. On the host it runs as three units: `serve` (the service the reader
calls, on a Unix socket), `fetch` (mail into the queue, on a timer) and `post` (answers into the
mail-in room, on a timer). The reader seat runs `reader-mcp` and reaches `serve` through the
socket. Nothing here sends mail.

## What the operator supplies

| Item | Where it goes |
|---|---|
| IMAP host name, user and password of the team's mailbox (implicit TLS) | `fetch.env` |
| The bus bundle of the **mail-in** account, as the bus issues it | `/etc/mail-adapter/mail-in.json` |

Everything else has a value below.

The commands below run as root.

## Binary

There is no release yet: build from the commit to be installed, with the Go version `go.mod`
names.

```sh
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(git rev-parse --short HEAD)" -o mail-adapter ./cmd/mail-adapter
install -m 0755 mail-adapter /usr/local/bin/mail-adapter
```

## Users and files

```sh
groupadd --system mail-adapter-queue
for part in serve fetch post; do
  useradd --system --user-group --no-create-home --shell /usr/sbin/nologin "mail-adapter-$part"
done
install -d -m 2770 -o root -g mail-adapter-queue /var/lib/mail-adapter-queue
install -d -m 0755 /etc/mail-adapter
install -m 0600 -o mail-adapter-post -g mail-adapter-post mail-in.json /etc/mail-adapter/mail-in.json
rm mail-in.json
```

Each unit has its own user, and they share the queue directory and nothing else. In a directory
its group may write, the programs make the queue's files group-writable; the directory's set-group
bit gives them the queue's group. So `fetch`, which reads hostile mail, cannot read the bus
bundle, the reader token or the budget.

It does write the queue. A compromised `fetch` can hand the reader mail it has not sanitised,
and can queue answers of its own making: `post` holds each to the reader's closed form and
defangs it, but their number is bounded by neither the reader nor the budget.

`post` takes the bundle only as a regular file (no link), owned by its own user, with no right
for group or others. It refuses a bundle whose account is not the mail-in one.

## Environment files

Each in `/etc/mail-adapter/`, owned by root, mode 0600. Each program refuses to start when it
is given a `MAIL_ADAPTER_` variable that is another's, or one is missing. Values are printable
ASCII. systemd reads these files: put a value holding spaces, `"` or backslashes in single
quotes; one holding `'` in double quotes, with a backslash before each `"`, backslash, `$` and
backtick.

`serve.env` (make the token with `openssl rand -hex 32`; the reader seat gets the same one):

```sh
MAIL_ADAPTER_INBOX_ID=team
MAIL_ADAPTER_BUDGET_PER_DAY=40
MAIL_ADAPTER_BUDGET_PER_INBOX_PER_DAY=30
MAIL_ADAPTER_BUDGET_RESERVE=5
MAIL_ADAPTER_BUDGET_STATE_FILE=/var/lib/mail-adapter-serve/budget.json
MAIL_ADAPTER_QUEUE_FILE=/var/lib/mail-adapter-queue/queue.json
MAIL_ADAPTER_QUEUE_MAX=100
MAIL_ADAPTER_SOCKET=/run/mail-adapter/service.sock
MAIL_ADAPTER_READER_TOKEN=
```

`fetch.env` (the host name and the name its certificate carries are usually the same):

```sh
MAIL_ADAPTER_IMAP_HOST=
MAIL_ADAPTER_IMAP_PORT=993
MAIL_ADAPTER_IMAP_TLS_NAME=
MAIL_ADAPTER_IMAP_USER=
MAIL_ADAPTER_IMAP_PASSWORD=
MAIL_ADAPTER_IMAP_MAILBOX=INBOX
MAIL_ADAPTER_MAX_MESSAGE_BYTES=10485760
MAIL_ADAPTER_QUEUE_FILE=/var/lib/mail-adapter-queue/queue.json
MAIL_ADAPTER_QUEUE_MAX=100
```

`post.env`:

```sh
MAIL_ADAPTER_BUS_BUNDLE_FILE=/etc/mail-adapter/mail-in.json
MAIL_ADAPTER_QUEUE_FILE=/var/lib/mail-adapter-queue/queue.json
```

## Units

`/etc/systemd/system/mail-adapter-serve.service`:

```ini
[Unit]
Description=Mail adapter: the reader's service

[Service]
User=mail-adapter-serve
Group=mail-adapter-serve
SupplementaryGroups=mail-adapter-queue
UMask=0007
EnvironmentFile=/etc/mail-adapter/serve.env
ExecStart=/usr/local/bin/mail-adapter serve
Restart=on-failure
ReadWritePaths=/var/lib/mail-adapter-queue
StateDirectory=mail-adapter-serve
StateDirectoryMode=0700
RuntimeDirectory=mail-adapter
RuntimeDirectoryMode=0750
# The reader seat's container mounts the directory, so it outlives a restart.
RuntimeDirectoryPreserve=yes
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateNetwork=yes

[Install]
WantedBy=multi-user.target
```

`/etc/systemd/system/mail-adapter-fetch.service`:

```ini
[Unit]
Description=Mail adapter: one pass over the mailbox
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
User=mail-adapter-fetch
Group=mail-adapter-fetch
SupplementaryGroups=mail-adapter-queue
UMask=0007
EnvironmentFile=/etc/mail-adapter/fetch.env
ExecStart=/usr/local/bin/mail-adapter fetch
TimeoutStartSec=15min
ReadWritePaths=/var/lib/mail-adapter-queue
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
```

`/etc/systemd/system/mail-adapter-post.service` is the same with these lines changed:

```ini
Description=Mail adapter: post the waiting answers
User=mail-adapter-post
Group=mail-adapter-post
EnvironmentFile=/etc/mail-adapter/post.env
ExecStart=/usr/local/bin/mail-adapter post
```

`/etc/systemd/system/mail-adapter-fetch.timer`, and `mail-adapter-post.timer` the same with
the description changed:

```ini
[Unit]
Description=Mail adapter: fetch every five minutes

[Timer]
OnBootSec=1min
OnUnitInactiveSec=5min

[Install]
WantedBy=timers.target
```

The first `fetch` queues nothing: it notes the newest mail there and writes `left as old N`.
Only mail that arrives afterwards reaches the reader; to have an older mail read, send it to
the mailbox again.

```sh
systemctl daemon-reload
systemctl enable --now mail-adapter-serve.service mail-adapter-fetch.timer mail-adapter-post.timer
```

## The reader seat

It needs the binary, `/run/mail-adapter/` mounted, its user in the group `mail-adapter-serve`
(the socket is mode 0660; the group gives no right to the queue), and two variables, no others
of the adapter's.

- Start its container after `mail-adapter-serve.service` (`After=` and `Requires=` if it is a
  unit): after a reboot the directory exists only once the service has started.
- For a container, give the host's numeric group id (`getent group mail-adapter-serve`) as a
  supplementary group, allowing for user-namespace mapping. Where SELinux enforces, a policy
  allowance may be needed as well.
- One `reader-mcp` process hands out one mail: each mail takes a new session.

```sh
MAIL_ADAPTER_SOCKET=/run/mail-adapter/service.sock
MAIL_ADAPTER_READER_TOKEN=
```

Its MCP server is `mail-adapter reader-mcp`. The seat must have **no shell and no file tool**:
that alone keeps the token from the model. It needs no route to the mailbox or the bus.

## Checks

```sh
mail-adapter version
# 401: the service listens and refuses a call with no token. Do not call it with the token to
# test: that hands out a mail and spends budget.
curl -s -o /dev/null -w '%{http_code}\n' --unix-socket /run/mail-adapter/service.sock http://adapter/v1/next
systemctl start mail-adapter-fetch.service; journalctl -u mail-adapter-fetch -n 5
systemctl start mail-adapter-post.service; journalctl -u mail-adapter-post -n 5
journalctl -u mail-adapter-serve -n 5
```

A `000` from `curl` means nothing listens: the `serve` journal says why.

`fetch` writes `queued N, skipped M [ids], full false, left as old K`. A skipped mail is not read again: look
it up in the mailbox by the number after the dash (its UID). `post` writes `posted N`.

Messages from `serve` to act on: `answer list is full` (`post` is not running), `budget spent`
(mail waits until the next day, UTC) and `given up: never answered`.

`fetch: the mailbox was replaced` means the server renumbered the mail, and every pass stops
until the queue is started afresh. Stop the two timers and the three services, delete
`/var/lib/mail-adapter-queue/queue.json`, and start them. Queued mail and unposted answers
are lost, and mail that arrived since the last pass is not read: the first pass notes the
newest mail again.
