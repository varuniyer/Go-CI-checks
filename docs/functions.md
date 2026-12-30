# Functions

`Run` runs a command in a directory with its output in a log, and `CapturedOutput` returns what a command prints, with its final newlines trimmed. Each adds its environment to the process's own, and each names the command in its failure. `PreparedCommand` and `RunPrepared` are their two halves, for a command that needs a setting between them.

`InParallel` runs every `Check` at the same time, each with a log file of its own. It then prints, in the order of the list, a line that says whether the check passed, and the check's whole log. It fails when a check failed.

`WorkDirectory` makes a directory in `/var/tmp`. It copies each named source into it, and it copies `../Go-CI-checks` beside them, where the copy of a repository whose go.mod replaces the module with `../Go-CI-checks` finds it. It makes the directories `home` and `tmp`, gives the whole directory to user nobody, and sets `CGO_ENABLED=0` and `GOFLAGS=-trimpath -buildvcs=false` for the process.

`RunUnprivileged` copies the running program into the work directory and runs the copy with the given arguments as user nobody. The copy has nobody's primary group alone and `no_new_privs` set. Its `HOME` and `TMPDIR` are inside the work directory. It runs with `GOPATH`, `GOCACHE`, `GOMODCACHE`, and `XDG_CACHE_HOME` unset. A check command therefore runs itself again with an argument that selects the unprivileged checks.

`Gofmt` fails when the gofmt of the Go release on `PATH` would change a file of a directory. `Architectures` holds `arm64` and `amd64`.

`OutsideImports` lists, with `go list -deps`, the packages that the named packages of a directory compile in from outside the standard library and the directory's own module. It fails unless they are exactly the packages that the check admits, so a check that admits a package also states that its program imports it. Its failure names both lists. It takes an environment as `Run` does, so a check can list the packages of one architecture with `GOARCH`.

`ExitOnFailure` runs the check's body and exits with status 1 when the body fails, or when SIGINT, SIGTERM, or SIGHUP arrived during it.
