package version

import (
	"runtime/debug"
	"testing"
)

func TestCommit(t *testing.T) {
	rev := debug.BuildSetting{Key: "vcs.revision", Value: "1a2b3c4d5e6f"}
	for want, s := range map[string][]debug.BuildSetting{
		"":              nil,
		"1a2b3c4":       {rev, {Key: "vcs.modified", Value: "false"}},
		"1a2b3c4-dirty": {rev, {Key: "vcs.modified", Value: "true"}},
	} {
		if got := commit(s); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
