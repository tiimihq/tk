package theme

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"unicode/utf8"
)

// files is the contents of a package after the archive has been inspected, keyed by clean path.
type files map[string][]byte

// allowedPath says whether a package may contain a file with this name. The list is closed: anything
// else, whatever it is, makes the package invalid.
func allowedPath(name string) bool {
	switch name {
	case "manifest.json", "tokens.json":
		return true
	}
	dir, file := path.Split(name)
	if strings.Contains(file, "/") || file == "" || strings.HasPrefix(file, ".") {
		return false
	}
	ext := strings.ToLower(path.Ext(file))
	switch dir {
	case "previews/":
		return ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".webp"
	case "assets/":
		return ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".webp" || ext == ".woff2"
	}
	return false
}

func cleanName(n string) (string, error) {
	switch {
	case n == "" || !utf8.ValidString(n) || len(n) > 120:
		return "", fmt.Errorf("a file name is empty, not text or too long")
	case strings.ContainsAny(n, "\\\x00") || strings.HasPrefix(n, "/") || (len(n) > 1 && n[1] == ':'):
		return "", fmt.Errorf("a file name is absolute or uses a backslash")
	case strings.HasSuffix(n, "/"):
		return "", fmt.Errorf("a folder entry")
	}
	for _, seg := range strings.Split(n, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("a file name climbs out of the package or is not plain")
		}
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("a file name has a control character")
		}
	}
	return n, nil
}

// readArchive opens a zip from memory and reads every file under the limits, before anything is looked at.
// It never touches the file system: contents stay in memory and nothing is extracted.
func readArchive(data []byte) (files, []Finding) {
	var out []Finding
	bad := func(code, path, msg string) {
		out = append(out, Finding{Severity: Error, Code: code, Path: path, Message: msg})
	}
	if len(data) == 0 {
		bad("empty_archive", "", "The package is empty.")
		return nil, out
	}
	if len(data) > MaxArchiveBytes {
		bad("archive_too_large", "", fmt.Sprintf("The package is %d bytes; the most allowed is %d.", len(data), MaxArchiveBytes))
		return nil, out
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		bad("not_a_zip", "", "The package is not a readable zip archive.")
		return nil, out
	}
	if len(zr.File) == 0 {
		bad("empty_archive", "", "The package has no files.")
		return nil, out
	}
	if len(zr.File) > MaxEntries {
		bad("too_many_files", "", fmt.Sprintf("The package has %d files; the most allowed is %d.", len(zr.File), MaxEntries))
		return nil, out
	}
	got := files{}
	seen := map[string]bool{}
	var total int64
	for _, f := range zr.File {
		name, err := cleanName(f.Name)
		if err != nil {
			bad("unsafe_path", printable(f.Name), "A file has an unsafe name: "+err.Error()+".")
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			bad("duplicate_path", name, "Two files have the same name once case is ignored.")
			continue
		}
		seen[key] = true
		switch {
		case f.Mode()&os.ModeSymlink != 0 || f.Mode()&os.ModeType != 0:
			bad("not_a_regular_file", name, "A package may contain only regular files: no links or devices.")
			continue
		case f.Flags&1 != 0:
			bad("encrypted", name, "An encrypted file cannot be inspected.")
			continue
		case !allowedPath(name):
			bad("unsupported_file", name, "This file is not allowed. A package may hold manifest.json, tokens.json, previews/ images and assets/ images and fonts.")
			continue
		}
		limit := int64(MaxImageBytes)
		switch {
		case name == "manifest.json" || name == "tokens.json":
			limit = MaxJSONBytes
		case strings.HasSuffix(strings.ToLower(name), ".woff2"):
			limit = MaxFontBytes
		}
		if int64(f.UncompressedSize64) > limit {
			bad("file_too_large", name, fmt.Sprintf("This file declares %d bytes; the most allowed for it is %d.", f.UncompressedSize64, limit))
			continue
		}
		if f.UncompressedSize64 > ratioFloor && f.CompressedSize64 > 0 && f.UncompressedSize64/f.CompressedSize64 > MaxRatio {
			bad("archive_bomb", name, "This file expands far more than any real asset would.")
			continue
		}
		rc, err := f.Open()
		if err != nil {
			bad("unreadable_file", name, "This file cannot be read.")
			continue
		}
		// The declared size is not trusted: read one byte past the limit and count what really comes out.
		b, err := io.ReadAll(io.LimitReader(rc, limit+1))
		rc.Close()
		if err != nil {
			bad("unreadable_file", name, "This file cannot be read.")
			continue
		}
		if int64(len(b)) > limit {
			bad("file_too_large", name, fmt.Sprintf("This file is larger than the %d bytes allowed for it.", limit))
			continue
		}
		total += int64(len(b))
		if total > MaxTotalBytes {
			bad("archive_too_large", "", fmt.Sprintf("The files add up to more than %d bytes.", MaxTotalBytes))
			return nil, out
		}
		got[name] = b
	}
	for _, f := range out {
		if f.Severity == Error {
			return nil, out
		}
	}
	return got, out
}

// printable shortens and cleans a name for a message so it cannot carry anything but text.
func printable(s string) string {
	if !utf8.ValidString(s) {
		return "(not text)"
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			r = '?'
		}
		b.WriteRune(r)
		if b.Len() > 80 {
			b.WriteString("…")
			break
		}
	}
	return b.String()
}
