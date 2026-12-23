// Package safepath checks the names and relative paths a fleet declares
// before rasm joins them into paths it reads or writes.
package safepath

import "strings"

// IsName reports whether s can name one file or directory: not empty, not
// "." or "..", and without a path separator.
func IsName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\`)
}

// HasParent reports whether the slash-separated path p has a ".." segment,
// which could lead out of the directory p is joined to.
func HasParent(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}
