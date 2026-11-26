package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/theme"
)

// Appearance themes on this machine (B033): install, choose, preview support and remove.
//
// What every function here upholds:
//   - Only a person manages themes; an agent has no appearance and no access.
//   - A package is validated by internal/theme on the way in, and again every time it is read back, so a
//     stored package that stops validating (a corrupted row, or a newer app that rejects it) is never
//     shown: the built-in Notebook is shown instead, with the reason.
//   - Nothing but typed values leaves this file. The service returns compiled custom-property values and
//     fonts; it never returns or applies a stylesheet.
//   - An installed version never changes. A different package under the same id and version is refused:
//     bump the version.
//   - Removing the theme in use first selects the built-in one, in the same transaction.
//   - Everything a person imports is "locally supplied, not verified". Nothing here verifies a publisher
//     or a signature; that is the catalog's job (B044) and it does not exist yet.
//   - The built-in Notebook is always available, cannot be removed, and needs no stored package.

// ThemeItem is one theme in a list.
type ThemeItem struct {
	theme.Summary
	// Origin is "builtin" or "local". A local package is not verified by anyone.
	Origin      string `json:"origin"`
	Verified    bool   `json:"verified"`
	InstalledAt string `json:"installedAt"`
	Active      bool   `json:"active"`
	// Previous marks the theme that was in use before the current one, which "go back" returns to.
	Previous bool `json:"previous"`
}

type ThemeList struct {
	Items    []ThemeItem      `json:"items"`
	Active   domain.ThemeRef  `json:"active"`
	Previous *domain.ThemeRef `json:"previous"`
}

// ThemeActive is the theme to show now, compiled. Fallback says why it is not the one the person chose.
type ThemeActive struct {
	Theme    domain.ThemeRef `json:"theme"`
	Builtin  bool            `json:"builtin"`
	Compiled theme.Compiled  `json:"compiled"`
	Fallback string          `json:"fallback,omitempty"`
}

func (s *Service) themeOpts() theme.Options { return theme.Options{AppVersion: s.build} }

func themeHuman(c domain.Context) error {
	if c.Actor.Kind != "human" {
		return domain.Fail("permission_denied", "Only a person can manage appearance", "actor")
	}
	return nil
}

func decodeArchive(b64 string) ([]byte, error) {
	if len(b64) == 0 {
		return nil, domain.Fail("validation_failed", "archive is required", "archive")
	}
	if len(b64) > base64.StdEncoding.EncodedLen(theme.MaxArchiveBytes)+8 {
		return nil, domain.Fail("theme_invalid", fmt.Sprintf("The package is larger than the %d bytes allowed.", theme.MaxArchiveBytes), "archive")
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, domain.Fail("validation_failed", "archive must be the package file, base64 encoded", "archive")
	}
	return raw, nil
}

func themeInvalid(rep theme.Report) error {
	msg := "The package is not valid."
	for _, f := range rep.Findings {
		if f.Severity == theme.Error {
			msg = f.Message
			if f.Path != "" {
				msg = f.Path + ": " + msg
			}
			break
		}
	}
	return domain.FailWith("theme_invalid", msg, "archive", map[string]any{"findings": rep.Findings, "incompatible": rep.Incompatible})
}

func notebookItem() (ThemeItem, theme.Report, error) {
	rep, err := theme.Notebook()
	if err != nil {
		return ThemeItem{}, rep, err
	}
	return ThemeItem{Summary: *rep.Summary, Origin: "builtin", Verified: true}, rep, nil
}

type choice struct {
	id, version, prevID, prevVersion string
}

func loadChoice(ctx context.Context, tx *sql.Tx, c domain.Context) (choice, error) {
	var ch choice
	var pid, pv sql.NullString
	err := tx.QueryRowContext(ctx, "SELECT theme_id,version,prev_id,prev_version FROM theme_choice WHERE actor_id=?", c.Actor.ID).Scan(&ch.id, &ch.version, &pid, &pv)
	if errors.Is(err, sql.ErrNoRows) {
		return choice{id: domain.BuiltinThemeID, version: "1.0.0"}, nil
	}
	ch.prevID, ch.prevVersion = pid.String, pv.String
	return ch, err
}

func addThemeEvent(ctx context.Context, tx *sql.Tx, c domain.Context, kind, id, version string, detail any, at int64) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO theme_event(workspace_id,at_ms,actor_id,kind,theme_id,version,detail) VALUES(?,?,?,?,?,?,?)", c.WorkspaceID, at, c.Actor.ID, kind, id, version, string(raw))
	return err
}

const themeCols = "id,version,name,publisher,appearance,description,author,license,homepage,source,digest,bytes,verified,installed_ms"

// ThemesList lists the built-in theme and every installed one, with what is in use.
func (s *Service) ThemesList(ctx context.Context, c domain.Context) (ThemeList, error) {
	var out ThemeList
	if err := themeHuman(c); err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return out, err
	}
	ch, err := loadChoice(ctx, tx, c)
	if err != nil {
		return out, err
	}
	nb, _, err := notebookItem()
	if err != nil {
		return out, err
	}
	nb.InstalledAt = ""
	out.Items = []ThemeItem{nb}
	rows, err := tx.QueryContext(ctx, "SELECT "+themeCols+" FROM theme_package WHERE workspace_id=? ORDER BY lower(name), id, installed_ms DESC", c.WorkspaceID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var it ThemeItem
		var verified int
		var at int64
		if err = rows.Scan(&it.ID, &it.Version, &it.Name, &it.Publisher, &it.Appearance, &it.Description, &it.Author, &it.License, &it.Homepage, &it.Summary.Source, &it.Digest, &it.Bytes, &verified, &at); err != nil {
			return out, err
		}
		it.Origin, it.Verified, it.InstalledAt = "local", verified == 1, msStamp(at)
		out.Items = append(out.Items, it)
	}
	for i := range out.Items {
		it := &out.Items[i]
		it.Active = it.ID == ch.id && it.Version == ch.version
		it.Previous = ch.prevID != "" && it.ID == ch.prevID && it.Version == ch.prevVersion
	}
	out.Active = domain.ThemeRef{ID: ch.id, Version: ch.version}
	if ch.prevID != "" {
		out.Previous = &domain.ThemeRef{ID: ch.prevID, Version: ch.prevVersion}
	}
	return out, rows.Err()
}

// InspectTheme checks a package without installing it and returns the full report, including the compiled
// form so it can be previewed. It stores nothing.
func (s *Service) InspectTheme(ctx context.Context, c domain.Context, in domain.ThemeArchive) (theme.Report, error) {
	if err := themeHuman(c); err != nil {
		return theme.Report{}, err
	}
	raw, err := decodeArchive(in.Archive)
	if err != nil {
		return theme.Report{}, err
	}
	return theme.Inspect(raw, s.themeOpts()), nil
}

// InstallTheme validates a package and stores it. It does not switch to it: installing and applying are
// separate decisions.
func (s *Service) InstallTheme(ctx context.Context, c domain.Context, in domain.InstallTheme) (ThemeItem, error) {
	var zero ThemeItem
	if err := themeHuman(c); err != nil {
		return zero, err
	}
	raw, err := decodeArchive(in.Archive)
	if err != nil {
		return zero, err
	}
	rep := theme.Inspect(raw, s.themeOpts()) // CPU work, done before the writer is taken
	if !rep.OK {
		return zero, themeInvalid(rep)
	}
	sum := rep.Summary
	digest := struct{ Digest string }{sum.Digest} // the receipt covers what the package is, not its bytes
	return run(s, ctx, c, in.OperationID, "theme_install", digest, func(tx *sql.Tx) (ThemeItem, *domain.Issue, error) {
		var existing string
		err := tx.QueryRowContext(ctx, "SELECT digest FROM theme_package WHERE workspace_id=? AND id=? AND version=?", c.WorkspaceID, sum.ID, sum.Version).Scan(&existing)
		switch {
		case err == nil && existing == sum.Digest:
			it, err := s.themeItem(ctx, tx, c, sum.ID, sum.Version)
			return it, nil, err // the same package again: nothing to do
		case err == nil:
			return zero, nil, domain.Fail("version_exists", "A different package with this id and version is already installed. An installed version never changes: give the new package a new version.", "archive")
		case !errors.Is(err, sql.ErrNoRows):
			return zero, nil, err
		}
		var n, versions int
		if err = tx.QueryRowContext(ctx, "SELECT count(DISTINCT id), count(*) FILTER (WHERE id=?) FROM theme_package WHERE workspace_id=?", sum.ID, c.WorkspaceID).Scan(&n, &versions); err != nil {
			return zero, nil, err
		}
		if versions == 0 && n >= domain.MaxThemesPerPerson {
			return zero, nil, domain.Fail("limit_reached", fmt.Sprintf("At most %d themes can be installed. Remove one first.", domain.MaxThemesPerPerson), "archive")
		}
		now := s.nowMS()
		if _, err = tx.ExecContext(ctx, "INSERT INTO theme_package(workspace_id,id,version,name,publisher,appearance,description,author,license,homepage,source,digest,bytes,archive,installed_ms,installed_by) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			c.WorkspaceID, sum.ID, sum.Version, sum.Name, sum.Publisher, sum.Appearance, sum.Description, sum.Author, sum.License, sum.Homepage, sum.Source, sum.Digest, sum.Bytes, raw, now, c.Actor.ID); err != nil {
			return zero, nil, err
		}
		if err = s.pruneThemeVersions(ctx, tx, c, sum.ID); err != nil {
			return zero, nil, err
		}
		if err = addThemeEvent(ctx, tx, c, "installed", sum.ID, sum.Version, map[string]any{"digest": sum.Digest, "source": "local", "verified": false, "warnings": countWarnings(rep)}, now); err != nil {
			return zero, nil, err
		}
		it, err := s.themeItem(ctx, tx, c, sum.ID, sum.Version)
		return it, nil, err
	})
}

func countWarnings(r theme.Report) int {
	n := 0
	for _, f := range r.Findings {
		if f.Severity == theme.Warning {
			n++
		}
	}
	return n
}

// pruneThemeVersions keeps the newest few versions of an id, never removing the one in use or the one to go back to.
func (s *Service) pruneThemeVersions(ctx context.Context, tx *sql.Tx, c domain.Context, id string) error {
	ch, err := loadChoice(ctx, tx, c)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT version FROM theme_package WHERE workspace_id=? AND id=? ORDER BY installed_ms DESC, rowid DESC", c.WorkspaceID, id)
	if err != nil {
		return err
	}
	var versions []string
	for rows.Next() {
		var v string
		if err = rows.Scan(&v); err != nil {
			rows.Close()
			return err
		}
		versions = append(versions, v)
	}
	rows.Close()
	for i := len(versions) - 1; i >= 0 && len(versions) > domain.MaxThemeVersions; i-- {
		v := versions[i]
		if (id == ch.id && v == ch.version) || (id == ch.prevID && v == ch.prevVersion) {
			continue
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM theme_package WHERE workspace_id=? AND id=? AND version=?", c.WorkspaceID, id, v); err != nil {
			return err
		}
		versions = append(versions[:i], versions[i+1:]...)
	}
	return nil
}

func (s *Service) themeItem(ctx context.Context, tx *sql.Tx, c domain.Context, id, version string) (ThemeItem, error) {
	var it ThemeItem
	var verified int
	var at int64
	err := tx.QueryRowContext(ctx, "SELECT "+themeCols+" FROM theme_package WHERE workspace_id=? AND id=? AND version=?", c.WorkspaceID, id, version).
		Scan(&it.ID, &it.Version, &it.Name, &it.Publisher, &it.Appearance, &it.Description, &it.Author, &it.License, &it.Homepage, &it.Summary.Source, &it.Digest, &it.Bytes, &verified, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return it, domain.Fail("not_found", "That theme is not installed", "id")
	}
	it.Origin, it.Verified, it.InstalledAt = "local", verified == 1, msStamp(at)
	ch, cerr := loadChoice(ctx, tx, c)
	if cerr == nil {
		it.Active = ch.id == it.ID && ch.version == it.Version
		it.Previous = ch.prevID == it.ID && ch.prevVersion == it.Version
	}
	return it, err
}

// compileInstalled reads a stored package back and checks it again. A package that no longer validates is an error.
func (s *Service) compileInstalled(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, c domain.Context, id, version string) (theme.Compiled, error) {
	if id == domain.BuiltinThemeID {
		rep, err := theme.Notebook()
		if err != nil {
			return theme.Compiled{}, err
		}
		return *rep.Compiled, nil
	}
	var raw []byte
	err := q.QueryRowContext(ctx, "SELECT archive FROM theme_package WHERE workspace_id=? AND id=? AND version=?", c.WorkspaceID, id, version).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return theme.Compiled{}, domain.Fail("not_found", "That theme is not installed", "id")
	}
	if err != nil {
		return theme.Compiled{}, err
	}
	rep := theme.Inspect(raw, s.themeOpts())
	if !rep.OK {
		return theme.Compiled{}, themeInvalid(rep)
	}
	return *rep.Compiled, nil
}

// CompiledTheme returns an installed theme's compiled values, for preview.
func (s *Service) CompiledTheme(ctx context.Context, c domain.Context, ref domain.ThemeRef) (theme.Compiled, error) {
	if err := themeHuman(c); err != nil {
		return theme.Compiled{}, err
	}
	if err := domain.ValidThemeRef(ref.ID, ref.Version); err != nil {
		return theme.Compiled{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return theme.Compiled{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return theme.Compiled{}, err
	}
	return s.compileInstalled(ctx, tx, c, ref.ID, ref.Version)
}

// ActiveTheme is the theme to show now. If the chosen one cannot be shown, it is the built-in theme and the
// answer says why; nothing is changed by asking.
func (s *Service) ActiveTheme(ctx context.Context, c domain.Context) (ThemeActive, error) {
	var out ThemeActive
	if err := themeHuman(c); err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return out, err
	}
	if s.safeAppearance {
		nb, err := s.compileInstalled(ctx, tx, c, domain.BuiltinThemeID, "")
		if err != nil {
			return out, err
		}
		return ThemeActive{Theme: domain.ThemeRef{ID: domain.BuiltinThemeID, Version: "1.0.0"}, Builtin: true, Compiled: nb,
			Fallback: "Tiimi was started with the default appearance, so your chosen theme is not shown. Your choice is unchanged."}, nil
	}
	ch, err := loadChoice(ctx, tx, c)
	if err != nil {
		return out, err
	}
	return s.activeFor(ctx, tx, c, ch)
}

func (s *Service) activeFor(ctx context.Context, tx *sql.Tx, c domain.Context, ch choice) (ThemeActive, error) {
	var out ThemeActive
	comp, err := s.compileInstalled(ctx, tx, c, ch.id, ch.version)
	if err == nil {
		return ThemeActive{Theme: domain.ThemeRef{ID: ch.id, Version: ch.version}, Builtin: ch.id == domain.BuiltinThemeID, Compiled: comp}, nil
	}
	nb, nerr := s.compileInstalled(ctx, tx, c, domain.BuiltinThemeID, "")
	if nerr != nil {
		return out, nerr
	}
	reason := "The chosen theme could not be used"
	var de *domain.Error
	if errors.As(err, &de) {
		reason += ": " + de.Message
	}
	return ThemeActive{Theme: domain.ThemeRef{ID: domain.BuiltinThemeID, Version: "1.0.0"}, Builtin: true, Compiled: nb, Fallback: reason}, nil
}

// ActivateTheme makes an installed theme (or the built-in one) the person's choice. The one in use becomes
// the one to go back to. The package is validated again first, so a broken one is never chosen.
func (s *Service) ActivateTheme(ctx context.Context, c domain.Context, in domain.ActivateTheme) (ThemeActive, error) {
	var zero ThemeActive
	if err := themeHuman(c); err != nil {
		return zero, err
	}
	if err := domain.ValidThemeRef(in.ID, in.Version); err != nil {
		return zero, err
	}
	return run(s, ctx, c, in.OperationID, "theme_activate", in, func(tx *sql.Tx) (ThemeActive, *domain.Issue, error) {
		return s.setChoice(ctx, tx, c, in.ID, in.Version, "activated")
	})
}

// ResetTheme goes back to the built-in Notebook.
func (s *Service) ResetTheme(ctx context.Context, c domain.Context, in domain.ThemeOp) (ThemeActive, error) {
	var zero ThemeActive
	if err := themeHuman(c); err != nil {
		return zero, err
	}
	return run(s, ctx, c, in.OperationID, "theme_reset", in, func(tx *sql.Tx) (ThemeActive, *domain.Issue, error) {
		return s.setChoice(ctx, tx, c, domain.BuiltinThemeID, "1.0.0", "reset")
	})
}

func (s *Service) setChoice(ctx context.Context, tx *sql.Tx, c domain.Context, id, version, kind string) (ThemeActive, *domain.Issue, error) {
	var zero ThemeActive
	if id == domain.BuiltinThemeID {
		version = "1.0.0"
	}
	if _, err := s.compileInstalled(ctx, tx, c, id, version); err != nil {
		return zero, nil, err
	}
	cur, err := loadChoice(ctx, tx, c)
	if err != nil {
		return zero, nil, err
	}
	now := s.nowMS()
	if cur.id != id || cur.version != version {
		if _, err = tx.ExecContext(ctx, `INSERT INTO theme_choice(actor_id,workspace_id,theme_id,version,prev_id,prev_version,chosen_ms) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(actor_id) DO UPDATE SET theme_id=excluded.theme_id,version=excluded.version,prev_id=excluded.prev_id,prev_version=excluded.prev_version,chosen_ms=excluded.chosen_ms`,
			c.Actor.ID, c.WorkspaceID, id, version, cur.id, cur.version, now); err != nil {
			return zero, nil, err
		}
		if err = addThemeEvent(ctx, tx, c, kind, id, version, map[string]any{"from": cur.id, "fromVersion": cur.version}, now); err != nil {
			return zero, nil, err
		}
	}
	ch, err := loadChoice(ctx, tx, c)
	if err != nil {
		return zero, nil, err
	}
	out, err := s.activeFor(ctx, tx, c, ch)
	return out, nil, err
}

// RemoveTheme deletes every installed version of a theme. If it was in use, the built-in theme is chosen in
// the same transaction, before anything is deleted.
func (s *Service) RemoveTheme(ctx context.Context, c domain.Context, in domain.RemoveTheme) (ThemeActive, error) {
	var zero ThemeActive
	if err := themeHuman(c); err != nil {
		return zero, err
	}
	if in.ID == domain.BuiltinThemeID {
		return zero, domain.Fail("invalid_state", "The built-in theme cannot be removed", "id")
	}
	return run(s, ctx, c, in.OperationID, "theme_remove", in, func(tx *sql.Tx) (ThemeActive, *domain.Issue, error) {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM theme_package WHERE workspace_id=? AND id=?", c.WorkspaceID, in.ID).Scan(&n); err != nil {
			return zero, nil, err
		}
		if n == 0 {
			return zero, nil, domain.Fail("not_found", "That theme is not installed", "id")
		}
		now := s.nowMS()
		cur, err := loadChoice(ctx, tx, c)
		if err != nil {
			return zero, nil, err
		}
		// Anyone whose choice, or way back, is this theme goes to the built-in one first, in this same transaction:
		// nobody sits on a theme that is being deleted. That includes the person asking.
		if _, err = tx.ExecContext(ctx, "UPDATE theme_choice SET theme_id=?,version='1.0.0',prev_id=NULL,prev_version=NULL,chosen_ms=? WHERE workspace_id=? AND theme_id=?", domain.BuiltinThemeID, now, c.WorkspaceID, in.ID); err != nil {
			return zero, nil, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE theme_choice SET prev_id=NULL,prev_version=NULL WHERE workspace_id=? AND prev_id=?", c.WorkspaceID, in.ID); err != nil {
			return zero, nil, err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM theme_package WHERE workspace_id=? AND id=?", c.WorkspaceID, in.ID); err != nil {
			return zero, nil, err
		}
		if err = addThemeEvent(ctx, tx, c, "removed", in.ID, "", map[string]any{"versions": n, "wasActive": cur.id == in.ID}, now); err != nil {
			return zero, nil, err
		}
		ch, err := loadChoice(ctx, tx, c)
		if err != nil {
			return zero, nil, err
		}
		out, err := s.activeFor(ctx, tx, c, ch)
		return out, nil, err
	})
}

// ThemeEvents is the append-only history of installs, choices and removals, newest first.
func (s *Service) ThemeEvents(ctx context.Context, c domain.Context) ([]domain.ThemeEvent, error) {
	if err := themeHuman(c); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,at_ms,actor_id,kind,theme_id,version,detail FROM theme_event WHERE workspace_id=? ORDER BY id DESC LIMIT ?", c.WorkspaceID, domain.MaxThemeEventsOut)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ThemeEvent{}
	for rows.Next() {
		var e domain.ThemeEvent
		var at int64
		var detail string
		if err = rows.Scan(&e.ID, &at, &e.ActorID, &e.Kind, &e.ThemeID, &e.Version, &detail); err != nil {
			return nil, err
		}
		e.At = msStamp(at)
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

// SetSafeAppearance starts the service in its recovery mode: the built-in Notebook is shown whatever a person
// chose, with the reason, and nothing about the choice is changed. A person who cannot read the screen because of
// a theme starts this way, then resets from there or removes the theme.
func (s *Service) SetSafeAppearance(on bool) { s.safeAppearance = on }

// ResetAppearance puts every person's appearance back on the built-in Notebook, directly in the database. It
// never reads, validates or compiles a package, so a theme that breaks everything cannot get in its way, and
// it touches no network. Installed themes are kept; only the choices are cleared. It returns how many
// people's choices changed.
func ResetAppearance(ctx context.Context, db *sql.DB, nowMS int64) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT actor_id,workspace_id,theme_id,version FROM theme_choice WHERE theme_id<>?", domain.BuiltinThemeID)
	if err != nil {
		return 0, err
	}
	type who struct{ actor, ws, theme, version string }
	var people []who
	for rows.Next() {
		var w who
		if err = rows.Scan(&w.actor, &w.ws, &w.theme, &w.version); err != nil {
			rows.Close()
			return 0, err
		}
		people = append(people, w)
	}
	rows.Close()
	for _, w := range people {
		if _, err = tx.ExecContext(ctx, "UPDATE theme_choice SET theme_id=?,version='1.0.0',prev_id=NULL,prev_version=NULL,chosen_ms=? WHERE actor_id=?", domain.BuiltinThemeID, nowMS, w.actor); err != nil {
			return 0, err
		}
		detail, _ := json.Marshal(map[string]any{"from": w.theme, "fromVersion": w.version, "by": "tk theme reset"})
		if _, err = tx.ExecContext(ctx, "INSERT INTO theme_event(workspace_id,at_ms,actor_id,kind,theme_id,version,detail) VALUES(?,?,?,?,?,?,?)", w.ws, nowMS, w.actor, "reset", domain.BuiltinThemeID, "1.0.0", string(detail)); err != nil {
			return 0, err
		}
	}
	return len(people), tx.Commit()
}
