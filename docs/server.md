# Prepare a server

```sh
tandem init
```

`tandem init` gets your server ready. It checks the compose file as `validate`
does, connects to `server`, and then checks that:

- Docker is version 28 or newer.
- Ports 80 and 443 are free, or already used by Tandem's Traefik.

The server also needs systemd, which runs the [watcher](rollback.md), and `curl`
to send [messages](rollback.md#messages). Ubuntu has both.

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

Run it again after you update Tandem. When `deploy` says
`Traefik has old settings, run tandem init first`, this is why. When the
settings change, Traefik restarts, so requests can fail for a moment.

## HTTPS

`init` needs `tls_email` in `x-tandem`. Traefik gets certificates from
[Let's Encrypt](https://letsencrypt.org/) with it, and sends `http` requests to
`https`.

- Traefik asks for a certificate when a route is added, so `init` asks for none.
- The domain must point to the server, and port `80` must be reachable. In
  Cloudflare, set the DNS record to "DNS only".
- Every app on a server shares one Traefik, so give them the same `tls_email`.
  `init` applies the last one, and restarts Traefik when it has changed.

## SSH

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
