# Tandem

Tandem is a command-line tool for deploying Docker Compose apps to a single
server without downtime. It is being designed to start the new version next to
the old one, move traffic over, and roll back automatically if real requests
start failing.

> **Status: early development, not usable yet.** The command can only check a
> compose file so far. It cannot deploy anything.

## Check a compose file

`tandem validate` checks that the `x-tandem` block has the `app` and `server`
settings, no unknown ones, and no values of the wrong kind:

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
