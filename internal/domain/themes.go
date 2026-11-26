package domain

import "strings"

// Appearance themes (B033). Requests only; the package format and its rules live in internal/theme.

// BuiltinThemeID is the theme the app ships. It is always available and cannot be removed.
const BuiltinThemeID = "tiimi.notebook"

const (
	MaxThemesPerPerson  = 30
	MaxThemeVersions    = 5
	MaxThemeEventsOut   = 200
	MaxThemeRequestSize = 6 << 20 // an archive of theme.MaxArchiveBytes, in base64, with the envelope
)

type ThemeArchive struct {
	// Archive is the .tiimi-theme file, base64.
	Archive string `json:"archive"`
}

type InstallTheme struct {
	OperationID string `json:"operationId"`
	Archive     string `json:"archive"`
}

type ThemeRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type ActivateTheme struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
	Version     string `json:"version"`
}

type ThemeOp struct {
	OperationID string `json:"operationId"`
}

type RemoveTheme struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
}

type ThemeEvent struct {
	ID      int64  `json:"id,string"`
	At      string `json:"at"`
	ActorID string `json:"actorId"`
	Kind    string `json:"kind"`
	ThemeID string `json:"themeId"`
	Version string `json:"version"`
	Detail  any    `json:"detail"`
}

// ValidThemeRef checks an id and version before a lookup.
func ValidThemeRef(id, version string) error {
	if strings.TrimSpace(id) == "" || len(id) > 80 || len(version) > 20 {
		return Fail("validation_failed", "id and version are required", "id")
	}
	return nil
}
