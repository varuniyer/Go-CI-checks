# CheckRunner

CheckRunner is a Go package for the check command of a Go repository, the program that `go run ./check` starts. It runs commands with their output in a log. It runs the checks at the same time and prints each log whole. It copies the checkout to a work directory and runs the check there, as user nobody when root starts it. It brings a repository's modules to their newest releases, apart from each module that go.mod replaces. The check commands of my repositories import it, so the code that they share stands in one place. The package holds Go's standard library alone.

## Quickstart

You need Go 1.27 or newer. A check that root starts also needs util-linux's `setpriv`, through which it runs as user nobody. The package is tested on Linux. It builds for macOS and Windows, where it is untested.

1. Clone this repository beside your repository, because `WorkDirectory` copies `../CheckRunner`, and add the module to your repository's go.mod:
   ```
   go mod edit -replace=varuniyer.net/CheckRunner=../CheckRunner
   go get varuniyer.net/CheckRunner@v0.0.0
   ```
2. Write `check/main.go` as [this repository's](check/main.go) does: `ExitOnFailure` around a `WorkDirectory` and a `RunUnprivileged` for the first run, and `InParallel` over your checks for the run of the copy.
3. Run the check. When root starts it, as on a throwaway machine, the checks run as user nobody:
   ```
   go run ./check
   ```

## Documentation

- The [functions](docs/functions.md) page explains what each function does and what a check command can rely on.
- The [builds](docs/builds.md) page explains this repository's own check.
