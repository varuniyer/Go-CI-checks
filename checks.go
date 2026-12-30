// Package gocichecks holds what the check commands of Go repositories share: commands that log, checks that run at the
// same time, a work directory with a copy of each source, and a run of the check as nobody.
package gocichecks

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// Architectures names the architectures that a check vets and builds for.
var Architectures = []string{"arm64", "amd64"}

// HomeName and TemporaryName are the directories of the work directory that serve as HOME and TMPDIR.
const HomeName, TemporaryName = "home", "tmp"

// nobody is the user and group ID of nobody on Fedora.
const nobody = 65534

// moduleDirectory is the directory of this module, which the go.mod of a source names as ../Go-CI-checks.
const moduleDirectory = "Go-CI-checks"

func PreparedCommand(directory string, env []string, name string, arguments ...string) *exec.Cmd {
	prepared := exec.Command(name, arguments...)
	prepared.Dir, prepared.Env = directory, append(os.Environ(), env...)
	return prepared
}

func RunPrepared(command *exec.Cmd) error {
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s: %w", strings.Join(command.Args, " "), err)
	}
	return nil
}

func Run(log io.Writer, directory string, env []string, name string, arguments ...string) error {
	command := PreparedCommand(directory, env, name, arguments...)
	command.Stdout, command.Stderr = log, log
	return RunPrepared(command)
}

// CapturedOutput returns what the command prints. Its callers compare and join its text, which therefore has its final newlines trimmed.
func CapturedOutput(log io.Writer, directory string, env []string, name string, arguments ...string) (string, error) {
	command := PreparedCommand(directory, env, name, arguments...)
	var text strings.Builder
	command.Stdout, command.Stderr = &text, log
	if err := RunPrepared(command); err != nil {
		return "", err
	}
	return strings.TrimRight(text.String(), "\n"), nil
}

// A Check is one check of a repository, which writes what it runs to the log.
type Check struct {
	Name string
	Body func(log io.Writer) error
}

func InParallel(checks []Check) error {
	logs := make([]*os.File, len(checks))
	results := make([]chan error, len(checks))
	for i, current := range checks {
		log, err := os.CreateTemp("", "log.")
		if err != nil {
			return err
		}
		defer log.Close()
		logs[i], results[i] = log, make(chan error, 1)
		go func() {
			err := current.Body(log)
			if err != nil {
				fmt.Fprintln(log, err)
			}
			results[i] <- err
		}()
	}
	var failed error
	for i, current := range checks {
		if <-results[i] == nil {
			fmt.Printf("=== The check %s passed.\n", current.Name)
		} else {
			fmt.Printf("=== The check %s failed.\n", current.Name)
			failed = errors.New("a check failed")
		}
		if _, err := logs[i].Seek(0, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.Copy(os.Stdout, logs[i]); err != nil {
			return err
		}
	}
	return failed
}

// WorkDirectory returns a directory that user nobody owns, outside /tmp, which is memory on Fedora. It holds a copy of each
// source under its name and a copy of this module beside them. The builds and tests of this process and its children
// write there.
func WorkDirectory(sources map[string]string) (string, error) {
	work, err := os.MkdirTemp("/var/tmp", "c.")
	if err != nil {
		return "", err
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
		if err := os.Mkdir(filepath.Join(work, name), 0o755); err != nil {
			return work, err
		}
	}
	return work, errors.Join(Run(os.Stdout, "", nil, "chown", "-R", fmt.Sprintf("%d:%d", nobody, nobody), work), os.Chmod(work, 0o755),
		os.Setenv("CGO_ENABLED", "0"), os.Setenv("GOFLAGS", "-trimpath -buildvcs=false"))
}

// RunUnprivileged runs a copy of this program with the arguments as nobody, with the primary group alone and with
// no_new_privs set.
func RunUnprivileged(work string, arguments ...string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	program, err := os.ReadFile(executable)
	if err != nil {
		return err
	}
	// go run leaves the executable in a directory that only the user who runs it can enter.
	copied := filepath.Join(work, "check-program")
	if err := os.WriteFile(copied, program, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(copied, 0o755); err != nil {
		return err
	}
	command := exec.Command(copied, arguments...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	command.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: nobody, Gid: nobody}}
	for _, name := range []string{"GOPATH", "GOCACHE", "GOMODCACHE", "XDG_CACHE_HOME"} {
		os.Unsetenv(name)
	}
	command.Env = append(os.Environ(), "HOME="+filepath.Join(work, HomeName), "TMPDIR="+filepath.Join(work, TemporaryName))
	finished := make(chan error)
	go func() {
		// no_new_privs belongs to a thread and passes to the processes that the thread starts. The thread ends with
		// this goroutine, which keeps it locked.
		runtime.LockOSThread()
		if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, 38 /* PR_SET_NO_NEW_PRIVS */, 1, 0); errno != 0 {
			finished <- errno
			return
		}
		finished <- command.Run()
	}()
	return <-finished
}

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

// OutsideImports fails unless the packages that the named packages of the directory compile in, from outside the
// standard library and the directory's module, are exactly the admitted ones.
func OutsideImports(log io.Writer, directory string, env, admitted []string, packages ...string) error {
	listed, err := CapturedOutput(log, directory, env, "go", append([]string{"list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{$.ImportPath}}{{end}}{{end}}"}, packages...)...)
	if err != nil {
		return err
	}
	outside := strings.Fields(listed)
	slices.Sort(outside)
	if !slices.Equal(outside, slices.Sorted(slices.Values(admitted))) {
		return fmt.Errorf("The packages from outside the standard library are %q, and the check admits %q.", outside, admitted)
	}
	return nil
}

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
