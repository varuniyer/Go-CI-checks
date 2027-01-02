// Command check runs the checks of this repository, which docs/builds.md describes, from the repository's root.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	checkrunner "varuniyer.net/CheckRunner"
)

// unprivilegedFlag selects the run of the copied program, and repositoryName names the repository's copy in the work
// directory.
const unprivilegedFlag, repositoryName = "-unprivileged", "repository"

func main() {
	checkrunner.ExitOnFailure(func() error {
		if len(os.Args) == 3 && os.Args[1] == unprivilegedFlag {
			repository := filepath.Join(os.Args[2], repositoryName)
			forEachArchitecture := func(log io.Writer, architectures []string, arguments ...string) error {
				for _, architecture := range architectures {
					err := checkrunner.Run(log, repository, []string{"GOARCH=" + architecture}, "go", arguments...)
					if err != nil {
						return fmt.Errorf("for %s: %w", architecture, err)
					}
				}

				return nil
			}

			return checkrunner.InParallel([]checkrunner.Check{
				{Name: "static_checks", Body: func(log io.Writer) error {
					// StaticChecker vets the code for runtime.GOARCH.
					err := forEachArchitecture(log, slices.DeleteFunc(checkrunner.Architectures(),
						func(architecture string) bool { return architecture == runtime.GOARCH }), "vet", "./...")
					if err != nil {
						return err
					}

					err = checkrunner.OutsideImports(log, repository, nil, nil, "./...")
					if err != nil {
						return fmt.Errorf("check the imports: %w", err)
					}

					return checkrunner.Run(log, repository, nil, "go", "run", "golang.org/x/vuln/cmd/govulncheck@latest", "./...")
				}},
				{Name: "go test ./...", Body: func(log io.Writer) error {
					err := checkrunner.Run(log, repository, nil, "go", "test", "./...")
					if err != nil {
						return fmt.Errorf("run the tests: %w", err)
					}

					return nil
				}},
				{Name: "cross_builds", Body: func(log io.Writer) error {
					return forEachArchitecture(log, checkrunner.Architectures(), "build", "./...")
				}},
			})
		}

		work, err := checkrunner.WorkDirectory(map[string]string{repositoryName: "."})
		if work != "" {
			defer func() { _ = os.RemoveAll(work) }()
		}

		if err != nil {
			return fmt.Errorf("prepare the work directory: %w", err)
		}

		return checkrunner.RunUnprivileged(work, unprivilegedFlag, work)
	})
}
