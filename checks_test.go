package checkrunner_test

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	checkrunner "varuniyer.net/CheckRunner"
)

// TestInParallelPrintsEachLogWholeAndFailsWithAFailedCheck runs twice, because InParallel prints to the standard output
// of its process. The test's run reads what a copy of the test program prints, and the copy's run, which
// printingCopyVariable selects, calls InParallel.
func TestInParallelPrintsEachLogWholeAndFailsWithAFailedCheck(t *testing.T) {
	t.Parallel()

	const printingCopyVariable = "CHECKRUNNER_TEST_PRINTING_COPY"

	if os.Getenv(printingCopyVariable) != "" {
		// The second check ends first, and its log still follows the first check's.
		release := make(chan struct{})

		err := checkrunner.InParallel([]checkrunner.Check{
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
		if err == nil {
			t.Error("InParallel passed with a failed check.")
		}

		err = checkrunner.InParallel([]checkrunner.Check{{Name: "passing", Body: func(io.Writer) error { return nil }}})
		if err != nil {
			t.Errorf("A passed check gave the error %v.", err)
		}

		return
	}

	running, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	var printed strings.Builder

	err = checkrunner.Run(
		&printed, "", []string{printingCopyVariable + "=selected"}, running, "-test.run=^"+t.Name()+"$", "-test.count=1")
	// The test program's verdict follows the lines of InParallel.
	if err != nil || !strings.HasPrefix(printed.String(), "=== The check slow passed.\nthe slow check's line\n"+
		"=== The check failing failed.\nthe failing check's line\nthe failing check's error\n"+
		"=== The check passing passed.\n") {
		t.Errorf("The copy printed %q with the error %v.", printed.String(), err)
	}
}

func TestCommandsRunInTheirDirectoryWithTheirEnvironment(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()

	var log strings.Builder

	output, err := checkrunner.CapturedOutput(&log, directory, []string{"ADDED=value"},
		"sh", "-c", "pwd; echo $ADDED; echo logged >&2; echo")
	if err != nil || output != directory+"\nvalue" || log.String() != "logged\n" {
		t.Errorf("CapturedOutput returned %q and logged %q with the error %v.", output, log.String(), err)
	}

	log.Reset()

	err = checkrunner.Run(&log, directory, nil, "sh", "-c", "echo printed; echo logged >&2; exit 3")
	if err == nil || err.Error() != "sh -c echo printed; echo logged >&2; exit 3: exit status 3" ||
		log.String() != "printed\nlogged\n" {
		t.Errorf("Run logged %q with the error %v.", log.String(), err)
	}
}

// writeFiles writes each file under the directory, inside the directories that the file's name holds.
func writeFiles(t *testing.T, directory string, files map[string]string) {
	t.Helper()

	for name, content := range files {
		file := filepath.Join(directory, name)

		err := os.MkdirAll(filepath.Dir(file), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(file, []byte(content), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestOutsideImportsAdmitsExactlyTheNamedPackages(t *testing.T) {
	t.Parallel()

	const standard, importer = "standard", "importer"

	work := t.TempDir()
	writeFiles(t, work, map[string]string{
		"library/go.mod":     "module example.org/library\n\ngo 1.27\n",
		"library/library.go": "package library\n\nconst Value = 7\n",
		standard + "/go.mod": "module example.org/standard\n\ngo 1.27\n",
		standard + "/main.go": "package main\n\nimport \"strings\"\n\n" +
			"func main() { println(strings.ToUpper(\"a\")) }\n",
		importer + "/go.mod": "module example.org/importer\n\ngo 1.27\n\n" +
			"require example.org/library v0.0.0\n\nreplace example.org/library => ../library\n",
		importer + "/main.go": "package main\n\nimport \"example.org/library\"\n\nfunc main() { println(library.Value) }\n",
	})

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

		err := checkrunner.OutsideImports(&log, filepath.Join(work, test.module),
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

// TestUpdateModulesNamesTheUnreplacedModulesAlone serves a module proxy that holds a newer version of every module,
// the replaced one included, and requires each request of the go command to name another module than the replaced one.
func TestUpdateModulesNamesTheUnreplacedModulesAlone(t *testing.T) {
	t.Parallel()

	const importer, stopped, goLine, oldest = "importer", "stopped", "\n\ngo 1.27\n", "v1.0.0"

	work := t.TempDir()
	files := map[string]string{
		"replaced/go.mod":      "module example.org/replaced" + goLine,
		"replaced/replaced.go": "package replaced\n\nconst Value = 7\n",
		importer + "/go.mod": "module example.org/importer" + goLine + "\nrequire (\n" +
			"\texample.org/published " + oldest + "\n\texample.org/replaced v0.0.0\n)\n\n" +
			"replace example.org/replaced => ../replaced\n",
		importer + "/main.go": "package main\n\nimport (\n\t\"example.org/published\"\n\t\"example.org/replaced\"\n)\n\n" +
			"func main() { println(published.Value, replaced.Value) }\n",
		stopped + "/go.mod": "module example.org/stopped" + goLine + "\nrequire example.org/incomplete " + oldest + "\n",
		stopped + "/main.go": "package main\n\nimport \"example.org/incomplete\"\n\n" +
			"func main() { println(incomplete.Value) }\n",
	}

	// The proxy holds the four files of the GOPROXY protocol for each version, apart from the last version's archive.
	// The newer version of the published module imports a module that the importer's go.mod leaves out.
	for _, version := range []struct {
		module, version, requirement, source string
		hasArchive                           bool
	}{
		{"example.org/published", oldest, "", "package published\n\nconst Value = 1\n", true},
		{
			"example.org/published", "v1.1.0", "\nrequire example.org/brought " + oldest + "\n",
			"package published\n\nimport \"example.org/brought\"\n\nconst Value = brought.Value\n", true,
		},
		{"example.org/brought", oldest, "", "package brought\n\nconst Value = 2\n", true},
		{"example.org/brought", "v1.2.0", "", "package brought\n\nconst Value = 3\n", true},
		{"example.org/replaced", "v1.5.0", "", "package replaced\n\nconst Value = 8\n", true},
		{"example.org/incomplete", oldest, "", "package incomplete\n\nconst Value = 4\n", true},
		{"example.org/incomplete", "v1.1.0", "", "package incomplete\n\nconst Value = 5\n", false},
	} {
		goMod := "module " + version.module + goLine + version.requirement
		served := "proxy/" + version.module + "/@v/"
		files[served+"list"] += version.version + "\n"
		files[served+version.version+".info"] = `{"Version":"` + version.version + `","Time":"2027-01-01T00:00:00Z"}`
		files[served+version.version+".mod"] = goMod

		if !version.hasArchive {
			continue
		}

		var archive strings.Builder

		writer := zip.NewWriter(&archive)
		for name, content := range map[string]string{"go.mod": goMod, path.Base(version.module) + ".go": version.source} {
			file, err := writer.Create(version.module + "@" + version.version + "/" + name)
			if err != nil {
				t.Fatal(err)
			}

			_, err = io.WriteString(file, content)
			if err != nil {
				t.Fatal(err)
			}
		}

		err := writer.Close()
		if err != nil {
			t.Fatal(err)
		}

		files[served+version.version+".zip"] = archive.String()
	}

	writeFiles(t, work, files)

	var (
		requestsLock sync.Mutex
		requests     []string
	)

	proxy := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requestsLock.Lock()

		requests = append(requests, request.URL.Path)

		requestsLock.Unlock()

		http.FileServer(http.Dir(filepath.Join(work, "proxy"))).ServeHTTP(response, request)
	}))
	t.Cleanup(proxy.Close)

	// The module cache is the test's own, and its files stay writable for the removal of the test's directory.
	env := []string{
		"GOPROXY=" + proxy.URL, "GOSUMDB=off", "GOFLAGS=-modcacherw", "GOMODCACHE=" + filepath.Join(work, "modcache"),
	}

	var log strings.Builder

	err := checkrunner.UpdateModules(&log, filepath.Join(work, importer), env)
	if err != nil {
		t.Fatalf("UpdateModules gave the error %v and the log %q.", err, log.String())
	}

	updated, err := checkrunner.CapturedOutput(&log, filepath.Join(work, importer), env, "go", "mod", "edit", "-print")
	if err != nil {
		t.Fatal(err)
	}

	// The second line shows a second pass, which raises the module that the first pass brought in at v1.0.0.
	for _, line := range []string{
		"\texample.org/published v1.1.0", "require example.org/brought v1.2.0 // indirect",
		"\texample.org/replaced v0.0.0", "replace example.org/replaced => ../replaced",
	} {
		if !strings.Contains(updated, line) {
			t.Errorf("The updated go.mod %q lacks the line %q.", updated, line)
		}
	}

	requestsLock.Lock()
	asked := strings.Join(requests, "\n")
	requestsLock.Unlock()

	if !strings.Contains(asked, "/example.org/published/") || strings.Contains(asked, "/example.org/replaced/") {
		t.Errorf("The go command sent the requests %q.", asked)
	}

	// A newest release whose archive the proxy lacks stops the update, where go get -u would keep the older version.
	err = checkrunner.UpdateModules(&log, filepath.Join(work, stopped), env)
	if err == nil {
		t.Errorf("UpdateModules passed over a version without its archive, with the log %q.", log.String())
	}
}

// TestTheCopyRunsInTheWorkDirectoryWithItsEnvironment runs twice. The test's run makes a work directory and runs a
// copy of the test program, and the copy's run, which copyVariable selects, prints what it runs with.
func TestTheCopyRunsInTheWorkDirectoryWithItsEnvironment(t *testing.T) {
	const copyVariable, sourceName = "CHECKRUNNER_TEST_COPY", "source"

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

	work, err := checkrunner.WorkDirectory(map[string]string{sourceName: source})
	if work != "" {
		t.Cleanup(func() { _ = os.RemoveAll(work) })
	}

	if err != nil {
		t.Fatal(err)
	}

	// The test runs in this module's directory, which the work directory holds as a copy beside the source's.
	for original, copied := range map[string]string{source: sourceName, ".": "CheckRunner"} {
		var differences strings.Builder

		err = checkrunner.Run(&differences, "", nil, "diff", "-r", original, filepath.Join(work, copied))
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
	err = checkrunner.RunUnprivileged(work, testFilter, "-test.count=1")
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
		"user": strconv.Itoa(user), "HOME": filepath.Join(work, checkrunner.HomeName),
		"TMPDIR": filepath.Join(work, checkrunner.TemporaryName), "CGO_ENABLED": "0",
		"GOFLAGS": "-trimpath -buildvcs=false",
	}
	if !maps.Equal(observed, expected) {
		t.Errorf("The copy ran with %q, and the test expects %q.", observed, expected)
	}

	// ls -n prints a file's numeric owner as its third field.
	for _, name := range []string{
		"", checkrunner.HomeName, checkrunner.TemporaryName, sourceName + "/file", "CheckRunner",
	} {
		listed, err := checkrunner.CapturedOutput(io.Discard, work, nil, "ls", "-dn", filepath.Join(work, name))
		if fields := strings.Fields(listed); err != nil || len(fields) < 3 || fields[2] != strconv.Itoa(user) {
			t.Errorf("ls printed %q for %q of the work directory with the error %v, "+
				"and the test expects user %d to own it.", listed, name, err, user)
		}
	}
}
