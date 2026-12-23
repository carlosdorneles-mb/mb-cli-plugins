package catalog

import "strings"

// VersionLess orders version names by number, so that 9.0 comes before 10.0.
func VersionLess(a, b string) bool {
	for a != "" && b != "" {
		ca, ra := chunk(a)
		cb, rb := chunk(b)
		if ca != cb {
			da, db := isDigit(ca[0]), isDigit(cb[0])
			if da && db {
				ta, tb := strings.TrimLeft(ca, "0"), strings.TrimLeft(cb, "0")
				if len(ta) != len(tb) {
					return len(ta) < len(tb)
				}
				if ta != tb {
					return ta < tb
				}
			} else {
				return ca < cb
			}
		}
		a, b = ra, rb
	}
	return len(a) < len(b)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// chunk splits off the leading run of digits or of non-digits.
func chunk(s string) (head, rest string) {
	d := isDigit(s[0])
	i := 1
	for i < len(s) && isDigit(s[i]) == d {
		i++
	}
	return s[:i], s[i:]
}

// CompareInstalled orders have, a version read from the system, against
// target: negative when it is behind, positive when it is ahead. What a
// packager adds, a Debian epoch ("1:4.99") or a build ("4.99.0-245822"), does
// not count.
func CompareInstalled(have, target string) int {
	if have == "" {
		return 0
	}
	if _, v, ok := strings.Cut(have, ":"); ok {
		have = v
	}
	have, target = releaseOf(have), releaseOf(target)
	switch {
	case VersionLess(have, target):
		return -1
	case VersionLess(target, have):
		return 1
	}
	return 0
}

// releaseOf keeps the release numbers only, with 2.9.0 as 2.9: some tools
// print the short form.
func releaseOf(v string) string {
	if i := strings.IndexAny(v, "-+~"); i > 0 {
		v = v[:i]
	}
	for strings.HasSuffix(v, ".0") {
		v = strings.TrimSuffix(v, ".0")
	}
	return v
}
