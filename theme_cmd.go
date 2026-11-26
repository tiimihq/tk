package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/tiimihq/tk/internal/localapi"
	"github.com/tiimihq/tk/internal/theme"
)

// Appearance packages from the command line (B033, B034).
//
//	tk theme init <dir> <publisher.name>        start a package: manifest, tokens and a README
//	tk theme validate <file|dir> [--json]       check a package exactly as the app would (a folder is packed in memory first)
//	tk theme package <dir> [out] [--force]      validate, then write a reproducible .tiimi-theme
//	tk theme preview <file> [out] [--force]     write one self-contained page showing the theme on sample screens
//	tk theme reset <dir>                        put the appearance back on the built-in Notebook (loads no theme)
//
// Everything except reset reads and writes only the files it is given: no service, no network. reset works with the
// service stopped (it edits the database directly) or running (it asks the service).

//go:embed packages/ui/notebook.css
var appStylesheet string

const themeUsage = "usage: tk theme init <dir> <publisher.name> | validate <file|dir> [--json] | package <dir> [out] [--force] | preview <file> [out] [--force] | reset <workspace-dir>"

func cmdTheme(args []string, flags map[string]bool, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf(themeUsage)
	}
	switch args[0] {
	case "init":
		if len(args) != 3 {
			return fmt.Errorf(themeUsage)
		}
		return themeInit(args[1], args[2], out)
	case "validate":
		if len(args) != 2 {
			return fmt.Errorf(themeUsage)
		}
		return themeValidate(args[1], flags["json"], out)
	case "package":
		if len(args) < 2 || len(args) > 3 {
			return fmt.Errorf(themeUsage)
		}
		o := ""
		if len(args) == 3 {
			o = args[2]
		}
		return themePackage(args[1], o, flags["force"], out)
	case "preview":
		if len(args) < 2 || len(args) > 3 {
			return fmt.Errorf(themeUsage)
		}
		o := ""
		if len(args) == 3 {
			o = args[2]
		}
		return themePreview(args[1], o, flags["force"], out)
	case "reset":
		if len(args) != 2 {
			return fmt.Errorf(themeUsage)
		}
		return themeReset(args[1], out)
	}
	return fmt.Errorf(themeUsage)
}

// readArchiveFile reads a package file, at most one byte over the limit, and leaves judging its size to the
// checker, which says so in its own words.
func readArchiveFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, theme.MaxArchiveBytes+1))
}

func readCapped(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// One byte past the limit is read so an oversized file is reported as such and not silently cut.
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, max)
	}
	return b, nil
}

// readInside reads a file the manifest names, refusing anything that is not a plain file inside dir: a link, a
// path that climbs out, or a name that is not what it seems.
func readInside(dir, rel string) ([]byte, error) {
	if rel == "" || filepath.IsAbs(rel) || strings.Contains(rel, "\\") || filepath.Clean(rel) != filepath.FromSlash(rel) || strings.HasPrefix(filepath.Clean(rel), "..") {
		return nil, fmt.Errorf("%q is not a path inside the folder", rel)
	}
	full := filepath.Join(dir, filepath.FromSlash(rel))
	info, err := os.Lstat(full)
	if err != nil {
		return nil, fmt.Errorf("%s is listed by the manifest but is not there", rel)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a plain file (links and folders are not packed)", rel)
	}
	realDir, err1 := filepath.EvalSymlinks(dir)
	realFile, err2 := filepath.EvalSymlinks(full)
	if err1 != nil || err2 != nil || !strings.HasPrefix(realFile, realDir+string(filepath.Separator)) {
		return nil, fmt.Errorf("%s resolves outside the folder", rel)
	}
	return readCapped(full, theme.MaxArchiveBytes)
}

// buildFromDir packs the files a folder's manifest uses, in memory, and reports what it left out.
func buildFromDir(dir string) (archive []byte, ignored []string, err error) {
	manifest, err := readCapped(filepath.Join(dir, "manifest.json"), theme.MaxJSONBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("%s has no readable manifest.json: %w", dir, err)
	}
	names, err := theme.ReferencedFiles(manifest)
	if err != nil {
		return nil, nil, err
	}
	files := map[string][]byte{}
	used := map[string]bool{}
	for _, n := range names {
		b, err := readInside(dir, n)
		if err != nil {
			return nil, nil, err
		}
		files[n] = b
		used[strings.SplitN(n, "/", 2)[0]] = true
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if !used[e.Name()] && len(ignored) < 10 {
				ignored = append(ignored, e.Name())
			}
		}
	}
	archive, err = theme.Pack(files)
	return archive, ignored, err
}

func themeValidate(path string, asJSON bool, out io.Writer) error {
	var data []byte
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if data, _, err = buildFromDir(path); err != nil {
			return err
		}
	} else if data, err = readArchiveFile(path); err != nil {
		return err
	}
	rep := theme.Inspect(data, theme.Options{AppVersion: version})
	rep.Compiled = nil // the values are not the point here, and may carry large embedded images
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err = enc.Encode(rep); err != nil {
			return err
		}
	} else {
		printThemeReport(out, rep)
	}
	if !rep.OK {
		return fmt.Errorf("the package would be refused")
	}
	return nil
}

func themeInit(dir, id string, out io.Writer) error {
	files, err := theme.Starter(id)
	if err != nil {
		return err
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty; start in a new or empty folder", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, n := range []string{"manifest.json", "tokens.json", "README.md"} {
		if err := os.WriteFile(filepath.Join(dir, n), files[n], 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "Started %s in %s.\nNext: edit tokens.json, then  tk theme package %s\n", id, dir, dir)
	return nil
}

// writeNew writes a file without replacing one that exists unless asked, and never leaves half a file.
func writeNew(path string, data []byte, force bool) error {
	if _, err := os.Lstat(path); err == nil && !force {
		return fmt.Errorf("%s already exists; use --force to replace it", path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tk-theme-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func themePackage(dir, outPath string, force bool, out io.Writer) error {
	archive, ignored, err := buildFromDir(dir)
	if err != nil {
		return err
	}
	rep := theme.Inspect(archive, theme.Options{AppVersion: version})
	if !rep.OK {
		printThemeReport(out, rep)
		return fmt.Errorf("nothing was written: the package would be refused")
	}
	if outPath == "" {
		outPath = rep.Summary.ID + "-" + rep.Summary.Version + ".tiimi-theme"
	}
	if err = writeNew(outPath, archive, force); err != nil {
		return err
	}
	printThemeReport(out, rep)
	fmt.Fprintf(out, "Wrote %s (%d bytes).\n", outPath, len(archive))
	if len(ignored) > 0 {
		fmt.Fprintf(out, "Not packed (the manifest does not use them): %s\n", strings.Join(ignored, ", "))
	}
	return nil
}

func themePreview(path, outPath string, force bool, out io.Writer) error {
	data, err := readArchiveFile(path)
	if err != nil {
		return err
	}
	rep := theme.Inspect(data, theme.Options{AppVersion: version})
	if !rep.OK {
		printThemeReport(out, rep)
		return fmt.Errorf("nothing was written: the package would be refused")
	}
	page, err := theme.PreviewHTML(*rep.Compiled, appStylesheet)
	if err != nil {
		return err
	}
	if outPath == "" {
		outPath = rep.Summary.ID + "-" + rep.Summary.Version + ".preview.html"
	}
	if err = writeNew(outPath, []byte(page), force); err != nil {
		return err
	}
	fmt.Fprintf(out, "Wrote %s. Open it in a browser: it loads nothing and runs nothing.\nFonts DM Sans, Caveat and Space Mono show only if installed on this computer; the app bundles them.\n", outPath)
	return nil
}

func themeReset(dir string, out io.Writer) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	n, viaService, err := localapi.ResetAppearance(context.Background(), abs)
	if err != nil {
		return err
	}
	how := "with the service stopped, directly in the workspace database; no theme was loaded"
	if viaService {
		how = "through the running service"
	}
	switch {
	case viaService:
		fmt.Fprintf(out, "Appearance reset to the built-in Notebook %s. Installed themes are kept.\n", how)
	case n == 0:
		fmt.Fprintf(out, "Nothing to reset: everyone is already on the built-in Notebook (%s).\n", how)
	default:
		fmt.Fprintf(out, "Appearance reset to the built-in Notebook for %d %s, %s. Installed themes are kept.\n", n, map[bool]string{true: "person", false: "people"}[n == 1], how)
	}
	return nil
}

func printThemeReport(w io.Writer, rep theme.Report) {
	if s := rep.Summary; s != nil {
		fmt.Fprintf(w, "%s %s (%s) by %s, %s, %d bytes\n", s.Name, s.Version, s.ID, orDash(s.Author), s.License, s.Bytes)
		fmt.Fprintf(w, "sha256 %s\n", s.Digest)
	}
	errs, warns := 0, 0
	for _, f := range rep.Findings {
		where := ""
		if f.Path != "" {
			where = " [" + f.Path + "]"
		}
		fmt.Fprintf(w, "%-7s %s%s: %s\n", strings.ToUpper(string(f.Severity)), f.Code, where, f.Message)
		if f.Severity == theme.Error {
			errs++
		} else {
			warns++
		}
	}
	if len(rep.Contrast) > 0 {
		fmt.Fprintln(w, "contrast:")
		for _, c := range rep.Contrast {
			mark := "ok  "
			if !c.Pass {
				mark = "FAIL"
				if !c.Required {
					mark = "warn"
				}
			}
			fmt.Fprintf(w, "  %s %-14s on %-15s %5.2f:1 (needs %.1f)\n", mark, c.Text, c.On, c.Ratio, c.Min)
		}
	}
	switch {
	case rep.OK:
		fmt.Fprintf(w, "VALID: the app would accept this package (%d warnings).\n", warns)
	case rep.Incompatible:
		fmt.Fprintf(w, "INCOMPATIBLE: this app cannot use the package, though nothing else is wrong with it.\n")
	default:
		fmt.Fprintf(w, "INVALID: the app would refuse this package (%d errors, %d warnings).\n", errs, warns)
	}
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
