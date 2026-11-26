package localapi

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/app"
	"github.com/tiimihq/tk/internal/domain"
)

func themePackage(t *testing.T, previewNoise int) string {
	t.Helper()
	m, _ := json.Marshal(map[string]any{"schemaVersion": 1, "id": "acme.wire", "publisher": "acme", "name": "Wire", "version": "1.0.0", "kind": "theme", "license": "MIT", "appearance": "light",
		"engines": map[string]any{"themeApi": "^1.0.0"}, "tokens": "tokens.json", "permissions": []string{}, "previews": previewList(previewNoise)})
	tk, _ := json.Marshal(map[string]any{"base": "tiimi.notebook", "tokens": map[string]any{"surface.paper": "#ffffff"}})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(n string, b []byte) { w, _ := zw.Create(n); w.Write(b) }
	add("manifest.json", m)
	add("tokens.json", tk)
	if previewNoise > 0 {
		img := image.NewRGBA(image.Rect(0, 0, previewNoise, previewNoise))
		rng := rand.New(rand.NewSource(1))
		for y := 0; y < previewNoise; y++ {
			for x := 0; x < previewNoise; x++ {
				img.Set(x, y, color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255})
			}
		}
		var p bytes.Buffer
		png.Encode(&p, img)
		add("previews/noise.png", p.Bytes())
	}
	zw.Close()
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func previewList(n int) []string {
	if n > 0 {
		return []string{"previews/noise.png"}
	}
	return nil
}

func TestThemesOverTheWireAndOnlyAPackageMayBeLarge(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Styler")
	tok := h.credential(agent, "").Secret

	var l app.ThemeList
	if err := h.asPerson("themes.list", `{}`, &l); err != nil || len(l.Items) != 1 || l.Items[0].ID != domain.BuiltinThemeID {
		t.Fatalf("%+v %v", l, err)
	}
	// A package well over the ordinary 128 KiB request limit installs, because it is a package.
	big := themePackage(t, 300)
	if len(big) < 200*1024 {
		t.Fatalf("the fixture is too small to prove anything: %d", len(big))
	}
	in, _ := json.Marshal(map[string]any{"operationId": "wire-theme-0001", "archive": big})
	var item app.ThemeItem
	if err := h.asPerson("themes.install", string(in), &item); err != nil || item.ID != "acme.wire" || item.Verified || item.Origin != "local" {
		t.Fatalf("%+v %v", item, err)
	}
	var act app.ThemeActive
	if err := h.asPerson("themes.activate", `{"operationId":"wire-theme-0002","id":"acme.wire","version":"1.0.0"}`, &act); err != nil || act.Compiled.Vars["--surface-paper"] != "#ffffff" || act.Builtin {
		t.Fatalf("%+v %v", act, err)
	}
	if err := h.asPerson("themes.active", `{}`, &act); err != nil || act.Theme.ID != "acme.wire" {
		t.Fatalf("%+v %v", act, err)
	}
	// No other request may be large: a 200 KiB request for anything else is refused.
	pad, _ := json.Marshal(map[string]any{"operationId": "wire-theme-0003", "id": "acme.wire", "pad": strings.Repeat("x", 200*1024)})
	if err := h.asPerson("themes.remove", string(pad), nil); err == nil {
		t.Fatal("a large request to a method that carries no package was accepted")
	}
	// A package over the package limit is refused before anything is read.
	huge, _ := json.Marshal(map[string]any{"operationId": "wire-theme-0004", "archive": strings.Repeat("A", 7<<20)})
	if err := h.asPerson("themes.install", string(huge), nil); err == nil {
		t.Fatal("an oversize request was accepted")
	}
	var rep map[string]any
	if err := h.asPerson("themes.inspect", `{"archive":"`+base64.StdEncoding.EncodeToString([]byte("not a zip"))+`"}`, &rep); err != nil || rep["ok"] != false {
		t.Fatalf("%v %v", rep, err)
	}
	// Unknown fields are refused, so nothing can ride along.
	if err := h.asPerson("themes.activate", `{"operationId":"wire-theme-0005","id":"acme.wire","version":"1.0.0","css":"body{display:none}"}`, nil); err == nil {
		t.Fatal("an unknown field was accepted")
	}

	// No agent can see or change appearance, and the methods are not offered to one.
	for method, body := range map[string]string{
		"themes.list": `{}`, "themes.active": `{}`, "themes.events": `{}`, "themes.inspect": `{"archive":"AA=="}`,
		"themes.install":  `{"operationId":"wire-theme-agt1","archive":"AA=="}`,
		"themes.activate": `{"operationId":"wire-theme-agt2","id":"acme.wire","version":"1.0.0"}`,
		"themes.reset":    `{"operationId":"wire-theme-agt3"}`,
		"themes.remove":   `{"operationId":"wire-theme-agt4","id":"acme.wire"}`,
		"themes.compiled": `{"id":"acme.wire","version":"1.0.0"}`,
	} {
		if err := h.asAgent(tok, method, body, nil); err == nil {
			t.Errorf("an agent called %s", method)
		}
	}
	var sc domain.Schema
	if err := h.asAgent(tok, "schema.describe", `{}`, &sc); err != nil {
		t.Fatal(err)
	}
	for _, m := range sc.Methods {
		if strings.HasPrefix(m, "themes.") {
			t.Errorf("the agent is told it may call %s", m)
		}
	}
}
