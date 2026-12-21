# Contributing to dibs

Open an [issue](https://github.com/sitapix/dibs/issues) for bugs and feature
ideas. For a bug, include your OS, the output of `dibs --version` and the
command that failed.

## Setup

You need Go 1.26.12 or newer.

```bash
git clone https://github.com/YOUR_USERNAME/dibs.git
cd dibs
make build
./dibs --help
```

## Before you open a pull request

```bash
make test   # go test -race ./...
make lint   # go vet and golangci-lint
```

Add or update tests for what you changed. dibs depends on the Go standard
library and `golang.org/x/net`; if you add a dependency, say why in the pull
request.

## Git hooks

`make setup` points `core.hooksPath` at `.githooks/`. It warns you first if
you already use another hooks directory.

- pre-commit runs `gofmt`, `go vet` and, if you have it, `golangci-lint`.
- pre-push runs `go build`, `go mod verify` and `go test -race -short ./...`.

Skip them with `--no-verify`.

## Demo GIF

[vhs](https://github.com/charmbracelet/vhs) renders `demo/demo.gif` from
`demo/demo.tape`:

```bash
brew install vhs
make build
vhs demo/demo.tape
```

Commit the tape and the GIF together.

## Releases

Run `make release-check` before you tag. It runs the hook checks plus the
full race test suite, `deadcode`, `govulncheck`, markdownlint, a `go mod tidy`
drift check and a build that confirms the version string. It needs network
access, and it tells you how to install any tool you're missing.

```bash
git tag -a v1.x.x -m "Release v1.x.x"
git push origin v1.x.x
```

CI builds the binaries, creates the GitHub release and updates the Homebrew
formula.
