# Deploy

```sh
tandem deploy
```

Run [`tandem init`](server.md) first. Use `-f` for another compose file.
Releases are numbered 1, 2, 3 and so on, and `deploy` does this on the server:

1. Writes [the two files](#the-two-files) to `/var/lib/tandem/apps/<app>`. They
   hold your secrets, and only `root` can read them.
2. Starts the data file, and waits until its services are running and healthy.
3. Pulls the images of the release file and starts the new release next to the
   old one. The server must be able to pull them, so log in there first for a
   private registry.
4. Waits until each `health_path` answers with a good status, for up to 2
   minutes.
5. Tells Traefik to switch every domain to the new release at once. With
   [`canary`](canary.md), the new release gets the traffic in steps instead.
6. [Watches the new release](rollback.md) for the `bake` time, while the old one
   keeps running. A first release is not watched.
7. Stops the old release, after at least the `drain` time for its open requests,
   and keeps it for [`tandem rollback`](commands.md#rollback). Older releases are
   removed.

All services of the release file, such as `web` and `api`, switch together, or
with `canary` in the [same steps](canary.md#limits). A file with only stateful
services just runs them, and leaves releases and domains alone.

When the new release fails, `deploy` shows the last lines of its logs and removes
it. The old release keeps serving, untouched. The same happens when Traefik does
not take the new routes. When the new release fails only later, with real
requests, Tandem [rolls back](rollback.md), and `deploy` ends with an error.

Keep these in mind:

- The old and new release run side by side for a while. Workers in both can take
  jobs, both use the same named volumes, and database changes must work with
  both versions.
- The data services are not part of a release. When you change one, `deploy`
  restarts it in place, so it is away for a moment.
- You cannot deploy while a release is still being watched.
- Only one deploy of an app can run at a time. Different apps can deploy at the
  same time.
- Two apps on one server cannot use the same `route`. It is an error.
- A one-off service that runs and stops, such as a migration, makes `deploy`
  fail, unless another service waits for it with `depends_on` and
  `condition: service_completed_successfully`.
- Once a deploy has started on the server, it goes on there even when you press
  Ctrl+C or the connection drops. Run [`tandem status`](commands.md#status) to
  see which release is live. If another deploy says that one is running, or that
  a release is still being watched, wait a little.

## The two files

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
