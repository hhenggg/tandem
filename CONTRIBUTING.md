# Contributing

Thank you for helping. For anything bigger than a small fix, please open an issue
first, so we can agree on the idea before you write code.

## Build and test

You need Go 1.27.4 or newer. The tests need no server and no Docker. They put
fake commands, such as `ssh` and `docker`, on the `PATH`.

```sh
go build -o bin/tandem ./cmd/tandem
go test -race ./...
```

To set the version when building:

```sh
go build -ldflags "-X main.version=v0.1.0" -o bin/tandem ./cmd/tandem
```

CI also checks these. The last one needs
[golangci-lint](https://golangci-lint.run/) 2:

```sh
gofmt -l .
go vet ./...
golangci-lint run
```

## Where things are

| Folder | What is in it |
| --- | --- |
| `cmd/tandem` | The commands |
| `internal/config` | Reads and checks the compose file, and splits it in two |
| `internal/server` | The scripts that run on the server: over SSH, and the watcher |
| `docs` | The documentation |

## Style

- Use plain names and short code. Add an abstraction only when it is needed.
- Write a comment where the reason is not obvious, not for what the code says.
- Say what is wrong in an error, and what to do about it. Never show a secret.
- Add a test for each change, and update the documentation.

## Releases

For maintainers. Push a tag such as `v0.1.0`. GitHub Actions tests the code,
builds the downloads and makes a **draft** release, which you publish by hand.

Publishing it also updates the Homebrew formula. That needs the repository
`hhenggg/homebrew-tap`, and a deploy key that can write to it, saved as the
secret `HOMEBREW_TAP_DEPLOY_KEY`. A prerelease, such as `v0.2.0-rc1`, does not
change the formula.
