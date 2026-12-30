# Builds

`go run ./check` starts as root on a throwaway Fedora instance, with the newest stable Go, and runs every check as user nobody on a copy of the repository. [`check/`](../check/main.go) holds the commands of each check.

checks_test.go requires the lines that `InParallel` prints for a passed and a failed check, in the order of the list. It requires the directory, environment, output, and failure of `Run` and `CapturedOutput`. It runs `OutsideImports` on three scratch modules, one of which imports a package that the check leaves out. `WorkDirectory` and `RunUnprivileged` need root, so they run in the check alone.
