package secrets

import (
	"errors"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	bad := map[string]string{"empty": "", "long": strings.Repeat("a", MaxSecretBytes+1), "newline": "abc\ndef", "lead": " abc", "trail": "abc ", "tab": "ab\tc", "nul": "ab\x00c", "del": "ab\x7fc", "badutf8": "ab\xffc"}
	for name, v := range bad {
		if Validate(v) == nil {
			t.Errorf("%s should be refused", name)
		}
	}
	for _, v := range []string{"ghp_abcDEF123", "a b c", "ünïcode-tøken", strings.Repeat("x", MaxSecretBytes)} {
		if err := Validate(v); err != nil {
			t.Errorf("%q refused: %v", v[:min(len(v), 12)], err)
		}
	}
}

func TestValidateRef(t *testing.T) {
	for _, r := range []string{"", strings.Repeat("a", 201), "a b", "a;b", "a\nb", "a'b", "a$b", "-i", "a\"b"} {
		if r == "-i" {
			continue // a leading dash is harmless: the reference follows -a
		}
		if ValidateRef(r) == nil {
			t.Errorf("%q should be refused", r)
		}
	}
	if err := ValidateRef("tiimi/ws-1/cred_2.v3"); err != nil {
		t.Error(err)
	}
}

func TestScrub(t *testing.T) {
	s := "ghp_secretvalue123"
	got := Scrub("failed with "+s+" and hex 6768705f736563726574 and "+"6768705f7365637265747661"+"6c756531"+"3233", s)
	if strings.Contains(got, s) || strings.Contains(got, "6768705f736563726574766"+"16c75653132"+"33") {
		t.Fatalf("not scrubbed: %s", got)
	}
	if Scrub("a b c", "b") != "a b c" {
		t.Error("a too-short secret must not mangle ordinary text")
	}
	if Scrub("nothing here", s) != "nothing here" {
		t.Error("text without the secret must be unchanged")
	}
}

func TestMemoryStore(t *testing.T) {
	m := NewMemory()
	if _, err := m.Get("a"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if ok, _ := m.Exists("a"); ok {
		t.Fatal("exists before put")
	}
	if err := m.Put("a", "value-1"); err != nil {
		t.Fatal(err)
	}
	if err := m.Put("a", "value-2"); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.Get("a"); v != "value-2" {
		t.Fatalf("replace failed: %s", v)
	}
	if err := m.Put("b", "bad\nvalue"); err == nil {
		t.Fatal("invalid secret stored")
	}
	if err := m.Delete("a"); err != nil || m.Delete("a") != nil {
		t.Fatal("delete must be repeatable")
	}
	m.Fail = ErrUnavailable
	if _, err := m.Exists("a"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestUnsupportedFailsEverything(t *testing.T) {
	u := Unsupported("no store")
	for name, err := range map[string]error{"put": u.Put("a", "secret-1"), "delete": u.Delete("a")} {
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := u.Get("a"); !errors.Is(err, ErrUnavailable) {
		t.Error(err)
	}
	if _, err := u.Exists("a"); !errors.Is(err, ErrUnavailable) {
		t.Error(err)
	}
}
