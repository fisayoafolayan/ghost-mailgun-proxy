# Contributing

Thanks for helping. Please read this before opening a pull request.

## Setup

You need Go 1.26.12 or newer, as set in `go.mod`. Go downloads the right toolchain automatically if your installed version is older. The race detector needs a C compiler.

## Before you open a pull request

Run these from the repository root. CI runs the same checks.

```bash
test -z "$(gofmt -l .)"
go vet ./...
go test -race ./...
staticcheck ./...
govulncheck ./...
```

## Guidelines

- All code lives under `internal/`, so the project exposes no public Go API. Keep it that way.
- Keep dependencies to a minimum. A new dependency needs a reason in the pull request description.
- Any change to what Ghost sees (routes, responses, status codes, or headers) needs a test and a `CHANGELOG.md` entry.
- Don't add code comments that explain what the code does. Name things so the code reads clearly. Explain decisions in the pull request description.
- Report security problems through the process in [SECURITY.md](SECURITY.md), not in a public issue or pull request.
