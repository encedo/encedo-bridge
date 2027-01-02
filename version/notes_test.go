package version

import (
	"os"
	"regexp"
	"testing"
)

// The release notes are written by hand: those of the last version must not go out with this one.
func TestReleaseNotes(t *testing.T) {
	b, err := os.ReadFile("../packaging/release-notes.md")
	if err != nil {
		t.Fatal(err)
	}
	files := regexp.MustCompile(`encedo-bridge-(?:cli-)?(\d+\.\d+\.\d+)-`).FindAllSubmatch(b, -1)
	if len(files) == 0 {
		t.Fatal("the release notes name no package")
	}
	for _, f := range files {
		if string(f[1]) != Number {
			t.Errorf("the release notes name %s, this is %s", f[0], Number)
		}
	}
}
