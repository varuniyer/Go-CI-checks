# Builds

`go run ./check` runs every check on a copy of the repository, with the newest stable Go. Started as root on a throwaway Fedora instance, it runs them as user nobody. [`check/`](../check/main.go) holds the commands of each check.

checks_test.go requires the lines that `InParallel` prints for a passed and a failed check, in the order of the list. It requires the directory, environment, output, and failure of `Run` and `CapturedOutput`. It runs `OutsideImports` on three scratch modules, one of which imports a package that the check leaves out.

checks_test.go runs `UpdateModules` against a module proxy on loopback that holds a newer version of every module. It requires the newest release of the unreplaced module and of the module that this release brings in, the replaced module at its version, and no request that names the replaced module. It also requires a failure for a newest release whose archive the proxy lacks.

Another test in checks_test.go makes a work directory and runs a copy of the test program there. It requires the copies of the sources and of this module. It requires the copy's arguments and its `HOME`, `TMPDIR`, `CGO_ENABLED`, and `GOFLAGS`, and it requires `GOPATH`, `GOCACHE`, `GOMODCACHE`, and `XDG_CACHE_HOME` to be unset. It requires the test's user, or nobody when root runs the test, as the user who runs the copy and owns the directory. commandline_internal_test.go requires the `setpriv` command line of a copy that root starts.
