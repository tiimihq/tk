package theme

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// rgba is a colour as 8-bit channels.
type rgba struct{ r, g, b, a uint8 }

// parseHex accepts #rgb, #rrggbb and #rrggbbaa and nothing else: no names, functions, variables or
// whitespace. That strictness is what keeps a colour from carrying anything but a colour.
func parseHex(s string) (rgba, error) {
	if len(s) == 0 || s[0] != '#' {
		return rgba{}, fmt.Errorf("a colour is written #rgb, #rrggbb or #rrggbbaa")
	}
	h := s[1:]
	for _, c := range h {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return rgba{}, fmt.Errorf("a colour is written #rgb, #rrggbb or #rrggbbaa")
		}
	}
	switch len(h) {
	case 3:
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]}) + "ff"
	case 6:
		h += "ff"
	case 8:
	default:
		return rgba{}, fmt.Errorf("a colour is written #rgb, #rrggbb or #rrggbbaa")
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return rgba{}, err
	}
	return rgba{uint8(v >> 24), uint8(v >> 16), uint8(v >> 8), uint8(v)}, nil
}

// canonical is the form that is compiled: lower case, six digits when opaque, eight when not.
func (c rgba) canonical() string {
	if c.a == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.r, c.g, c.b)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.r, c.g, c.b, c.a)
}

func (c rgba) luminance() float64 {
	f := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*f(c.r) + 0.7152*f(c.g) + 0.0722*f(c.b)
}

// contrast is the WCAG 2 contrast ratio of two opaque colours.
func contrast(a, b rgba) float64 {
	la, lb := a.luminance(), b.luminance()
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// ---- versions ----

type semver struct{ major, minor, patch int }

func parseSemver(s string) (semver, error) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, fmt.Errorf("%q is not a version like 1.2.3", s)
	}
	var v [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 9999 || (len(p) > 1 && p[0] == '0') || p != strconv.Itoa(n) {
			return semver{}, fmt.Errorf("%q is not a version like 1.2.3", s)
		}
		v[i] = n
	}
	return semver{v[0], v[1], v[2]}, nil
}

func (a semver) cmp(b semver) int {
	for _, p := range [][2]int{{a.major, b.major}, {a.minor, b.minor}, {a.patch, b.patch}} {
		if p[0] != p[1] {
			if p[0] < p[1] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// satisfies reports whether v is inside a range of space-separated clauses, all of which must hold. A
// clause is ^x.y.z, >=, >, <=, <, = or a bare version. Pre-release tags are not accepted in a range.
func satisfies(v semver, rng string) (bool, error) {
	clauses := strings.Fields(rng)
	if len(clauses) == 0 || len(clauses) > 4 {
		return false, fmt.Errorf("%q is not a version range", rng)
	}
	for _, c := range clauses {
		op, rest := "=", c
		for _, p := range []string{">=", "<=", ">", "<", "^", "="} {
			if strings.HasPrefix(c, p) {
				op, rest = p, strings.TrimPrefix(c, p)
				break
			}
		}
		w, err := parseSemver(rest)
		if err != nil {
			return false, fmt.Errorf("%q is not a version range", rng)
		}
		ok := false
		switch op {
		case "=":
			ok = v.cmp(w) == 0
		case ">":
			ok = v.cmp(w) > 0
		case ">=":
			ok = v.cmp(w) >= 0
		case "<":
			ok = v.cmp(w) < 0
		case "<=":
			ok = v.cmp(w) <= 0
		case "^":
			upper := semver{w.major + 1, 0, 0}
			if w.major == 0 {
				upper = semver{0, w.minor + 1, 0}
			}
			ok = v.cmp(w) >= 0 && v.cmp(upper) < 0
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}
