// Command check runs the checks of this repository, which docs/builds.md describes, from the repository's root.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	gochecker "varuniyer.net/GoChecker"
)

// unprivilegedFlag selects the run of the copied program, and repositoryName names the repository's copy in the work
// directory.
const unprivilegedFlag, repositoryName = "-unprivileged", "repository"

func main() {
	gochecker.ExitOnFailure(func() error {
		if len(os.Args) == 3 && os.Args[1] == unprivilegedFlag {
			repository := filepath.Join(os.Args[2], repositoryName)
			forEachArchitecture := func(log io.Writer, arguments ...string) error {
				for _, architecture := range gochecker.Architectures {
					err := gochecker.Run(log, repository, []string{"GOARCH=" + architecture}, "go", arguments...)
					if err != nil {
						return fmt.Errorf("for %s: %w", architecture, err)
					}
				}

				return nil
			}

			return gochecker.InParallel([]gochecker.Check{
				{Name: "static_checks", Body: func(log io.Writer) error {
					err := gochecker.Gofmt(log, repository)
					if err != nil {
						return fmt.Errorf("check the formatting: %w", err)
					}

					err = forEachArchitecture(log, "vet", "./...")
					if err != nil {
						return err
					}

					err = gochecker.OutsideImports(log, repository, nil, nil, "./...")
					if err != nil {
						return fmt.Errorf("check the imports: %w", err)
					}

					return gochecker.Run(log, repository, nil, "go", "run", "golang.org/x/vuln/cmd/govulncheck@latest", "./...")
				}},
				{Name: "go test ./...", Body: func(log io.Writer) error {
					err := gochecker.Run(log, repository, nil, "go", "test", "./...")
					if err != nil {
						return fmt.Errorf("run the tests: %w", err)
					}

					return nil
				}},
				{Name: "cross_builds", Body: func(log io.Writer) error { return forEachArchitecture(log, "build", "./...") }},
			})
		}

		work, err := gochecker.WorkDirectory(map[string]string{repositoryName: "."})
		if work != "" {
			defer func() { _ = os.RemoveAll(work) }()
		}

		if err != nil {
			return fmt.Errorf("prepare the work directory: %w", err)
		}

		return gochecker.RunUnprivileged(work, unprivilegedFlag, work)
	})
}
