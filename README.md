# Tandem

Tandem is a command-line tool for deploying Docker Compose apps to a single
server without downtime. It is being designed to start the new version next to
the old one, move traffic over, and roll back automatically if real requests
start failing.

> **Status: early development, not usable yet.** The command can only check a
> compose file so far. It cannot deploy anything.

## Check a compose file

`tandem validate` checks that the top-level `x-tandem` block has the `app` and
`server` settings, and checks the settings of each service. It reports unknown
settings and bad values:

```yaml
x-tandem:
  app: shop
  server: deploy@203.0.113.10
  tls_email: you@example.com # optional
  bake: 5m # optional
  drain: 30s # optional
```

| Setting | Meaning | Default |
| --- | --- | --- |
| `tls_email` | An email address for TLS certificates | none |
| `bake` | How long to watch the new version before the old one is removed | `5m` |
| `drain` | How long the old version gets to finish its open requests | `30s` |

`bake` and `drain` take a duration with a unit, such as `30s`, `5m` or
`1m30s`, and cannot be negative. These three settings are only checked for now,
since Tandem cannot deploy yet.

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

These settings are only checked for now.

### Placeholders

An `x-tandem` value can use `${NAME}`. Tandem fills it in from your terminal's
environment, or from a `.env` file next to the compose file:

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
of leaving it blank. Inside a default, as in `${A:-${B}}`, it is left blank.
Tandem only fills in `x-tandem` values, not setting names.

Do not commit `.env`, since it can hold secrets. Add it to `.gitignore`.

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
