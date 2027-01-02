package gochecker_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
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

// TestTheCopyRunsInTheWorkDirectoryWithItsEnvironment runs twice. The test's run makes a work directory and runs a
// copy of the test program, and the copy's run, which copyVariable selects, prints what it runs with.
func TestTheCopyRunsInTheWorkDirectoryWithItsEnvironment(t *testing.T) {
	const copyVariable, sourceName = "GOCHECKER_TEST_COPY", "source"

	variables := []string{"HOME", "TMPDIR", "CGO_ENABLED", "GOFLAGS", "GOPATH", "GOCACHE", "GOMODCACHE", "XDG_CACHE_HOME"}

	if os.Getenv(copyVariable) != "" {
		running, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}

		observed := map[string]string{
			"program": running, "arguments": strings.Join(os.Args[1:], " "), "user": strconv.Itoa(os.Geteuid()),
		}

		for _, name := range variables {
			value, isSet := os.LookupEnv(name)
			if isSet {
				observed[name] = value
			}
		}

		encoded, err := json.Marshal(observed)
		if err != nil {
			t.Fatal(err)
		}

		_, _ = fmt.Fprintln(os.Stdout, string(encoded))

		return
	}

	source := t.TempDir()

	err := os.WriteFile(filepath.Join(source, "file"), []byte("a source's file"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(copyVariable, "selected")
	// WorkDirectory and RunUnprivileged change the process's environment, and t.Setenv restores these variables when the
	// test ends.
	for _, name := range variables {
		t.Setenv(name, "the test's "+name)
	}

	work, err := gochecker.WorkDirectory(map[string]string{sourceName: source})
	if work != "" {
		t.Cleanup(func() { _ = os.RemoveAll(work) })
	}

	if err != nil {
		t.Fatal(err)
	}

	// The test runs in this module's directory, which the work directory holds as a copy beside the source's.
	for original, copied := range map[string]string{source: sourceName, ".": "GoChecker"} {
		var differences strings.Builder

		err = gochecker.Run(&differences, "", nil, "diff", "-r", original, filepath.Join(work, copied))
		if err != nil {
			t.Errorf("The copy %s differs from %s with the error %v: %s", copied, original, err, differences.String())
		}
	}

	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	saved := os.Stdout
	os.Stdout = write
	testFilter := "-test.run=^" + t.Name() + "$"
	err = gochecker.RunUnprivileged(work, testFilter, "-test.count=1")
	os.Stdout = saved

	if err != nil {
		t.Fatal(err)
	}

	err = write.Close()
	if err != nil {
		t.Fatal(err)
	}

	printed, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}

	// The copy's first line is its own, and the test program's verdict follows it.
	encoded, _, _ := strings.Cut(string(printed), "\n")

	var observed map[string]string

	err = json.Unmarshal([]byte(encoded), &observed)
	if err != nil {
		t.Fatalf("The copy printed %q: %v", printed, err)
	}

	// Root's copy runs as nobody, whose ID on Fedora is 65534, in a directory that nobody owns. Another user's copy
	// runs as that user in a directory of that user's.
	user := os.Geteuid()
	if user == 0 {
		user = 65534
	}

	expected := map[string]string{
		"program": filepath.Join(work, "check-program"), "arguments": testFilter + " -test.count=1",
		"user": strconv.Itoa(user), "HOME": filepath.Join(work, gochecker.HomeName),
		"TMPDIR": filepath.Join(work, gochecker.TemporaryName), "CGO_ENABLED": "0",
		"GOFLAGS": "-trimpath -buildvcs=false",
	}
	if !maps.Equal(observed, expected) {
		t.Errorf("The copy ran with %q, and the test expects %q.", observed, expected)
	}

	// ls -n prints a file's numeric owner as its third field.
	for _, name := range []string{"", gochecker.HomeName, gochecker.TemporaryName, sourceName + "/file", "GoChecker"} {
		listed, err := gochecker.CapturedOutput(io.Discard, work, nil, "ls", "-dn", filepath.Join(work, name))
		if fields := strings.Fields(listed); err != nil || len(fields) < 3 || fields[2] != strconv.Itoa(user) {
			t.Errorf("ls printed %q for %q of the work directory with the error %v, "+
				"and the test expects user %d to own it.", listed, name, err, user)
		}
	}
}
