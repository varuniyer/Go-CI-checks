# Functions

`Run` runs a command in a directory with its output in a log, and `CapturedOutput` returns what a command prints, with its final newlines trimmed. Each adds its environment to the process's own, and each names the command in its failure. `PreparedCommand` and `RunPrepared` are their two halves, for a command that needs a setting between them.

`InParallel` runs every `Check` at the same time, each with a log file of its own. It then prints, in the order of the list, a line that says whether the check passed, and the check's whole log. It fails when a check failed.

`WorkDirectory` makes a directory in `/var/tmp`. It copies each named source into it, and it copies `../GoChecker` beside them, where the copy of a repository whose go.mod replaces the module with `../GoChecker` finds it. It makes the directories `home` and `tmp`, and sets `CGO_ENABLED=0` and `GOFLAGS=-trimpath -buildvcs=false` for the process. When root runs it, it gives the whole directory to user nobody, and the directory of another user stays that user's.

`RunUnprivileged` copies the running program, which `os.Executable` names, into the work directory and runs the copy with the given arguments. Its `HOME` and `TMPDIR` are inside the work directory. It runs with `GOPATH`, `GOCACHE`, `GOMODCACHE`, and `XDG_CACHE_HOME` unset. When root runs it, the copy starts through util-linux's `setpriv --reuid=65534 --regid=65534 --clear-groups --no-new-privs`, so it runs as user nobody with nobody's primary group alone and `no_new_privs` set. Another user's copy runs directly, as that user. A check command therefore runs itself again with an argument that selects the checks of the copy.

`Gofmt` fails when the gofmt of the Go release on `PATH` would change a file of a directory. `Architectures` holds `arm64` and `amd64`.

`UpdateModules` brings the modules of a directory's go.mod to their newest releases, for a check that tests with them. It reads go.mod with `go mod edit -json`, names each required module that go.mod leaves unreplaced to `go get` with `@upgrade`, and then runs `go mod tidy`. A newer release can bring a module into go.mod that no earlier pass named, and the function repeats the three commands until a pass finds no such module. A replaced module keeps its version, and the go command sends no request about it. The function names the modules because `go get -u` asks the module proxy about a replaced module too and raises its version once the proxy holds a newer one. A newest release that the go command cannot fetch fails the update, where `go get -u` keeps the older version, so a check that passes has tested the newest release of each module that the function named. The function takes an environment as `Run` does.

`OutsideImports` lists, with `go list -deps`, the packages that the named packages of a directory compile in from outside the standard library and the directory's own module. It fails unless they are exactly the packages that the check admits, so a check that admits a package also states that its program imports it. Its failure names both lists. It takes an environment as `Run` does, so a check can list the packages of one architecture with `GOARCH`.

`ExitOnFailure` runs the check's body and exits with status 1 when the body fails, or when SIGINT, SIGTERM, or SIGHUP arrived during it.
