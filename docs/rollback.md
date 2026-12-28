# Rollback

After a deploy switches to a new release, the old release **keeps running** for
the `bake` time (`5m` when you say nothing). Tandem watches the new release. If
it goes bad, the traffic goes back to the old one.

With [`canary`](canary.md), the new release gets the traffic in steps, and each
step is watched.

The watcher runs on your server, under systemd. You can press Ctrl+C or close
your computer: it goes on by itself, also after a reboot.

```console
$ tandem deploy
Connecting to root@203.0.113.10...
Starting release 4. This can take a few minutes...
Switching traffic to release 4...
Release 4 of shop is live.
https://app.example.com
Watching it for 5m0s. Ctrl+C is safe, the server goes on by itself...
Release 4 is good. Release 3 is stopped, tandem rollback brings it back.
```

A bad release looks like this. `deploy` also shows the last 20 log lines of the
bad release, and ends with an error:

```console
Release 4 is failing: api: 12.5% of 240 requests failed
Going back to release 3...
Release 3 is live again.
Error: release 4 was rolled back: api: 12.5% of 240 requests failed
```

## What is watched

Tandem checks the new release every 30 seconds, one service at a time, so that a
busy `web` cannot hide a broken `api`.

| What | A check fails when | Which services |
| --- | --- | --- |
| Errors | More than `fail_error_rate` of the requests got a `5xx` answer | With a `route` |
| Speed | The slowest 5% of requests are more than `max_latency_increase` times slower than in the old release, and at least 50 ms slower | With a `route` |
| Health | The `health_path` does not give a good answer | With a `route` and a `health_path` |
| Containers | A container restarted, is unhealthy or stopped with an error | All in the release file |

A container that ran and stopped with success is a finished job, which is fine.
The numbers about requests come from Traefik.

- After `failed_checks` failed checks in a row (`3`), Tandem rolls back. With the
  defaults that takes about a minute and a half.
- When more than `instant_error_rate` of the requests fail (`10%`), it rolls
  back at once, without waiting for more checks.

A check that fails, but is not yet the last one, prints a line such as
`Check failed (1 of 3): api restarted`. The reason of a rollback is one of these:

| Reason | Meaning |
| --- | --- |
| `api: 12.5% of 240 requests failed` | Too many `5xx` answers |
| `web: slow, 95% of requests took up to 840 ms, 120 ms before` | Much slower than the old release |
| `api restarted` | A container of the service started again |
| `api is unhealthy` | Docker's `healthcheck` fails |
| `api is not running` | A container stopped with an error |
| `release 4 has no containers` | Someone removed them |
| `api: no good answer from its health_path` | The `health_path` did not answer well |

[Configuration](configuration.md) has all the settings.

### Only warn

With `auto: false`, Tandem makes the same checks but does not roll back. It says
once, and sends as a message:

```
Release 4 is failing: <reason>. Automatic rollback is off, run tandem rollback to go back.
```

When the `bake` time is over, the release stays and the old one is stopped.
`tandem rollback` still works then.

## Limits

- **Only `5xx` answers are errors.** A wrong page with a `200` answer, or a `4xx`
  answer, looks fine.
- **Quiet services are barely judged.** With fewer than `min_requests` requests
  (`20`) in 30 seconds, errors and speed are not judged. Only the health and
  container checks are left.
- **Speed is an estimate.** Traefik counts requests in groups of times, and
  anything over 10 seconds counts as 10 seconds. Speed is not judged when the old
  release had fewer than `min_requests` requests, or had no service with the same
  name. Long requests, such as large downloads, can make a release look slow.
- **Only traffic through Traefik is seen.** A worker or a scheduled job has only
  the container checks.
- **Only the `bake` time is watched.** A problem that starts later is not caught.
  Use [`tandem rollback`](commands.md#rollback) then.
- **The first release is not watched**, as there is nothing to go back to. With
  `bake: 0s` no release is watched.
- **Both releases run for the whole `bake` time**, so the server needs memory for
  both, and workers in both can take jobs.
- **You cannot deploy during the `bake` time.** Wait, or run `tandem rollback`.

## What a rollback cannot undo

A rollback changes which release runs, and gets the traffic. It does **not** go
back in time:

- **The database and named volumes keep their data.** What the new release wrote,
  changed or deleted stays that way.
- **Database migrations are not reversed.** The old release must still work with
  the new tables. Make changes that work with both versions, for example add a
  column in one deploy and remove the old one in a later deploy.
- **The data services stay as they are.** If the deploy also changed your
  database's settings or image, that change stays.
- **What the new release did stays done**, such as emails it sent or jobs it
  took from a queue.

One-off jobs of the old release, such as a migration, do not run again.

## After the bake

A release that passed stays. The old one is **stopped, not removed**, so
`tandem rollback` can start the same containers again. Releases older than that
are removed. When `drain` is longer than `bake`, the old release is stopped only
after `drain`.

After a rollback the bad release is removed. Its last 20 log lines are kept on
the server in `/var/lib/tandem/apps/<app>/watch.log`, until the next deploy.
There is then no earlier release to go back to, until you deploy again.

If the old release does not start again, Tandem does **not** switch. It says
`Could not go back to release 3: ...`, sends a message, and stops watching. The
new release keeps the traffic. Look at [`status` and `logs`](commands.md), and
try [`tandem rollback`](commands.md#rollback) again when the cause is fixed.

## Messages

Add Slack, Telegram or both to [`notify`](configuration.md). The server sends
the messages itself, with `curl`. Each one starts with the name of your app:

| Message | What happened |
| --- | --- |
| `shop: release 4 is live` | The release passed the `bake` time |
| `shop: release 4 was rolled back to release 3. api: 12.5% of 240 requests failed` | It was rolled back, for this reason |
| `shop: release 4 did not start, release 3 keeps serving` | The new release did not start, or Traefik did not take it |
| `shop: release 1 did not start` | The same, for a first release |
| `shop: could not go back to release 3, release 4 is still live` | A rollback failed. Look at your server now |
| `shop: Release 4 is failing: <reason>. Automatic rollback is off, run tandem rollback to go back.` | Only with `auto: false` |

A message that cannot be sent is a warning, and stops nothing. The webhook
address and the bot token are written in a file on the server that only `root`
can read.
