# Canary releases

Without `canary`, a deploy switches all traffic to the new release at once. With
it, the new release gets the traffic in steps. A bad release then reaches only a
part of your visitors before Tandem goes back.

```yaml
x-tandem:
  canary: [10%, 50%] # optional, 100% always comes last
  bake: 5m           # how long each step is watched, 100% too
```

```console
$ tandem deploy
Connecting to root@203.0.113.10...
Starting release 4. This can take a few minutes...
Release 4 is ready. It gets the traffic in steps: 10%, 50%, 100%, each watched for 5m0s.
https://app.example.com
Ctrl+C is safe, the server goes on by itself...
Release 4 gets 10% of the traffic.
Release 4 gets 50% of the traffic.
Release 4 gets all the traffic.
Release 4 is good. Release 3 is stopped, tandem rollback brings it back.
```

As with every deploy, the server goes on by itself when you close your computer.

## The setting

The values of `canary` are whole percentages from `1%` to `99%`, and go up.
Leave out `100%`, as it always comes last. A placeholder inside `[ ]` needs
quotes:

```yaml
  canary: ["${FIRST:-10%}", 50%]
```

With `canary`, `tandem validate` also wants:

- a `bake` above `0s`, or nothing would be watched
- `rollback.auto` not `false`, or nobody would stop a bad release from growing
- at least one service with a `route`, or there is no traffic to split

Canary is not used for a first release, as there is no old one. It is not used
either when the live release has none of the domains of the new one. `deploy`
says so then. A domain that only the new release has goes to it from the first
step. A domain that only the old release has stays on it until `100%`.

## The steps

Each step lasts `bake`, the last one at `100%` too. So `[10%, 50%]` with a
`bake` of `5m` takes 15 minutes:

| Time | New release | Old release |
| --- | --- | --- |
| 0 to 5 minutes | 10% | 90% |
| 5 to 10 minutes | 50% | 50% |
| 10 to 15 minutes | 100% | running, no traffic |

Both releases run for the whole time, so the server needs memory for both, and
no other deploy of the app can start. After a reboot, the current step starts
its time again.

## What a visitor sees

The shares are approximate. Tandem uses a cookie named `tandem`:

- A visitor who got the new release stays on it.
- The others are drawn again at each step. After `10%` and then `50%`, about 55%
  of returning visitors are on the new release.
- Apps, scripts and webhooks without cookies are drawn for each request.

## How it is judged

The new release is checked every 30 seconds, as [Rollback](rollback.md)
explains, with the same settings.

- **Errors** have the same limits as without canary. When the old release fails
  too, for example because the database is down, Tandem still goes back. The
  reason also shows the old release's error rate, so you can see it.
- **Speed** is compared with the old release over the same time. It is judged
  once both releases have 100 requests in the step. At `100%` the old release
  has no traffic, so its speed from before that switch is used.
- **Health and containers** are always checked.

A step does not grow right after a failed check. It goes on for up to
`failed_checks` more checks, and when the release is still not clearly good,
Tandem goes back.

### Quiet apps

With little traffic, requests add up until there are `min_requests`. A step
never waits for traffic: when `bake` is over, Tandem goes on, and says what was
not judged:

```console
Too few requests to judge the errors and speed of api at 10%.
Not judged: errors and speed of api, speed of web.
```

**A quiet app can reach `100%` without its errors being judged.** For a quiet
app, use a larger first step or a longer `bake`.

## Going back

When a step fails, or Traefik does not take a step, the old release gets all the
traffic again, and the new one is removed. `deploy` ends with an error:

```console
Release 4 is failing: api: 12.5% of 240 requests failed (release 3: 0.2%)
Going back to release 3...
Release 3 has all the traffic again.
```

You can also go back yourself, at any step, with
[`tandem rollback`](commands.md#rollback). After a good release it works as
[usual](rollback.md#after-the-bake).

A rollback cannot undo
[changes to your data](rollback.md#what-a-rollback-cannot-undo).

## Status, logs and history

```console
$ tandem status
Release 3 of shop is live.
Release 4 gets 10% of the traffic until 13:45:14 UTC, then 50%.

RELEASE  SERVICE  STATE
3        web      running (healthy)
4        web      running (healthy)
data     db       running
```

Release 3 stays the live release until the new one gets all the traffic. So
`tandem logs` shows release 3. To see the new one:

```sh
tandem logs --canary
tandem logs web --canary --follow
```

`tandem history` shows lines such as these:

```
release 4 started with 10% of the traffic
release 4 live
release 4 rolled back to release 3 at 10%: api: 12.5% of 240 requests failed (release 3: 0.2%)
```

The [messages](rollback.md#messages) tell you the end result only. A rollback
during a step also says the share:

```
shop: release 4 was rolled back to release 3 at 10% of the traffic. <reason>
```

## Limits

- **Old and new services can talk to each other.** `web` and `api` have
  different domains and cookies, and browsers often send no cookie to another
  domain. So the new `web` can call the old `api`, and the old `web` the new
  `api`. Both versions must work together, or do not use `canary`. Inside Docker
  each release only talks to itself.
- **Workers are not split.** They run fully in both releases for the whole time,
  so both versions must understand the same jobs.
- **A CDN may cache less**, because of the cookie.
- **A short `bake` finds clear breakage only.** `5m` does not find a slow memory
  leak.

The [limits of a rollback](rollback.md#limits) count here too.
