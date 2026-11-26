package domain

import (
	"strings"
	"testing"
)

var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")

func TestFileNamesKeepTheNameAndNothingThatActsAsAPath(t *testing.T) {
	for in, want := range map[string]string{
		"screenshot.png":                  "screenshot.png",
		"../../etc/passwd":                "passwd",
		`C:\Users\me\report.pdf`:          "report.pdf",
		"  .hidden.txt ":                  "hidden.txt",
		"a\x00b\nc.txt":                   "abc.txt",
		"invoice\u202Egpj.exe":            "invoicegpj.exe",
		"zero\u200bwidth.md":              "zerowidth.md",
		"":                                "attachment",
		"...":                             "attachment",
		"/":                               "attachment",
		"time:stamp.log":                  "timestamp.log",
		strings.Repeat("é", 150) + ".png": strings.Repeat("é", 98) + ".png",
	} {
		if got := CleanFileName(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	if n := CleanFileName(strings.Repeat("x", 246) + ".csv"); len(n) != MaxAttachmentName || !strings.HasSuffix(n, ".csv") {
		t.Fatalf("a 250-byte name is cut to 200 with its extension: %d %q", len(n), n)
	}
	if n := CleanFileName(strings.Repeat("x", 196) + ".csv"); len(n) != 200 {
		t.Fatalf("a 200-byte name is kept whole: %d", len(n))
	}
	if n := CleanFileName(strings.Repeat("x", 300) + ".csv"); len(n) != MaxAttachmentName || !strings.HasSuffix(n, ".csv") {
		t.Fatalf("%d %q", len(n), n)
	}
}

func TestAFilesTypeComesFromItsContentAndItsNameMustAgree(t *testing.T) {
	ok := []struct {
		name string
		data []byte
		want string
	}{
		{"shot.png", pngBytes, "image/png"},
		{"photo.JPG", []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00"), "image/jpeg"},
		{"doc.pdf", []byte("%PDF-1.7\n%..."), "application/pdf"},
		{"notes.txt", []byte("plain words\n"), "text/plain"},
		{"README", []byte("plain words\n"), "text/plain"},
		{"spec.md", []byte("<!-- a comment -->\n# Title\n"), "text/markdown"},
		{"data.csv", []byte("a,b\n1,2\n"), "text/csv"},
		{"data.json", []byte(`{"a":1}`), "application/json"},
		{"build.log", []byte("ok\n"), "text/plain"},
		{"bundle.zip", []byte("PK\x03\x04rest"), "application/zip"},
	}
	for _, c := range ok {
		if got, err := AttachmentType(c.name, c.data); err != nil || got != c.want {
			t.Errorf("%s: %q %v", c.name, got, err)
		}
	}
	bad := []struct {
		name, data, code string
	}{
		{"page.html", "<html><script>alert(1)</script></html>", "unsupported_attachment"},
		{"icon.svg", `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`, "unsupported_attachment"},
		{"icon.png", `<svg xmlns="http://www.w3.org/2000/svg"></svg>`, "mismatched_attachment"},
		{"shot.txt", string(pngBytes), "mismatched_attachment"},
		{"shot.jpg", string(pngBytes), "mismatched_attachment"},
		{"notes.png", "plain words", "mismatched_attachment"},
		{"tool.exe", "MZ\x90\x00\x03\x00\x00\x00", "unsupported_attachment"},
		{"latin1.txt", "caf\xe9 au lait", "invalid_attachment"},
		{"empty.txt", "", "invalid_attachment"},
		{"nul.txt", "a\x00b", "unsupported_attachment"},
	}
	for _, c := range bad {
		if _, err := AttachmentType(c.name, []byte(c.data)); code(err) != c.code {
			t.Errorf("%s: %v, want %s", c.name, err, c.code)
		}
	}
	if _, err := AttachmentType("page.html", []byte("<html></html>")); err == nil || !strings.Contains(err.Error(), "can carry scripts") {
		t.Fatalf("an HTML file is refused with the reason: %v", err)
	}
}
