// Package gochecker holds what the check commands of Go repositories share: commands that log, checks that run at the
// same time, a work directory with a copy of each source, and a run of the check there without root's privileges.
package gochecker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Architectures names the architectures that a check vets and builds for.
var Architectures = []string{"arm64", "amd64"}

// HomeName and TemporaryName are the directories of the work directory that serve as HOME and TMPDIR.
const (
	HomeName      = "home"
	TemporaryName = "tmp"
)

// nobody is the user and group ID of nobody on Fedora.
const nobody = 65534

// moduleDirectory is the directory of this module, which the go.mod of a source names as ../GoChecker.
const moduleDirectory = "GoChecker"

// PreparedCommand returns the command with its directory set and with the environment added to the process's own.
func PreparedCommand(directory string, env []string, name string, arguments ...string) *exec.Cmd {
	prepared := exec.CommandContext(context.Background(), name, arguments...)

	prepared.Dir, prepared.Env = directory, append(os.Environ(), env...)

	return prepared
}

// RunPrepared runs the command, and its failure names the command's arguments.
func RunPrepared(command *exec.Cmd) error {
	err := command.Run()
	if err != nil {
		return fmt.Errorf("%s: %w", strings.Join(command.Args, " "), err)
	}

	return nil
}

// Run runs the command in the directory with its output in the log.
func Run(log io.Writer, directory string, env []string, name string, arguments ...string) error {
	command := PreparedCommand(directory, env, name, arguments...)
	command.Stdout, command.Stderr = log, log

	return RunPrepared(command)
}

// CapturedOutput returns what the command prints. Its callers compare and join its text, which therefore has its
// final newlines trimmed.
func CapturedOutput(log io.Writer, directory string, env []string, name string, arguments ...string) (string, error) {
	command := PreparedCommand(directory, env, name, arguments...)

	var text strings.Builder

	command.Stdout, command.Stderr = &text, log

	err := RunPrepared(command)
	if err != nil {
		return "", err
	}

	return strings.TrimRight(text.String(), "\n"), nil
}

// A Check is one check of a repository, which writes what it runs to the log.
type Check struct {
	Body func(log io.Writer) error
	Name string
}

// InParallel runs every check at the same time. It then prints, in the list's order, each check's verdict and whole
// log, and it fails when a check failed.
func InParallel(checks []Check) error {
	logs := make([]*os.File, len(checks))
	results := make([]chan error, len(checks))

	for index, current := range checks {
		log, err := os.CreateTemp("", "log.")
		if err != nil {
			return fmt.Errorf("make the log of the check %s: %w", current.Name, err)
		}

		defer func() { _ = log.Close() }()

		logs[index], results[index] = log, make(chan error, 1)

		go func() {
			err := current.Body(log)
			if err != nil {
				_, _ = fmt.Fprintln(log, err)
			}

			results[index] <- err
		}()
	}

	var failed error

	for index, current := range checks {
		verdict := "passed"
		if <-results[index] != nil {
			verdict, failed = "failed", errors.New("a check failed")
		}

		_, err := fmt.Fprintf(os.Stdout, "=== The check %s %s.\n", current.Name, verdict)
		if err != nil {
			return fmt.Errorf("print the verdict of the check %s: %w", current.Name, err)
		}

		_, err = logs[index].Seek(0, io.SeekStart)
		if err != nil {
			return fmt.Errorf("rewind the log of the check %s: %w", current.Name, err)
		}

		_, err = io.Copy(os.Stdout, logs[index])
		if err != nil {
			return fmt.Errorf("print the log of the check %s: %w", current.Name, err)
		}
	}

	return failed
}

// runByRoot reports whether root runs this process. WorkDirectory and RunUnprivileged both ask it, so the owner of
// the work directory and the user of the copy agree.
func runByRoot() bool { return os.Geteuid() == 0 }

// WorkDirectory returns a directory outside /tmp, which is memory on Fedora. It holds a copy of each source under its
// name and a copy of this module beside them, and user nobody owns it when root makes it. The builds and tests of
// this process and its children write there.
func WorkDirectory(sources map[string]string) (string, error) {
	work, err := os.MkdirTemp("/var/tmp", "c.")
	if err != nil {
		return "", fmt.Errorf("make the work directory: %w", err)
	}

	copied := maps.Clone(sources)
	copied[moduleDirectory] = "../" + moduleDirectory

	for name, source := range copied {
		source, err = filepath.EvalSymlinks(source)
		if err == nil {
			err = Run(os.Stdout, "", nil, "cp", "-a", source, filepath.Join(work, name))
		}

		if err != nil {
			return work, err
		}
	}

	for _, name := range []string{HomeName, TemporaryName} {
		err = os.Mkdir(filepath.Join(work, name), 0o755)
		if err != nil {
			return work, fmt.Errorf("make the directory %s of the work directory: %w", name, err)
		}
	}

	if runByRoot() {
		err = Run(os.Stdout, "", nil, "chown", "-R", fmt.Sprintf("%d:%d", nobody, nobody), work)
		if err != nil {
			return work, err
		}
	}

	err = errors.Join(os.Chmod(work, 0o755), os.Setenv("CGO_ENABLED", "0"),
		os.Setenv("GOFLAGS", "-trimpath -buildvcs=false"))
	if err != nil {
		return work, fmt.Errorf("set the mode of the work directory and Go's environment: %w", err)
	}

	return work, nil
}

// unprivilegedCommandLine returns the command that runs the copied program with the arguments. Root runs it through
// util-linux's setpriv as nobody, with the primary group alone and with no_new_privs set, and another user runs it
// directly.
func unprivilegedCommandLine(isRunByRoot bool, copied string, arguments []string) []string {
	commandLine := append([]string{copied}, arguments...)
	if isRunByRoot {
		return append([]string{
			"setpriv", "--reuid=" + strconv.Itoa(nobody), "--regid=" + strconv.Itoa(nobody), "--clear-groups",
			"--no-new-privs",
		}, commandLine...)
	}

	return commandLine
}

// RunUnprivileged runs a copy of this program with the arguments, with HOME and TMPDIR in the work directory and
// without Go's paths and caches of the user who started it. A copy that root starts runs as nobody.
func RunUnprivileged(work string, arguments ...string) error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find the running program: %w", err)
	}

	program, err := os.ReadFile(executable)
	if err != nil {
		return fmt.Errorf("read the running program: %w", err)
	}
	// go run leaves the executable in a directory that only the user who runs it can enter.
	copied := filepath.Join(work, "check-program")

	err = os.WriteFile(copied, program, 0o755)
	if err != nil {
		return fmt.Errorf("copy the running program: %w", err)
	}

	err = os.Chmod(copied, 0o755)
	if err != nil {
		return fmt.Errorf("set the mode of the copied program: %w", err)
	}

	for _, name := range []string{"GOPATH", "GOCACHE", "GOMODCACHE", "XDG_CACHE_HOME"} {
		err = os.Unsetenv(name)
		if err != nil {
			return fmt.Errorf("unset %s: %w", name, err)
		}
	}

	commandLine := unprivilegedCommandLine(runByRoot(), copied, arguments)
	command := PreparedCommand("", []string{
		"HOME=" + filepath.Join(work, HomeName), "TMPDIR=" + filepath.Join(work, TemporaryName),
	}, commandLine[0], commandLine[1:]...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr

	return RunPrepared(command)
}

// Gofmt fails when the gofmt of the Go release on PATH would change a file of the directory.
func Gofmt(log io.Writer, directory string) error {
	goroot, err := CapturedOutput(log, directory, nil, "go", "env", "GOROOT")
	if err != nil {
		return err
	}

	unformatted, err := CapturedOutput(log, directory, nil, goroot+"/bin/gofmt", "-l", ".")
	if err == nil && unformatted != "" {
		err = errors.New("gofmt would change these files: " + unformatted)
	}

	return err
}

// UpdateModules brings each module that the directory's go.mod requires and leaves unreplaced to its newest release,
// with each module that such a release brings in, and tidies go.mod. It names those modules to go get, because
// go get -u asks the module proxy about a replaced module too and raises its version.
func UpdateModules(log io.Writer, directory string, env []string) error {
	named, isTidy := map[string]bool{}, false

	for {
		printed, err := CapturedOutput(log, directory, env, "go", "mod", "edit", "-json")
		if err != nil {
			return err
		}

		// go mod edit capitalizes each key, and encoding/json matches a key whatever its case.
		var goMod struct {
			Require []struct {
				Path string `json:"path"`
			} `json:"require"`
			Replace []struct {
				Old struct {
					Path string `json:"path"`
				} `json:"old"`
			} `json:"replace"`
		}

		err = json.Unmarshal([]byte(printed), &goMod)
		if err != nil {
			return fmt.Errorf("read the go.mod that go mod edit printed: %w", err)
		}

		replaced := map[string]bool{}
		for _, replacement := range goMod.Replace {
			replaced[replacement.Old.Path] = true
		}

		arguments := []string{"get"}

		for _, required := range goMod.Require {
			if !replaced[required.Path] && !named[required.Path] {
				arguments, named[required.Path] = append(arguments, required.Path+"@upgrade"), true
			}
		}

		// A later pass that names no module ends the loop, and the first pass tidies go.mod even when it names none.
		if len(arguments) > 1 {
			err = Run(log, directory, env, "go", arguments...)
		} else if isTidy {
			return nil
		}

		if err == nil {
			err = Run(log, directory, env, "go", "mod", "tidy")
		}

		if err != nil {
			return err
		}

		isTidy = true
	}
}

// OutsideImports fails unless the packages that the named packages of the directory compile in, from outside the
// standard library and the directory's module, are exactly the admitted ones.
func OutsideImports(log io.Writer, directory string, env, admitted []string, packages ...string) error {
	listed, err := CapturedOutput(log, directory, env, "go", append([]string{
		"list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{$.ImportPath}}{{end}}{{end}}",
	}, packages...)...)
	if err != nil {
		return err
	}

	outside := strings.Fields(listed)
	slices.Sort(outside)

	if !slices.Equal(outside, slices.Sorted(slices.Values(admitted))) {
		return fmt.Errorf("the packages from outside the standard library are %q, and the check admits %q", outside, admitted)
	}

	return nil
}

// ExitOnFailure runs the body. It exits with status 1 when the body fails, or when SIGINT, SIGTERM, or SIGHUP arrived
// during it.
func ExitOnFailure(body func() error) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)

	err := body()
	if err == nil && len(signals) > 0 {
		err = fmt.Errorf("the check received %s and stopped", <-signals)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "check:", err)
		os.Exit(1)
	}
}
