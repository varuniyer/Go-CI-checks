package checkrunner

import (
	"slices"
	"testing"
)

func TestRootRunsTheCopyThroughSetprivAndAnotherUserRunsItDirectly(t *testing.T) {
	t.Parallel()

	const copied, argument = "/var/tmp/c.1/check-program", "/var/tmp/c.1"

	for isRunByRoot, expected := range map[bool][]string{
		true:  {"setpriv", "--reuid=65534", "--regid=65534", "--clear-groups", "--no-new-privs", copied, argument},
		false: {copied, argument},
	} {
		commandLine := unprivilegedCommandLine(isRunByRoot, copied, []string{argument})
		if !slices.Equal(commandLine, expected) {
			t.Errorf("The command line is %q when isRunByRoot is %v.", commandLine, isRunByRoot)
		}
	}
}
