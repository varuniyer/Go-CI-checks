# GoChecker

GoChecker is a Go package for the check command of a Go repository, the program that `go run ./check` starts. It runs commands with their output in a log. It runs the checks at the same time and prints each log whole. It copies the checkout to a work directory and runs the check there as user nobody. The check commands of my repositories import it, so the code that they share stands in one place. The package holds Go's standard library alone.

## Quickstart

You need Go 1.27 or newer on Linux, and root for a run of a check.

1. Clone this repository beside your repository, because `WorkDirectory` copies `../GoChecker`, and add the module to your repository's go.mod:
   ```
   go mod edit -replace=varuniyer.net/GoChecker=../GoChecker
   go get varuniyer.net/GoChecker@v0.0.0
   ```
2. Write `check/main.go` as [this repository's](check/main.go) does: `ExitOnFailure` around a `WorkDirectory` and a `RunUnprivileged` for the first run, and `InParallel` over your checks for the unprivileged one.
3. Run the check as root on a throwaway machine:
   ```
   go run ./check
   ```

## Documentation

- The [functions](docs/functions.md) page explains what each function does and what a check command can rely on.
- The [builds](docs/builds.md) page explains this repository's own check.
