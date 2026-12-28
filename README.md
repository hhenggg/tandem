# Tandem

[![CI](https://github.com/hhenggg/tandem/actions/workflows/ci.yml/badge.svg)](https://github.com/hhenggg/tandem/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

Deploy Docker Compose apps to your own server without downtime.

> **Tandem is open for testing, and your feedback is very welcome!** Try it on a
> spare server and [tell us how it went](https://github.com/hhenggg/tandem/issues),
> good or bad.
>
> It is an early version, so please don't use it in production yet. Deploys and
> rollbacks were tested under traffic, but only with small apps on one server.

## What it does

- **Uses your compose file.** Add a short `x-tandem` block and keep the rest.
- **Switches without dropping requests.** The new release starts next to the old
  one, and gets the traffic only once it is healthy.
- **Releases services together.** All services in the file, such as `web` and
  `api`, switch at the same moment. Databases keep running.
- **Keeps the old release when the new one fails to start.**
- **Rolls back by itself.** After the switch it watches errors, speed and health,
  while the old release keeps running.
- **Canary releases, if you want them.** The new release can get the traffic
  [in steps](docs/canary.md), such as 10%, 50% and 100%.
- **Tells you.** It can send Slack and Telegram messages.
- **Sets up the server.** One command installs Docker, and starts
  [Traefik](https://traefik.io/traefik/) with HTTPS certificates.

Tandem works over SSH. Only Traefik and your apps keep running on the server,
plus a small script while a new release is watched.

## Requirements

- **Your computer:** macOS or Linux, with `ssh`.
- **Your server:** Ubuntu, or another Linux with systemd, `curl` and Docker 28
  or newer. Ports 80 and 443 must be free. You log in with an SSH key, as
  `root` or as a user with `sudo` without a password.
- **A domain** that points to the server.

## Install

With [Homebrew](https://brew.sh), on macOS or Linux:

```sh
brew install hhenggg/tap/tandem
```

Use the full name. Homebrew also has an unrelated app called `tandem`.

You can also download it from the
[releases page](https://github.com/hhenggg/tandem/releases), or build it from
source with Go 1.27.4 or newer:

```sh
git clone https://github.com/hhenggg/tandem.git
cd tandem
go build -o bin/tandem ./cmd/tandem
./bin/tandem --version
```

The examples below assume that `tandem` is on your `PATH`.

## Quick start

1. Add `x-tandem` to your `compose.yaml`, with your own server, email address and
   domain:

   ```yaml
   x-tandem:
     app: hello
     server: root@203.0.113.10
     tls_email: you@example.com

   services:
     web:
       image: traefik/whoami:v1.11
       x-tandem:
         route: hello.example.com
         port: 80
         health_path: /health
   ```

2. Check the file. This does not connect to the server:

   ```console
   $ tandem validate
   compose.yaml is valid
   ```

3. Prepare the server. You need this once for each server:

   ```console
   $ tandem init
   Connecting to root@203.0.113.10...
   Docker is not installed. Installing it, which can take a few minutes...
   Making sure Traefik is running...
   The server is ready: Docker 29.10.2 and Traefik are running.
   ```

4. Deploy. Change the file and run it again for the next release:

   ```console
   $ tandem deploy
   Connecting to root@203.0.113.10...
   Starting release 1. This can take a few minutes...
   Switching traffic to release 1...
   Release 1 of hello is live.
   https://hello.example.com
   ```

   From the second release on, Tandem also
   [watches the new one](docs/rollback.md) and goes back if it fails.

## Commands

| Command | What it does |
| --- | --- |
| `tandem validate` | Checks the compose file. `--show` prints the files Tandem makes, **with your secrets** |
| `tandem init` | Prepares the server: Docker, Traefik and HTTPS |
| `tandem deploy` | Starts a new release, switches to it and watches it |
| `tandem rollback` | Goes back to the release before the live one |
| `tandem status` | Shows the live release and its services |
| `tandem history` | Shows the last releases and rollbacks |
| `tandem logs [service]` | Shows logs. `--follow` goes on until Ctrl+C |

Each one reads the compose file in the current folder. Use `-f` for another file.

## Documentation

- [Configuration](docs/configuration.md): every setting, and placeholders
- [Prepare a server](docs/server.md): `init`, HTTPS and SSH
- [Deploy](docs/deploy.md): what a deploy does, and its limits
- [Canary releases](docs/canary.md): traffic in steps, and its limits
- [Rollback](docs/rollback.md): what is watched, the messages, and **what a
  rollback cannot undo**, such as changes to your database
- [Daily commands](docs/commands.md): `status`, `history`, `logs`, `rollback`

## Contributing

Every bug report, idea and question helps. You don't need to write code:
[open an issue](https://github.com/hhenggg/tandem/issues) and tell us what you
tried and what was confusing.

If you do want to write code, [CONTRIBUTING.md](CONTRIBUTING.md) shows how to build
and test Tandem. For security problems, see [SECURITY.md](SECURITY.md).

## License

[Apache License 2.0](LICENSE)
