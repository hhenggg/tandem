# Tandem

Tandem is a command-line tool for deploying Docker Compose apps to a single
server without downtime. It is being designed to start the new version next to
the old one, move traffic over, and roll back automatically if real requests
start failing.

> **Status: early development, not usable yet.** So far the command can check a
> compose file, get your server ready and run one release of your app. It cannot
> switch versions or roll back.

## Check a compose file

`tandem validate` checks that the top-level `x-tandem` block has the `app` and
`server` settings, checks the settings of each service, and checks that Docker's
library can read the file. It reports unknown settings and bad values:

```yaml
x-tandem:
  app: shop
  server: deploy@203.0.113.10
  tls_email: you@example.com # needed by init
  bake: 5m # optional
  drain: 30s # optional
  rollback: # optional
    auto: true
    fail_error_rate: 5%
    instant_error_rate: 10%
    max_latency_increase: 1.5x
    failed_checks: 3
    min_requests: 20
  notify: # optional
    slack:
      webhook_url: ${SLACK_WEBHOOK_URL}
    telegram:
      bot_token: ${TELEGRAM_BOT_TOKEN}
      chat_id: ${TELEGRAM_CHAT_ID}
```

`app` can use only lower case letters, numbers, `-` and `_`, and must start with
a letter or number, as Docker requires for a project name.

| Setting | Meaning | Default |
| --- | --- | --- |
| `tls_email` | An email address for HTTPS certificates. `init` needs it, `validate` does not | none |
| `bake` | How long to watch the new version before the old one is removed | `5m` |
| `drain` | How long the old version gets to finish its open requests | `30s` |

`bake` and `drain` take a duration with a unit, such as `30s`, `5m` or
`1m30s`, and cannot be negative.

`rollback` decides when a new version is rolled back. Tandem will check it every
30 seconds during `bake`.

| Setting in `rollback` | Meaning | Default |
| --- | --- | --- |
| `auto` | Whether to roll back automatically, `true` or `false` | `true` |
| `fail_error_rate` | The share of failing requests that makes a check fail | `5%` |
| `instant_error_rate` | The share of failing requests that rolls back at once | `10%` |
| `max_latency_increase` | How many times slower than before makes a check fail | `1.5x` |
| `failed_checks` | How many checks in a row must fail before a rollback | `3` |
| `min_requests` | With fewer requests, a check does not judge errors or speed | `20` |

The rules:

- The error rates need a `%`, and are above `0%` and up to `100%`.
- `max_latency_increase` needs an `x`, and is above `1x`.
- `failed_checks` and `min_requests` are whole numbers, `1` or more.
- `instant_error_rate` must be higher than `fail_error_rate`.
- A setting that is left out or empty keeps its default.
- With `auto: true`, `bake` must be long enough for `failed_checks` checks, one
  every 30 seconds. A `bake` of `0s` means the new version is not watched.

`notify` says where Tandem will send its messages. You can use Slack, Telegram,
both or neither.

| Setting in `notify` | Meaning |
| --- | --- |
| `slack.webhook_url` | The address of a Slack incoming webhook. It is a secret |
| `telegram.bot_token` | The token that `@BotFather` gave your bot. It is a secret |
| `telegram.chat_id` | The chat to write to, a number such as `-1001234567890` or a name such as `"@mychannel"` |

The rules:

- Telegram needs both `bot_token` and `chat_id`, or neither.
- A secret must come from a [placeholder](#placeholders), so that it is not typed
  into the compose file.
- `webhook_url` can be any `https://` address, so tools that accept Slack's
  messages work too.
- Put quotes around `"@mychannel"`, since YAML needs them.
- A setting that is left out or empty is off, without any warning.
- A placeholder that is not set is still an error. On a computer without the
  secret, `${SLACK_WEBHOOK_URL:-}` leaves the setting empty instead.

`bake`, `drain`, `rollback` and `notify` are only checked for now, since
`deploy` does not use them yet. No message is sent.

A compose file can hold only one YAML document. A `---` at the very start is
fine.

The command reads `compose.yaml`, `compose.yml`, `docker-compose.yaml` or
`docker-compose.yml` from the current folder, whichever it finds first. Use `-f`
to check another file.

### Service settings

A service can have its own `x-tandem` block:

```yaml
services:
  web:
    image: shop:v2
    x-tandem:
      route: app.example.com
      port: 3000
      health_path: /health
  db:
    image: postgres:17
    x-tandem:
      role: stateful
```

| Setting | Meaning |
| --- | --- |
| `route` | The domain where people reach the service. Leave it out for no public address |
| `port` | The port the app listens on inside the container, from `1` to `65535` |
| `health_path` | The URL path that answers when the app is ready. It starts with `/` |
| `role` | `stateful` for a service that keeps data, such as a database. Leave it out otherwise |

The rules:

- A service with a `route` needs a `port`.
- A service with a `route` needs a `health_path`, or a Docker `healthcheck`
  with its own `test`. A check that is only in the image does not count.
- Two services cannot use the same `route`.
- `build` is not supported. Use a ready-made image instead.
- A `stateful` service cannot have a `route` yet.
- A service with a `route` cannot use `network_mode`.

### The two files

Tandem splits your compose file in two:

- The **data file** has the services with `role: stateful`. A release never
  replaces them. Its project name is `<app>-data`, such as `shop-data`.
- The **release file** has every other service. Each release gets a new one,
  with a project name such as `shop-1`.

A file with no services is not made. To see both files:

```sh
tandem validate --show
```

**Warning:** `--show` prints your secret values, such as passwords from `.env`
and `env_file`. Do not paste its output where others can read it, or save it in
git or in CI logs.

The files are what Docker would read, with these changes:

- Placeholders, `env_file` and `label_file` are filled in, and `$` is written as
  `$$`. A variable listed under `environment` with no value, and not set here,
  is dropped.
- `x-tandem` settings are removed.
- In the release file, `container_name` and `ports` are removed, since the old
  and new release run at the same time.
- `depends_on` is removed when it points at a service in the other file.
- Named volumes keep one name, such as `shop_uploads`, so the old and new
  release use the same data at the same time. Make a service `stateful` if two
  copies of it cannot safely share a volume, such as one that writes to SQLite.
- Each file, and so each release, gets its own default network. `deploy` puts a
  stateful service on each network of the release that it shares with a release
  service, so they reach each other by the usual names.
- A release service with a `route` also joins a network named `tandem-edge`,
  which Traefik joins too. There it is called `<app>-<release>-<service>`.
- Services with `profiles` are left out.

`tandem validate` reports an error for what cannot work yet:

- `include`, `extends` and `jobs`.
- A bind mount, secret or config with a path that does not start with `/`, such
  as `./nginx.conf`. Tandem does not copy files yet.
- A secret or config that uses `environment`.
- `links`, `volumes_from`, or `service:` in `network_mode`, `pid`, `ipc`, `uts`
  or `cgroup`, pointing at a service in the other file.
- A stateful service that has `depends_on` on a release service.
- A release service with `network_mode: host`, or on a network that is
  external, has its own name or has fixed addresses.

### Placeholders

A value in the compose file can use `${NAME}`. Tandem fills it in from your
terminal's environment, or from a `.env` file next to the compose file:

```yaml
x-tandem:
  app: shop
  server: ${SERVER}
  bake: ${BAKE:-5m}
services:
  web:
    image: shop:v2
    x-tandem: {route: "${DOMAIN}", port: 3000, health_path: /health}
```

```sh
# .env
SERVER=deploy@203.0.113.10
DOMAIN=app.example.com
```

Placeholders and `.env` work as they do in Docker Compose:

- The terminal wins over `.env`, so `DOMAIN=test.example.com tandem validate`
  uses that domain.
- `$NAME`, `${NAME:-default}`, `${NAME-default}`, `${NAME:?message}`,
  `${NAME?message}`, `${NAME:+other}`, `${NAME+other}` and nesting work.
- A value in `.env` can use other variables. Put it in single quotes to keep a
  `$` as it is.
- A variable that is set but empty is allowed, and leaves the setting empty.
- Write `$$` for a dollar sign.
- Inside `{ }`, put quotes around a placeholder, as in `"${DOMAIN}"`. YAML
  needs them.

Unlike Docker, Tandem reports an error for a `${NAME}` that is not set, instead
of leaving it blank. This covers Docker's own settings as well as `x-tandem`.
Inside a default, as in `${A:-${B}}`, it is left blank. Other `x-` blocks are
checked only where the file uses them through an alias. Tandem fills in values,
not setting names.

Do not commit `.env`, since it can hold secrets. Add it to `.gitignore`.

## Connect to your server

```sh
tandem init
```

`tandem init` gets your server ready. It checks the compose file as `validate`
does, connects to `server`, and then checks that:

- Docker is version 28 or newer.
- Ports 80 and 443 are free, or already used by Tandem's Traefik.

When Docker is missing and the server runs Ubuntu, `tandem init` installs it from
[Docker's own package source](https://docs.docker.com/engine/install/ubuntu/).
It installs nothing when a port is busy, and it stops instead of removing
packages that you have. An older Docker is never upgraded for you.

Then it starts [Traefik](https://traefik.io/traefik/), which receives every
request to the server and passes it on to your apps. Traefik starts again by
itself after a reboot, and its files are in `/var/lib/tandem/traefik` on the
server.

The user must be `root`, or able to use `sudo` without a password. Running
`tandem init` twice is fine. It takes `-f` too.

### HTTPS

`init` needs `tls_email` in `x-tandem`. Traefik gets certificates from
[Let's Encrypt](https://letsencrypt.org/) with it, and sends `http` requests to
`https`.

- Traefik asks for a certificate when a route is added, so `init` asks for none.
- The domain must point to the server, and port `80` must be reachable. In
  Cloudflare, set the DNS record to "DNS only".
- Every app on a server shares one Traefik, so give them the same `tls_email`.
  `init` applies the last one, and restarts Traefik when it has changed.

### SSH

It uses your computer's own `ssh`, so your `~/.ssh/config` works. To use a
certain key, give the server a name there:

```
Host my-server
  HostName 203.0.113.10
  User deploy
  IdentityFile ~/.ssh/my_key
```

and use `server: my-server` in `x-tandem`.

- Run `ssh <server>` once first, to check and accept the server's key.
- Tandem never asks for a password. A key with a passphrase must be loaded into
  `ssh-agent`.
- For another port, use `server: ssh://deploy@203.0.113.10:2222`, or set `Port`
  in `~/.ssh/config`.
- It tries to connect 5 times, waiting up to 5 seconds each time.

## Deploy

```sh
tandem deploy
```

Run `tandem init` first. `deploy` then does this on the server:

1. Writes the two files to `/var/lib/tandem/apps/<app>`. They hold your secrets,
   and only `root` can read them.
2. Starts the data file, and waits until its services are running and healthy.
3. Pulls the images of the release file and starts it. The server must be able
   to pull them, so log in there first for a private registry.
4. Waits until each `health_path` answers with a good status, for up to 2
   minutes.
5. Tells Traefik which domain goes to which service.

When the release does not start, `deploy` shows the last lines of its logs and
leaves Traefik's routes as they were. It takes `-f` too.

A one-off service that runs and stops, such as a migration, makes `deploy`
fail, unless another service waits for it with `depends_on` and
`condition: service_completed_successfully`.

Two apps on one server must not use the same `route`. Tandem does not check that
yet.

There is only release `1` for now, and another `deploy` updates it in place, so
a short interruption is possible. There is no switching between versions and no
rollback yet.

## Build and test

You need Go 1.27.4 or newer.

```sh
go build -o bin/tandem ./cmd/tandem
./bin/tandem --version
go test -race ./...
```

To set the version when building:

```sh
go build -ldflags "-X main.version=v0.1.0" -o bin/tandem ./cmd/tandem
```

## License

[Apache License 2.0](LICENSE)
