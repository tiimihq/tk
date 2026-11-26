package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/localapi"
)

// tk tiimi secret-add <dir> <service> <label> [scope ...]
// tk tiimi secret-replace <dir> <id>
//
// The secret is read from the terminal without echo, or from standard input when it is piped. It is never
// an argument (a command line is visible to other processes and kept in shell history), and it is never
// printed. The service keeps it in the operating system's credential store.
func cmdTiimiSecret(ctx context.Context, verb string, rest []string) error {
	var method string
	var input map[string]any
	switch {
	case verb == "secret-add" && len(rest) >= 3:
		if _, ok := domain.SecretServices[rest[1]]; !ok {
			return fmt.Errorf("service must be github, linear, t3-code or other")
		}
		method = "secrets.add"
		input = map[string]any{"service": rest[1], "label": rest[2], "declaredScopes": rest[3:]}
	case verb == "secret-replace" && len(rest) == 2:
		method = "secrets.replace"
		input = map[string]any{"id": rest[1]}
	default:
		return fmt.Errorf("usage: tk tiimi secret-add <dir> <service: github|linear|t3-code|other> <label> [scope ...] | secret-replace <dir> <id>   (the secret is typed or piped, never an argument; list and remove: tk tiimi call <dir> secrets.list | secrets.remove)")
	}
	secret, err := readSecret(os.Stdin, os.Stderr, "Secret (input is hidden): ")
	if err != nil {
		return err
	}
	var b [8]byte
	if _, err = rand.Read(b[:]); err != nil {
		return err
	}
	input["operationId"] = "cli-" + hex.EncodeToString(b[:])
	input["secret"] = secret
	raw, _ := json.Marshal(input)

	client := localapi.NewClient(rest[0])
	hello, err := client.Call(ctx, localapi.Request{Protocol: domain.Protocol, Method: "hello"})
	if err != nil {
		return err
	}
	var identity localapi.Hello
	if err = json.Unmarshal(hello, &identity); err != nil {
		return err
	}
	result, err := client.Call(ctx, localapi.Request{Protocol: domain.Protocol, WorkspaceID: identity.WorkspaceID, Method: method, Input: raw})
	if err != nil {
		encoded, _ := json.Marshal(err)
		fmt.Fprintln(os.Stderr, string(encoded))
		return err
	}
	fmt.Println(string(result))
	return nil
}

// readSecret reads one secret: hidden from a terminal, or one line from a pipe.
func readSecret(in *os.File, prompt io.Writer, label string) (string, error) {
	if term.IsTerminal(int(in.Fd())) {
		fmt.Fprint(prompt, label)
		b, err := term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(prompt)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	return readSecretLine(in)
}

func readSecretLine(r io.Reader) (string, error) {
	line, err := bufio.NewReaderSize(io.LimitReader(r, 8192), 8192).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", fmt.Errorf("no secret was given")
	}
	return line, nil
}
