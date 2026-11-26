package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/extimport"
	"github.com/tiimihq/tk/internal/localapi"
)

// tk tiimi import <dir> <source> <file> [options.json] [--yes]
//
// Imports issues from a file you saved from GitHub or Linear. Without --yes it only previews: it says what an
// import would create, change, leave alone and skip, and what has no home in Tiimi, and writes nothing. With
// --yes it applies exactly the preview it just showed. Tiimi never connects to the tracker; it reads the file.
// Repeating it is safe: the same file is the same import.
//
// options.json is optional: {"sourceRef":"owner/name","projectId":"…","statuses":{"open":"draft"},"identities":{"alice":"<person id>"},
// "types":{"label":"bug"},"priorities":{"label":"high"}}. sourceRef is for GitHub records that do not name their repository.
func cmdTiimiImport(ctx context.Context, rest []string, apply bool) error {
	if len(rest) < 3 || len(rest) > 4 {
		return fmt.Errorf("usage: tk tiimi import <dir> <source: github|linear> <file> [options.json] [--yes]   (previews unless --yes; reads the file, never connects to the tracker)")
	}
	call, err := serviceCaller(ctx, rest[0])
	if err != nil {
		return err
	}
	opts := ""
	if len(rest) == 4 {
		opts = rest[3]
	}
	return runImport(ctx, call, rest[1], rest[2], opts, apply, os.Stdout)
}

// serviceCaller connects to a running service as the person.
func serviceCaller(ctx context.Context, dir string) (serviceCall, error) {
	client := localapi.NewClient(dir)
	hello, err := client.Call(ctx, localapi.Request{Protocol: domain.Protocol, Method: "hello"})
	if err != nil {
		return nil, err
	}
	var identity localapi.Hello
	if err = json.Unmarshal(hello, &identity); err != nil {
		return nil, err
	}
	return func(ctx context.Context, method string, input map[string]any) (json.RawMessage, error) {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		if _, has := input["operationId"]; !has {
			input["operationId"] = "cli-" + hex.EncodeToString(b[:])
		}
		raw, _ := json.Marshal(input)
		return client.Call(ctx, localapi.Request{Protocol: domain.Protocol, WorkspaceID: identity.WorkspaceID, Method: method, Input: raw})
	}, nil
}

type importOptions struct {
	SourceRef string `json:"sourceRef"`
	domain.ImportMapping
}

func readOptions(path string) (importOptions, error) {
	var o importOptions
	if path == "" {
		return o, nil
	}
	b, err := readCapped(path, 1<<20)
	if err != nil {
		return o, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&o); err != nil {
		return o, fmt.Errorf("%s is not a valid options file: %w", path, err)
	}
	return o, nil
}

func runImport(ctx context.Context, call serviceCall, source, file, optsPath string, apply bool, out io.Writer) error {
	opts, err := readOptions(optsPath)
	if err != nil {
		return err
	}
	// One byte past the limit is read so a file that is too large is said to be, not silently cut.
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, extimport.MaxPayloadBytes+1))
	if err != nil {
		return err
	}
	if len(data) > extimport.MaxPayloadBytes {
		return fmt.Errorf("%s is larger than %d bytes; split it", file, extimport.MaxPayloadBytes)
	}
	if !json.Valid(data) {
		return fmt.Errorf("%s is not valid JSON", file)
	}
	req := map[string]any{"source": source, "payload": json.RawMessage(data), "mapping": opts.ImportMapping}
	if opts.SourceRef != "" {
		req["sourceRef"] = opts.SourceRef
	}
	raw, err := call(ctx, "imports.preview", req)
	if err != nil {
		return err
	}
	var pv domain.ImportPreview
	if err = json.Unmarshal(raw, &pv); err != nil {
		return err
	}
	printImportPreview(out, pv)
	if !apply {
		fmt.Fprintln(out, "\nNothing was written. To apply exactly this, run the same command with --yes.")
		return nil
	}
	if pv.AlreadyApplied != nil {
		fmt.Fprintf(out, "\nThis exact import was already applied (%s). Nothing to do.\n", pv.AlreadyApplied.ID)
		return nil
	}
	req["expectedDigest"] = pv.Digest
	res, err := call(ctx, "imports.apply", req)
	if err != nil {
		return err
	}
	var run domain.ImportRun
	if err = json.Unmarshal(res, &run); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nApplied (%s): %d created, %d updated, %d left alone, %d kept as Tiimi's copy (changed at both ends), %d skipped.\n", run.ID, run.Created, run.Updated, run.Unchanged, run.Conflicts, run.Skipped)
	for _, w := range run.Warnings {
		fmt.Fprintf(out, "note: %s\n", w)
	}
	return nil
}

func printImportPreview(w io.Writer, pv domain.ImportPreview) {
	fmt.Fprintf(w, "%s: %d records. Would create %d, update %d, leave %d alone, keep Tiimi's copy for %d, skip %d.\n", pv.Source, pv.Total, pv.Create, pv.Update, pv.Unchanged, pv.Conflict, pv.Skipped)
	for _, s := range pv.Statuses {
		fmt.Fprintf(w, "  state %-22q %4d -> %-9s (%s)\n", s.State, s.Count, s.MapsTo, s.Rule)
	}
	for _, p := range pv.People {
		m := "not mapped: no owner is set"
		if p.Mapped {
			m = "mapped to a person"
		}
		fmt.Fprintf(w, "  person %-20q %4d (%s)\n", p.Name, p.Count, m)
	}
	if len(pv.Unmapped) > 0 {
		keys := make([]string, 0, len(pv.Unmapped))
		for k := range pv.Unmapped {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintln(w, "  no home in Tiimi (kept in each issue's record):")
		for _, k := range keys {
			fmt.Fprintf(w, "    %s (%d)\n", k, pv.Unmapped[k])
		}
	}
	for _, s := range pv.Skips {
		fmt.Fprintf(w, "  SKIPPED %s: %s\n", s.SourceID, s.Reason)
	}
	for _, x := range pv.Warnings {
		fmt.Fprintf(w, "  note: %s\n", strings.TrimSpace(x))
	}
	for i, d := range pv.Samples {
		if i >= 10 {
			fmt.Fprintf(w, "  … and %d more\n", len(pv.Samples)-10)
			break
		}
		fmt.Fprintf(w, "  %-9s %-22s %s -> %s %s %s\n", d.Action, d.Ref, d.ExternalStatus, d.Status, d.Type, d.Priority)
	}
}
