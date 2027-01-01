// Command check runs the checks of this repository, which docs/builds.md describes, from the repository's root.
package main

import (
	"io"
	"os"
	"path/filepath"

	gochecker "varuniyer.net/GoChecker"
)

// unprivilegedFlag selects the run as nobody, and repositoryName names the repository's copy in the work directory.
const unprivilegedFlag, repositoryName = "-unprivileged", "repository"

func main() {
	gochecker.ExitOnFailure(func() error {
		if len(os.Args) == 3 && os.Args[1] == unprivilegedFlag {
			repository := filepath.Join(os.Args[2], repositoryName)
			forEachArchitecture := func(log io.Writer, arguments ...string) error {
				for _, architecture := range gochecker.Architectures {
					if err := gochecker.Run(log, repository, []string{"GOARCH=" + architecture}, "go", arguments...); err != nil {
						return err
					}
				}
				return nil
			}
			return gochecker.InParallel([]gochecker.Check{
				{Name: "static_checks", Body: func(log io.Writer) error {
					if err := gochecker.Gofmt(log, repository); err != nil {
						return err
					}
					if err := forEachArchitecture(log, "vet", "./..."); err != nil {
						return err
					}
					if err := gochecker.OutsideImports(log, repository, nil, nil, "./..."); err != nil {
						return err
					}
					return gochecker.Run(log, repository, nil, "go", "run", "golang.org/x/vuln/cmd/govulncheck@latest", "./...")
				}},
				{Name: "go test ./...", Body: func(log io.Writer) error { return gochecker.Run(log, repository, nil, "go", "test", "./...") }},
				{Name: "cross_builds", Body: func(log io.Writer) error { return forEachArchitecture(log, "build", "./...") }},
			})
		}
		work, err := gochecker.WorkDirectory(map[string]string{repositoryName: "."})
		if work != "" {
			defer os.RemoveAll(work)
		}
		if err != nil {
			return err
		}
		return gochecker.RunUnprivileged(work, unprivilegedFlag, work)
	})
}
