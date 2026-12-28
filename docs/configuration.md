# Configuration

Tandem reads its settings from `x-tandem` blocks in your compose file. Docker
ignores these blocks, so the same file still works with `docker compose`.

`tandem validate` checks that the top-level `x-tandem` block has the `app` and
`server` settings, checks the settings of each service, and checks that Docker's
library can read the file. It reports unknown settings and bad values:

```yaml
x-tandem:
  app: shop
  server: deploy@203.0.113.10
  tls_email: you@example.com # needed by init
  canary: [10%, 50%] # optional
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
| `canary` | The [canary steps](canary.md): the new version gets the traffic bit by bit, such as `[10%, 50%]` | none |
| `bake` | How long to watch the new version while the old one keeps running, with `canary` at each step | `5m` |
| `drain` | How long the old version gets to finish its open requests | `30s` |

`bake` and `drain` take a duration with a unit, such as `30s`, `5m` or
`1m30s`, and cannot be negative.

`rollback` decides when a new version is rolled back. Tandem checks it every 30
seconds during `bake`, as [Rollback](rollback.md) explains.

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

`notify` says where Tandem sends its [messages](rollback.md#messages). You can
use Slack, Telegram, both or neither.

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

A compose file can hold only one YAML document. A `---` at the very start is
fine.

The command reads `compose.yaml`, `compose.yml`, `docker-compose.yaml` or
`docker-compose.yml` from the current folder, whichever it finds first. Use `-f`
to check another file.

## Service settings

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

## Placeholders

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
