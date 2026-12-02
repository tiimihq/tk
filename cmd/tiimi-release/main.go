// Command tiimi-release makes the update signing key, signs a release's manifest, and checks a built app, for
// scripts/release-desktop.sh. The private key is read from a file outside the repository and never printed.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tiimihq/tk/internal/update"
)

const usage = `usage:
  tiimi-release keygen <private-key-file>        write a new key pair; prints the public key to stamp into builds
  tiimi-release public <private-key-file>        print the public key of an existing private key
  tiimi-release sign -version 1.2.3 -channel stable -archive Tiimi.zip -key <file> [-url ...] [-notes file] [-arch ""] -out stable.json
  tiimi-release check -app Tiimi.app -bundle-id dev.tiimi.app -version 1.2.3 [-team ABCDE12345]`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "tiimi-release:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "keygen":
		if len(args) != 2 {
			return errors.New(usage)
		}
		if _, err := os.Stat(args[1]); err == nil {
			return fmt.Errorf("%s exists; a new key would orphan every app that trusts the old one", args[1])
		}
		pub, priv, err := update.NewKey()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(args[1]), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(args[1], []byte(priv+"\n"), 0o600); err != nil {
			return err
		}
		fmt.Println(pub)
		return nil
	case "public":
		if len(args) != 2 {
			return errors.New(usage)
		}
		k, err := readKey(args[1])
		if err != nil {
			return err
		}
		fmt.Println(publicOf(k))
		return nil
	case "sign":
		fs := flag.NewFlagSet("sign", flag.ContinueOnError)
		version := fs.String("version", "", "")
		channel := fs.String("channel", "", "")
		archive := fs.String("archive", "", "")
		keyFile := fs.String("key", "", "")
		url := fs.String("url", "", "")
		notes := fs.String("notes", "", "a file holding the release notes")
		arch := fs.String("arch", "", "")
		name := fs.String("name", "", "")
		out := fs.String("out", "", "")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *out == "" || *keyFile == "" {
			return errors.New(usage)
		}
		k, err := readKey(*keyFile)
		if err != nil {
			return err
		}
		text := ""
		if *notes != "" {
			raw, err := os.ReadFile(*notes)
			if err != nil {
				return err
			}
			text = string(raw)
		}
		m, err := update.Sign(update.Release{Version: *version, Channel: *channel, Name: *name, Notes: text, Archive: *archive, URL: *url, Arch: *arch}, k)
		if err != nil {
			return err
		}
		return m.Write(*out)
	case "check":
		fs := flag.NewFlagSet("check", flag.ContinueOnError)
		app := fs.String("app", "", "")
		id := fs.String("bundle-id", "", "")
		version := fs.String("version", "", "")
		team := fs.String("team", "", "")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return update.CheckBundle(*app, update.Want{BundleID: *id, Version: *version, TeamID: *team})
	}
	return errors.New(usage)
}

type ed25519PrivateKey = ed25519.PrivateKey

func publicOf(k ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
}

func readKey(path string) (ed25519PrivateKey, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s can be read by other users; chmod 600 it first", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return update.ParsePrivateKey(string(raw))
}
