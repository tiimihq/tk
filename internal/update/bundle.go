package update

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Want is what a downloaded app must be before it may replace the running one.
type Want struct {
	BundleID string // the running app's; a different one is another channel or another app
	Version  string // the version the manifest offered
	TeamID   string // when set, the app must be signed by this Apple Developer team
}

// executables are the files every Tiimi app carries: the window and the per-workspace service.
var executables = []string{"Tiimi", "tk-service"}

// codesign runs the macOS signature check; a variable so tests can stand in for it.
var codesign = func(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "codesign", args...).CombinedOutput()
}

// VerifySignature checks the downloaded app's code signature before anything is swapped: valid and sealed, and when a
// team is named, made by that Apple Developer team. An unsigned app is refused. It is a variable only so tests that
// build unsigned stand-in apps can replace it.
var VerifySignature = func(app, team string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	args := []string{"--verify", "--deep", "--strict"}
	if team != "" {
		args = append(args, "-R", fmt.Sprintf(`=anchor apple generic and certificate leaf[subject.OU] = "%s"`, team))
	}
	if out, err := codesign(ctx, append(args, app)...); err != nil {
		if team != "" {
			return fmt.Errorf("The downloaded app is not signed by Tiimi's developer team: %s", firstLine(out, err))
		}
		return fmt.Errorf("The downloaded app's signature is not valid: %s", firstLine(out, err))
	}
	return nil
}

// CheckBundle refuses a downloaded app that is not the Tiimi release the manifest described. The archive's signature
// only proves the bytes came from the release key; this proves which release they are, so a validly signed older build,
// or the other channel's build, served by a compromised feed, cannot be installed in its place.
func CheckBundle(app string, want Want) error {
	if want.BundleID == "" || want.Version == "" {
		return errors.New("update: nothing to check the download against")
	}
	if fi, err := os.Lstat(app); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || !strings.HasSuffix(app, ".app") {
		return errors.New("The download is not an app.")
	}
	raw, err := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
	if err != nil {
		return errors.New("The downloaded app has no Info.plist.")
	}
	info, err := plistStrings(raw)
	if err != nil {
		return fmt.Errorf("The downloaded app's Info.plist cannot be read: %v", err)
	}
	if got := info["CFBundleIdentifier"]; got != want.BundleID {
		return fmt.Errorf("The download is a different app or release channel (%s, not %s).", orNone(got), want.BundleID)
	}
	if got := info["CFBundleShortVersionString"]; got != want.Version {
		return fmt.Errorf("The download is version %s, not the %s that was offered.", orNone(got), want.Version)
	}
	if info["CFBundleExecutable"] != "Tiimi" {
		return errors.New("The downloaded app does not start Tiimi.")
	}
	for _, name := range executables {
		fi, err := os.Lstat(filepath.Join(app, "Contents", "MacOS", name))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0 || fi.Size() == 0 {
			return fmt.Errorf("The downloaded app is missing %s.", name)
		}
	}
	// Metadata files from an archive that kept extended attributes ("._name") would break the signature's seal once
	// unpacked as ordinary files; say so plainly rather than as a signature failure after the swap.
	stray := ""
	_ = filepath.WalkDir(app, func(p string, d fs.DirEntry, err error) error {
		if err == nil && (strings.HasPrefix(d.Name(), "._") || d.Name() == "__MACOSX") {
			stray = p
			return fs.SkipAll
		}
		return nil
	})
	if stray != "" {
		return fmt.Errorf("The downloaded app contains a stray metadata file (%s); the release archive was made wrongly.", filepath.Base(stray))
	}
	return VerifySignature(app, want.TeamID)
}

// plistStrings reads the top-level string values of an XML property list. Tiimi writes its Info.plist as XML; a binary
// plist is refused rather than guessed at.
func plistStrings(raw []byte) (map[string]string, error) {
	if bytes.HasPrefix(raw, []byte("bplist")) {
		return nil, errors.New("a binary property list")
	}
	d := xml.NewDecoder(bytes.NewReader(raw))
	d.Strict = true
	out := map[string]string{}
	depth, key := 0, ""
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth != 3 { // plist > dict > key|string at the top level only
				if t.Name.Local == "dict" || t.Name.Local == "array" {
					key = ""
				}
				continue
			}
			var text string
			if t.Name.Local == "key" || t.Name.Local == "string" {
				if err := d.DecodeElement(&text, &t); err != nil {
					return nil, err
				}
				depth--
			}
			switch t.Name.Local {
			case "key":
				key = text
			case "string":
				if key != "" {
					out[key] = text
				}
				key = ""
			default:
				key = ""
			}
		case xml.EndElement:
			depth--
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no values")
	}
	return out, nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func firstLine(out []byte, err error) string {
	s := strings.TrimSpace(string(out))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return err.Error()
	}
	return s
}
