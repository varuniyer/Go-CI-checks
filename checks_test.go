package gocichecks

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInParallelPrintsEachLogWholeAndFailsWithAFailedCheck(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = write
	// The second check ends first, and its log still follows the first check's.
	release := make(chan struct{})
	failure := InParallel([]Check{
		{"slow", func(log io.Writer) error {
			<-release
			fmt.Fprintln(log, "the slow check's line")
			return nil
		}},
		{"failing", func(log io.Writer) error {
			defer close(release)
			fmt.Fprintln(log, "the failing check's line")
			return errors.New("the failing check's error")
		}},
	})
	os.Stdout = saved
	write.Close()
	printed, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}
	want := "=== The check slow passed.\nthe slow check's line\n=== The check failing failed.\nthe failing check's line\nthe failing check's error\n"
	if string(printed) != want || failure == nil {
		t.Errorf("InParallel printed %q with the error %v.", printed, failure)
	}
	if err := InParallel([]Check{{"passing", func(io.Writer) error { return nil }}}); err != nil {
		t.Errorf("A passed check gave the error %v.", err)
	}
}

func TestCommandsRunInTheirDirectoryWithTheirEnvironment(t *testing.T) {
	directory := t.TempDir()
	var log strings.Builder
	output, err := CapturedOutput(&log, directory, []string{"ADDED=value"}, "sh", "-c", "pwd; echo $ADDED; echo logged >&2; echo")
	if err != nil || output != directory+"\nvalue" || log.String() != "logged\n" {
		t.Errorf("CapturedOutput returned %q and logged %q with the error %v.", output, log.String(), err)
	}
	log.Reset()
	err = Run(&log, directory, nil, "sh", "-c", "echo printed; echo logged >&2; exit 3")
	if err == nil || err.Error() != "sh -c echo printed; echo logged >&2; exit 3: exit status 3" || log.String() != "printed\nlogged\n" {
		t.Errorf("Run logged %q with the error %v.", log.String(), err)
	}
}

func TestOutsideImportsAdmitsExactlyTheNamedPackages(t *testing.T) {
	work := t.TempDir()
	for name, content := range map[string]string{
		"library/go.mod":     "module example.org/library\n\ngo 1.27\n",
		"library/library.go": "package library\n\nconst Value = 7\n",
		"standard/go.mod":    "module example.org/standard\n\ngo 1.27\n",
		"standard/main.go":   "package main\n\nimport \"strings\"\n\nfunc main() { println(strings.ToUpper(\"a\")) }\n",
		"importer/go.mod":    "module example.org/importer\n\ngo 1.27\n\nrequire example.org/library v0.0.0\n\nreplace example.org/library => ../library\n",
		"importer/main.go":   "package main\n\nimport \"example.org/library\"\n\nfunc main() { println(library.Value) }\n",
	} {
		file := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		module   string
		admitted []string
		passes   bool
	}{
		{"standard", nil, true},
		{"importer", []string{"example.org/library"}, true},
		{"importer", nil, false},
		// A check that admits a package states that its program imports it.
		{"standard", []string{"example.org/library"}, false},
	} {
		var log strings.Builder
		err := OutsideImports(&log, filepath.Join(work, test.module), []string{"GOPROXY=off", "GOFLAGS=-mod=readonly"}, test.admitted, ".")
		if (err == nil) != test.passes {
			t.Errorf("The module %s with the admitted packages %q gave the error %v and the log %q.", test.module, test.admitted, err, log.String())
		}
		if test.module == "importer" && err != nil && !strings.Contains(err.Error(), "example.org/library") {
			t.Errorf("The failure %q leaves out the package.", err)
		}
	}
}
