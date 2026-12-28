# Daily commands

These read the `app` and `server` settings of your compose file. Use `-f` for
another file.

## status

```console
$ tandem status
Release 4 of shop is live, and is being watched until 13:45:14 UTC.
Release 3 is kept for a rollback.

SERVICE  STATE
db       running
web      running (healthy)
```

It lists the services of the live release and the data services. During a
[canary](canary.md#status-logs-and-history) it shows the share of the new
release, and the services of both releases.

## history

```sh
tandem history
```

Shows the last releases and rollbacks, newest first, at most 20:

```console
$ tandem history
2026-12-25T13:47:02Z  release 4 rolled back to release 3: api restarted
2026-12-25T13:45:14Z  release 4 live
2026-12-25T09:12:40Z  release 3 live
```

The time is in UTC. `live` means that the release got the traffic, not that it
passed the `bake` time.

## logs

```sh
tandem logs                  # every service of the live release
tandem logs web              # one service
tandem logs db --follow      # go on printing new lines, until Ctrl+C
tandem logs web --tail 500   # lines for each container, the default is 100
tandem logs --canary         # the new release, during a canary
```

Without `--canary` you see the live release, which during a
[canary](canary.md) is still the old one. `--canary` does not work with a data
service. Data services, such as `db`, show only when you name them. `--follow`
has no short form, as `-f` means `--file`.

## rollback

```sh
tandem rollback
```

Goes back to the release before the live one. It works while a release is being
watched, and also later. The old release is started and checked first. Traffic
moves only when it answers. During a [canary](canary.md#going-back) step the old
release is still serving, so it gets all the traffic back at once.

The release that you leave is removed. A rollback from the command line is in the
history and messages as `you ran tandem rollback`.

It cannot undo changes to your data. Read
[what a rollback cannot undo](rollback.md#what-a-rollback-cannot-undo).

You can go back one release, once. After that, deploy again. To run an older
version, put its image back in the compose file and deploy.
