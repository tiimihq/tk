package domain

import (
	"bytes"
	"net/http"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Rich content, attachments and drafts (B019).
//
// Content: an issue's description is Markdown, a bounded subset ("Tiimi Markdown", version ContentVersion): headings,
// paragraphs, bold, italic, inline code, fenced code blocks, bullet, numbered and check lists, quotes, rules, links and
// attachment references. Anything outside it (raw HTML, a script link, a remote image) is shown as text and never
// interpreted. Because the stored form is the Markdown itself, an agent reads exactly what a person wrote, and text a
// CLI wrote renders as it reads. ContentVersion moves when the subset changes, with a migration for stored text.
//
// Attachments are files on an issue, stored in the workspace database so a backup and a restore carry them. A file is
// identified by an ID and a SHA-256 of its bytes, its name is cleaned, and its type is decided from its content, not
// from what the name or the sender claims. Attachments are never deleted: detaching takes one off the issue and keeps
// the bytes, so a brief frozen for a run that referenced it can still be resolved.

const (
	ContentVersion = 1

	MaxAttachmentBytes      = 10 << 20
	MaxAttachmentsPerIssue  = 100
	MaxWorkspaceAttachments = 1 << 30
	MaxAttachmentName       = 200
	MaxDetachReason         = 500
	MaxDraftBytes           = 400 << 10
	DraftNew                = "new"
	// MaxAttachmentRequestSize bounds an attachments.add request: a 10 MiB file is about 13.4 MiB as base64.
	MaxAttachmentRequestSize = 14 << 20
	MaxDraftRequestSize      = MaxDraftBytes + 16<<10
)

// AttachmentTypes are the kinds of file an issue can carry, by the media type their content shows. Images are raster
// formats a browser can show safely; SVG, HTML, scripts and executables are not accepted.
var AttachmentTypes = map[string][]string{
	"image/png":        {".png"},
	"image/jpeg":       {".jpg", ".jpeg"},
	"image/gif":        {".gif"},
	"image/webp":       {".webp"},
	"application/pdf":  {".pdf"},
	"text/plain":       {".txt", ".log", ".diff", ".patch", ""},
	"text/markdown":    {".md", ".markdown"},
	"text/csv":         {".csv"},
	"application/json": {".json"},
	"application/zip":  {".zip"},
}

// Attachment describes a file; its bytes are fetched separately.
type Attachment struct {
	ID           string  `json:"id"`
	IssueID      string  `json:"issueId"`
	Name         string  `json:"name"`
	Mime         string  `json:"mime"`
	Size         int64   `json:"size"`
	SHA256       string  `json:"sha256"`
	AddedBy      string  `json:"addedBy"`
	AddedAt      string  `json:"addedAt"`
	DetachedAt   *string `json:"detachedAt"`
	DetachedBy   *string `json:"detachedBy"`
	DetachReason string  `json:"detachReason,omitempty"`
}

type AttachmentContent struct {
	Attachment
	// Data is the file, base64-encoded.
	Data string `json:"data"`
}

type AddAttachment struct {
	OperationID string `json:"operationId"`
	IssueID     string `json:"issueId"`
	Name        string `json:"name"`
	// Data is the file, base64-encoded.
	Data string `json:"data"`
}

type AttachmentQuery struct {
	IssueID         string `json:"issueId"`
	IncludeDetached bool   `json:"includeDetached,omitempty"`
}

type DetachAttachment struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
	Reason      string `json:"reason,omitempty"`
}

// CleanFileName keeps a file's own name but nothing that could act as a path or hide what it is: the last path element
// only, no control or bidirectional-override characters, no leading dots, at most 200 bytes with its extension kept.
func CleanFileName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == utf8.RuneError, unicode.IsControl(r), r == '/', r == ':':
			continue
		case unicode.Is(unicode.Bidi_Control, r), r == '\u200b', r == '\ufeff':
			continue
		}
		b.WriteRune(r)
	}
	name = strings.TrimLeft(strings.TrimSpace(b.String()), ".")
	if name == "" || name == "." {
		name = "attachment"
	}
	if len(name) > MaxAttachmentName {
		ext := path.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		stem := name[:MaxAttachmentName-len(ext)]
		for !utf8.ValidString(stem) {
			stem = stem[:len(stem)-1]
		}
		name = stem + ext
	}
	return name
}

// AttachmentType decides a file's type from its bytes and checks that its name agrees. It returns the media type or a
// refusal that says why.
func AttachmentType(name string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", Fail("invalid_attachment", "The file is empty", "data")
	}
	ext := strings.ToLower(path.Ext(name))
	sniffed := http.DetectContentType(data)
	if i := strings.IndexByte(sniffed, ';'); i >= 0 {
		sniffed = sniffed[:i]
	}
	var mime string
	textName := ext == ".txt" || ext == ".log" || ext == ".diff" || ext == ".patch" || ext == ".md" || ext == ".markdown" || ext == ".csv" || ext == ".json"
	switch {
	// Text that merely starts like markup (an HTML comment in a Markdown file) is still text under a text name: an
	// attachment is only ever downloaded, never rendered as a page.
	case sniffed == "text/plain" || (sniffed == "application/octet-stream" || sniffed == "text/html" || sniffed == "text/xml") && textName && looksLikeText(data):
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return "", Fail("invalid_attachment", "Text files must be UTF-8 text", "data")
		}
		switch ext {
		case ".md", ".markdown":
			mime = "text/markdown"
		case ".csv":
			mime = "text/csv"
		case ".json":
			mime = "application/json"
		default:
			mime = "text/plain"
		}
	case sniffed == "text/html" || sniffed == "text/xml" || strings.Contains(sniffed, "svg"):
		return "", Fail("unsupported_attachment", "HTML, XML and SVG files are not accepted: they can carry scripts. Attach a PNG or a PDF, or the text as .txt.", "data")
	default:
		mime = sniffed
	}
	exts, ok := AttachmentTypes[mime]
	if !ok {
		return "", Fail("unsupported_attachment", "Tiimi does not accept this kind of file ("+sniffed+"). It accepts PNG, JPEG, GIF and WebP images, PDF, plain text, Markdown, CSV, JSON and ZIP.", "data")
	}
	for _, e := range exts {
		if e == ext {
			return mime, nil
		}
	}
	return "", Fail("mismatched_attachment", "The file’s name says "+displayExt(ext)+" but its content is "+mime+"; rename it to match what it is.", "name")
}

func displayExt(ext string) string {
	if ext == "" {
		return "no type"
	}
	return ext
}

func looksLikeText(data []byte) bool {
	if bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	return utf8.Valid(data)
}

// Draft is a person's unsaved edit of one issue (or of a new issue), kept by the service as they type, so a crash or a
// closed window does not lose it. It is theirs alone and is not the issue: nothing reads it as work.
type Draft struct {
	Key          string `json:"key"`
	BaseRevision int64  `json:"baseRevision,string"`
	// Data is what the window needs to restore the edit (the fields as they were read and as they were edited).
	Data      map[string]any `json:"data"`
	UpdatedAt string         `json:"updatedAt"`
}

type PutDraft struct {
	Key          string         `json:"key"`
	BaseRevision int64          `json:"baseRevision,string"`
	Data         map[string]any `json:"data"`
}

type DraftKey struct {
	Key string `json:"key"`
}
