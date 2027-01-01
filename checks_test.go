package gochecker_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gochecker "varuniyer.net/GoChecker"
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
	failure := gochecker.InParallel([]gochecker.Check{
		{Name: "slow", Body: func(log io.Writer) error {
			<-release

			_, _ = fmt.Fprintln(log, "the slow check's line")

			return nil
		}},
		{Name: "failing", Body: func(log io.Writer) error {
			defer close(release)

			_, _ = fmt.Fprintln(log, "the failing check's line")

			return errors.New("the failing check's error")
		}},
	})
	os.Stdout = saved

	err = write.Close()
	if err != nil {
		t.Fatal(err)
	}

	printed, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}

	want := "=== The check slow passed.\nthe slow check's line\n" +
		"=== The check failing failed.\nthe failing check's line\nthe failing check's error\n"
	if string(printed) != want || failure == nil {
		t.Errorf("InParallel printed %q with the error %v.", printed, failure)
	}

	err = gochecker.InParallel([]gochecker.Check{{Name: "passing", Body: func(io.Writer) error { return nil }}})
	if err != nil {
		t.Errorf("A passed check gave the error %v.", err)
	}
}

func TestCommandsRunInTheirDirectoryWithTheirEnvironment(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()

	var log strings.Builder

	output, err := gochecker.CapturedOutput(&log, directory, []string{"ADDED=value"},
		"sh", "-c", "pwd; echo $ADDED; echo logged >&2; echo")
	if err != nil || output != directory+"\nvalue" || log.String() != "logged\n" {
		t.Errorf("CapturedOutput returned %q and logged %q with the error %v.", output, log.String(), err)
	}

	log.Reset()

	err = gochecker.Run(&log, directory, nil, "sh", "-c", "echo printed; echo logged >&2; exit 3")
	if err == nil || err.Error() != "sh -c echo printed; echo logged >&2; exit 3: exit status 3" ||
		log.String() != "printed\nlogged\n" {
		t.Errorf("Run logged %q with the error %v.", log.String(), err)
	}
}

func TestOutsideImportsAdmitsExactlyTheNamedPackages(t *testing.T) {
	t.Parallel()

	const standard, importer = "standard", "importer"

	work := t.TempDir()
	for name, content := range map[string]string{
		"library/go.mod":     "module example.org/library\n\ngo 1.27\n",
		"library/library.go": "package library\n\nconst Value = 7\n",
		standard + "/go.mod": "module example.org/standard\n\ngo 1.27\n",
		standard + "/main.go": "package main\n\nimport \"strings\"\n\n" +
			"func main() { println(strings.ToUpper(\"a\")) }\n",
		importer + "/go.mod": "module example.org/importer\n\ngo 1.27\n\n" +
			"require example.org/library v0.0.0\n\nreplace example.org/library => ../library\n",
		importer + "/main.go": "package main\n\nimport \"example.org/library\"\n\nfunc main() { println(library.Value) }\n",
	} {
		file := filepath.Join(work, name)

		err := os.MkdirAll(filepath.Dir(file), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(file, []byte(content), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	for _, test := range []struct {
		module   string
		admitted []string
		passes   bool
	}{
		{standard, nil, true},
		{importer, []string{"example.org/library"}, true},
		{importer, nil, false},
		// A check that admits a package states that its program imports it.
		{standard, []string{"example.org/library"}, false},
	} {
		var log strings.Builder

		err := gochecker.OutsideImports(&log, filepath.Join(work, test.module),
			[]string{"GOPROXY=off", "GOFLAGS=-mod=readonly"}, test.admitted, ".")
		if (err == nil) != test.passes {
			t.Errorf("The module %s with the admitted packages %q gave the error %v and the log %q.",
				test.module, test.admitted, err, log.String())
		}

		if test.module == importer && err != nil && !strings.Contains(err.Error(), "example.org/library") {
			t.Errorf("The failure %q leaves out the package.", err)
		}
	}
}
