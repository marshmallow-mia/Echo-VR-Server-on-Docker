package echors

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is a parsed vMAJOR.MINOR.PATCH[-pre] tag.
type Version struct {
	Major, Minor, Patch int
	Pre                 string
}

// ParseVersion parses tags like v0.8.4 or v0.9.0-rc.1.
func ParseVersion(tag string) (Version, error) {
	s := strings.TrimPrefix(tag, "v")
	core, pre, _ := strings.Cut(s, "-")
	core, _, _ = strings.Cut(core, "+")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("not a version: %q", tag)
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil {
			return Version{}, fmt.Errorf("not a version: %q", tag)
		}
		n[i] = v
	}
	return Version{n[0], n[1], n[2], pre}, nil
}

// MustParseVersion is ParseVersion for constants.
func MustParseVersion(tag string) Version {
	v, err := ParseVersion(tag)
	if err != nil {
		panic(err)
	}
	return v
}

// Less orders versions; a pre-release sorts before its release.
func (v Version) Less(o Version) bool {
	if v.Major != o.Major {
		return v.Major < o.Major
	}
	if v.Minor != o.Minor {
		return v.Minor < o.Minor
	}
	if v.Patch != o.Patch {
		return v.Patch < o.Patch
	}
	if v.Pre == "" || o.Pre == "" {
		return v.Pre != "" && o.Pre == ""
	}
	return preLess(v.Pre, o.Pre)
}

// preLess orders pre-release labels as semver does: dot-separated parts,
// numbers numerically (rc.2 < rc.10), numbers before words.
func preLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		switch {
		case ea == nil && eb == nil:
			return na < nb
		case ea == nil:
			return true
		case eb == nil:
			return false
		}
		return pa[i] < pb[i]
	}
	return len(pa) < len(pb)
}

func (v Version) String() string {
	s := fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		s += "-" + v.Pre
	}
	return s
}

// SameRelease reports whether two version names are the same release: the
// store's tag ("v0.8.4") and what a running server reports ("0.8.4") differ in
// form.
func SameRelease(a, b string) bool {
	return strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v")
}
