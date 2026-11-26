package main

import (
	"strings"
	"testing"
)

func TestReadSecretLine(t *testing.T) {
	got, err := readSecretLine(strings.NewReader("tok_abc123\nsecond line\n"))
	if err != nil || got != "tok_abc123" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err = readSecretLine(strings.NewReader("no-newline")); err != nil || got != "no-newline" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err = readSecretLine(strings.NewReader("crlf\r\n")); err != nil || got != "crlf" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err = readSecretLine(strings.NewReader("")); err == nil {
		t.Fatal("an empty input must be refused")
	}
	if _, err = readSecretLine(strings.NewReader("\n")); err == nil {
		t.Fatal("an empty line must be refused")
	}
}

func TestSecretCommandRefusesAnArgumentForTheSecret(t *testing.T) {
	// extra words after the label are scopes, and a replace takes exactly <dir> <id>: nothing in the
	// grammar accepts a secret as an argument
	if err := cmdTiimiSecret(nil, "secret-replace", []string{"/tmp/x", "id", "tok_leaked_on_the_command_line"}); err == nil || strings.Contains(err.Error(), "tok_leaked") {
		t.Fatalf("%v", err)
	}
	if err := cmdTiimiSecret(nil, "secret-add", []string{"/tmp/x", "slack", "label"}); err == nil {
		t.Fatal("unknown service accepted")
	}
}
