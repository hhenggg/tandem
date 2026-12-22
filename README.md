# Tandem

Tandem is a command-line tool for deploying Docker Compose apps to a single
server without downtime. It is being designed to start the new version next to
the old one, move traffic over, and roll back automatically if real requests
start failing.

> **Status: early development, not usable yet.** The command only supports
> `--help` and `--version` so far. It cannot deploy anything.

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
