// Package version says which build this is, for both programs.
package version

import "runtime/debug"

// Number is the version of the release this tree is, or is on the way to. The packages take it from
// here (packaging/version.sh), and a release tag has to name it.
const Number = "0.10.0"

// Commit is the commit this was built from, short, with "-dirty" when the tree had changes; "" in a
// build outside a repository. Go puts it in by itself.
func Commit() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return commit(info.Settings)
}

func commit(settings []debug.BuildSetting) string {
	rev, dirty := "", false
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if rev != "" && dirty {
		rev += "-dirty"
	}
	return rev
}

// String is the version and the commit: 0.9.0 (1a2b3c4).
func String() string {
	if c := Commit(); c != "" {
		return Number + " (" + c + ")"
	}
	return Number
}
