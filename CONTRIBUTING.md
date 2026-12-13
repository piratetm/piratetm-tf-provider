# Contributing

Thank you for helping! Bug reports, missing features and pull requests are welcome.

## Before you start

* **Bugs**: open an issue with the provider and Terraform versions, the configuration (without secrets), what you
  expected and what happened. Run with `TF_LOG=DEBUG` and attach the relevant part of the log — check it holds no token.
* **Features**: open an issue first for anything larger than a fix, so we can agree on the resource design
  (names, what changes in place, what replaces the resource) before you write code.
* **Security issues**: do not open an issue; see [SECURITY.md](SECURITY.md).

## Layout

| Path | What |
|---|---|
| `internal/client` | The HTTP client of the PirateTM API: one file per area, plain Go types, no Terraform code |
| `internal/provider` | Resources and data sources (`resource_*.go`, `data_source_*.go`) and their tests |
| `internal/fakeapi` | In-memory stand-in for the API the tests run against |
| `examples/` | Examples embedded into the documentation (`examples/resources/<type>/resource.tf`, `import.sh`) |
| `templates/` | Documentation templates |
| `docs/` | Generated documentation — never edit by hand, run `make docs` |

## Conventions

* **English only** in code, comments, documentation, examples, commit messages and error messages.
* Every resource supports import. Ids of sub-resources are joined with `/` (`<server id>/<disk key>`), and any import
  id may be led by `<project id>/`.
* An argument the API cannot change in place uses `RequiresReplace` (or the `stateKnown` condition, so an imported
  resource adopts it instead of being replaced). Say in its description what changes in place and what replaces it.
* Never retry a request that creates something unless the API refused it before doing anything (the client handles
  this); after a timeout, find the new resource by its name instead of creating it again.
* Asynchronous work waits with `waitFor` and honours the resource's `timeouts` block. Save a partial state as soon as
  the resource exists, so a failed wait leaves it tainted rather than orphaned.
* Secrets are `Sensitive` and never logged.
* Every new resource or behaviour comes with a test in `internal/provider` against `internal/fakeapi`. Extend the fake
  with the answers the real API gives (field names, wrappers, status codes, asynchronous transitions).

## Checks

Run before you push:

```shell
make fmt lint test docs
git diff --exit-code docs/   # the generated docs are committed
```

CI runs the same checks on every pull request.

## Releases

Releases are tagged `vX.Y.Z` by the maintainers; GoReleaser builds and signs the binaries and the Terraform Registry
picks the release up. Note your change in `CHANGELOG.md` under *Unreleased*.
