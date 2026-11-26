# Tiimi appearance extensions and theme marketplace

Status: implementation specification, 17 November 2026, with **B033 built on 24 November 2026**: see "Implementation status" at the end for exactly what exists and where it departs from this text. The marketplace parts (catalog, signing, publishing) are not built. This is a committed planning workstream within the [build plan](tiimi-build-plan.md). The default notebook look is frozen; themes extend user choice without changing work semantics. The first extension category is appearance: themes, sticker packs and supported icon/texture/font assets. Executable workflow plugins would require a separate architecture and are outside this appearance SDK.

## 1. Product promise and release contract

Users can browse, preview, install, switch, update, disable and remove community appearances. Authors can create and share packages using documented tokens and validation tools. The local app remains useful without an account, registry access or a hosted team subscription. An installed package continues working offline.

| Milestone | Delivered experience |
|---|---|
| P1/P2 foundation | Semantic tokens in every component; approved Notebook theme bundled; no hard-coded page colors |
| P3 private alpha | Package schema, local import/export, live preview, installed list, rollback/safe mode; author starter kit |
| P5 public Mac release | In-app community catalog, search/filter, details, install/update/uninstall, compatibility checks, signed artifacts/catalog, reporting and curated publisher submissions |
| P7 ecosystem growth | Publisher portal and scoped publishing credentials, automated CI publishing, version management and namespace ownership; optional richer icon packs |

The public release must not present an inert marketplace button. A small reviewed catalog with working lifecycle operations is sufficient; thousands of packages, payments or reviews are not necessary. If P5 is incomplete, ship only a clearly labeled private preview rather than claim marketplace availability.

## 2. Where it lives and how it looks

**Settings → Appearance** opens a notebook sheet with Current theme, Density, Text size, Reduced decoration, Reduced motion and Community themes. A compact palette button in the header can open the same view; it does not add another permanent top navigation tab.

The **Themes** browser has Discover, Installed and Updates sub-tabs. Use small theme preview cards with a miniature real board/list crop, name, author, light/dark marker and install state. Their borders/buttons follow the current theme, but each preview is contained and cannot restyle the parent window. Search and category controls sit above the grid. Preserve the top navigation.

The detail sheet shows larger previews of Issues, Issue detail, Sprint planning and Analytics, followed by author, license, package version, compatible app/theme API range, changelog, source link, total download count if actually collected, and Report. Do not invent ratings or download counts. Publisher verification describes identity control, not quality or safety certification.

**Preview** temporarily applies the package in an isolated application preview using bundled fixture data. Provide Keep theme and Revert, a clear preview banner and an escape shortcut. If users choose to preview on their own workspace, render locally; never upload its data to generate previews. **Install** downloads and validates a package; **Apply** selects an already installed theme. Make that difference visible.

All marketplace actions use the same raised button treatment. Avoid giant stickers on functional rows. Sticker selection is a bounded decoration picker, not a freeform canvas covering issues. Browser-offline state still exposes Installed and local import.

## 3. What a theme can change

| Surface | Supported variation | Invariant |
|---|---|---|
| Color | Paper, cover, card, ink, muted text, accent, selection, chart series, state colors | Required state distinctions, readable contrast, focus visibility |
| Typography | Approved local/bundled font resources for headings/body/mono roles | Minimum readable sizes, scaling, fallback metrics, content semantics |
| Paper treatment | Background texture, ruled/grid pattern, opacity and bounded scale | No texture behind dense text that makes it unreadable |
| Edges / elevation | Bounded radius, border width/style, shadow depth, button press treatment | Interactive states and hit targets remain usable |
| Decoration | Sticker assets and controlled slots on project cover/header/empty states | Never cover status, priority, owner, evidence or actions |
| Icons | Reviewed asset slots, later complete icon packs | Accessible labels, functional meaning and fallback icons retained |
| Density | Compact/comfortable presets | App-owned layout/hit target limits; no arbitrary hidden controls |
| Motion | Bounded approved transition presets | Reduced-motion preference overrides theme motion |

Themes do not change workflows, field IDs, permissions, money calculations, issue types, menu commands or route structure. They have no process, network, clipboard, database, credential or raw filesystem APIs. Text descriptions and display names are treated as data.

Users may choose very different color/font styles; the bundled default stays exactly within the agreed notebook direction. Optional darker or high-contrast themes reuse the same components. A theme must not claim to change agent behavior.

## 4. Package format and schema

Use a zip-based `.tiimi-theme` archive containing `manifest.json`, `tokens.json`, previews and allowed local assets. Sticker packs use the same package envelope with a different `kind`. No installation scripts, JavaScript, WASM, dynamic HTML or arbitrary CSS. Compile validated typed values into app-owned CSS variables and known style variants.

Illustrative manifest, not a schema already shipped:

```json
{
  "schemaVersion": 1,
  "id": "tiimi.notebook",
  "publisher": "tiimi",
  "name": "Notebook",
  "version": "1.0.0",
  "kind": "theme",
  "engines": { "themeApi": "^1.0.0", "app": ">=0.1.0 <1.0.0" },
  "license": "MIT",
  "appearance": "light",
  "tokens": "tokens.json",
  "previews": ["previews/board.png", "previews/detail.png"],
  "assets": [{ "path": "assets/paper.webp", "type": "texture" }],
  "permissions": []
}
```

Author/source URLs, descriptions and optional asset licenses have documented schemas. Asset-level notices override neither the author's obligation to supply rights nor the app's distribution requirements. Bundle font licenses; never fetch font URLs automatically from a theme. Keep publisher identity verification and archive signatures in registry metadata, not self-asserted manifest fields.

Define stable semantic token families: `surface.*`, `text.*`, `border.*`, `action.*`, `state.*`, `chart.*`, `font.*`, `radius.*`, `elevation.*`, `decoration.*`. Include hover, pressed, selected, disabled, focus, invalid and pending states. Give tokens descriptions and supported value types. Components consume semantic roles, not palette names such as “yellow-300.”

Set all required tokens or explicitly inherit a supported built-in base. Optional unknown tokens are ignored with warnings only when the schema permits forward compatibility; malformed or unknown executable fields are rejected. Compile typed colors/dimensions rather than concatenate untrusted CSS strings. No `url()`, `@import`, arbitrary selector, positioning rule or injected stylesheet is accepted.

First-release dependency model: self-contained packages plus an optional built-in base. Do not add arbitrary transitive package dependencies or install hooks. Package versions are immutable; compatible updates produce new versions. App compatibility and theme-schema compatibility are separate checks.

## 5. Installation, updates and recovery

Lifecycle: **Discovered → Downloading → Validating → Installed → Previewing → Active**, with Failed, Incompatible and Disabled outcomes. Downloads are staged and resumable where simple; installation becomes visible only after complete validation and atomic directory activation. Preview is temporary state, not a persisted install decision.

Required implementation:

1. Resolve a specific version and artifact digest from the trusted catalog. Fetch over HTTPS with bounded size/time.
2. Verify catalog metadata/artifact signature and digest using the app's pinned trust root. Bind package ID, version, digest and compatibility to signed metadata. Reject a substituted version or stale downgrade unless the user explicitly requests a permitted older version.
3. Inspect the archive before extraction: deny absolute/traversal paths, symlinks, duplicate canonical paths, unsupported files and expansion beyond configured bounds. Validate both compressed and decompressed sizes, image dimensions and decoder behavior.
4. Validate manifest, token types, font/assets, required states, contrast pairs and rendering fixtures. For SVG slots, use a narrow sanitized subset or rasterize on the authoring/publishing path; never render active SVG/foreignObject content from an unchecked package.
5. Install into a versioned app-data directory; keep the active and previous known-good version. Theme settings refer to immutable IDs, not an arbitrary filesystem path.
6. Apply atomically. If rendering fails, use the built-in Notebook immediately and show a recoverable error.
7. Update with a visible changelog and policy; never silently replace a local edited theme. Removing the active theme first selects a built-in fallback.

Exact package/asset size limits are configuration values to set from starter-pack measurements in P3. Tests must include archive bombs and oversized decoded assets even before final limits are tuned. No production limit is left unbounded.

Provide **Start with default appearance** in a recovery launch option and `tk theme reset`. That command must work without loading the failing theme or reaching the network. Resetting appearance never deletes issues. An offline user can import a local package; label it as locally supplied/unverified, validate it identically, and do not require catalog membership. Catalog signatures establish provenance, not permission to execute code.

## 6. Catalog, authors and moderation

Initial catalog operations:

- Search by name/author/description; filter theme/sticker pack, light/dark/high-contrast and compatible versions.
- Read package metadata, previews and version history; obtain the immutable artifact/digest.
- Check installed versions against compatible updates in one bounded request.
- Report misleading metadata, unreadability, prohibited assets or publisher impersonation.
- Mark yanked versions and retired packages without reusing their ID. Keep installed packages working when safe; block new installation of known-bad artifacts and offer the built-in fallback.

A signed static index can serve the small first catalog from ordinary artifact hosting. Prefix namespaces and keep package versions immutable. Separate public catalog assets from private workspace attachment storage and credentials. Cache metadata, show last refreshed time and tolerate network failures.

**Initial publishing:** author creates a starter project → runs validate/preview/package → submits metadata and artifact through a reviewed repository submission → CI validates licenses/schema/render fixtures/archive limits → maintainer approves → trusted release job signs and publishes atomically. Do not execute arbitrary author build scripts on a privileged release runner. Generate catalog previews from our fixed fixtures; author screenshots may supplement them.

**Publisher portal:** authenticate author, verify namespace control, issue narrow publishing credentials, upload an artifact, show validation results, stage release, publish an immutable version, and manage authorized co-maintainers. Add ownership-transfer and credential-revocation procedures. Publishing credentials never grant access to users' workspaces. The anonymous app can browse and download without creating a marketplace account.

Keep moderation decisions and artifact digests auditable. A report/takedown process needs an owner and a documented response path before public submissions. User reviews, favorites synced across devices, paid themes, revenue sharing and personalized recommendations are later product decisions. Free community distribution is sufficient for the requested first marketplace; paid commerce is not assumed.

The [VS Code theme guide](https://code.visualstudio.com/api/extension-guides/color-theme) is a useful contribution-model reference. [Open VSX publishing](https://github.com/eclipse-openvsx/openvsx/wiki/Publishing-Extensions) illustrates namespace and publisher operations. Tiimi uses its own format; neither existing marketplace content nor its names/licenses become automatically reusable.

## 7. Appearance settings and sharing boundaries

Default theme/density/text scale are personal preferences. A team may suggest an appearance but cannot override a member's accessibility settings. Sync preferences only when the user opts into shared-account preferences; workspace data sync does not need to carry binary theme packages.

Local installation, switching and authoring stay open source. The registry is independently replaceable through a documented read/publish schema. Allow a later custom registry with an explicit trust-root configuration; do not silently merge unsigned indexes. No mandatory online license check for installed free themes.

The default theme lives in the same public schema as community themes wherever possible. Any privileged built-in-only rendering behavior must be documented so authors are not given a misleading SDK. Stable token deprecation gets a migration window and tooling suggestions.

## 8. Acceptance and test coverage

| Scenario | Required result |
|---|---|
| Fresh offline launch | Notebook works with all fonts/assets present; no registry required |
| Local import, restart | Chosen theme persists, issue data unchanged |
| Preview canceled | Exact prior appearance restored, including text scale/density |
| Failed/missing signature from catalog | No installation; actionable error |
| Invalid/local package | Rejected before activation; app remains usable |
| Incompatible theme API/app range | Install disabled with explanation, compatible previous version available |
| Network failure during download | No partial active package; safe retry |
| Update then rollback | Prior version and settings restored |
| Uninstall active package | Built-in fallback activated before removal |
| Malicious CSS/HTML/SVG/path | No code execution, network request, arbitrary file write or hidden controls |
| Dense board and editor | Theme preserves scroll, keyboard focus, labels and hit targets |
| Contrast/motion/text scale | Required state pairs pass; user overrides win |
| Registry unavailable | Installed themes usable; cached catalog labeled stale |
| Publisher loses access | Future publishing denied; existing immutable versions retain provenance |
| Tampered catalog/artifact | Signature/digest mismatch rejected |

Run visual fixtures across Issues board/list, backlog, issue detail, editor, sprint planner, review, charts, forms, dialogs and errors. Include 200% text scaling and VoiceOver. Compare the default theme to the approved baseline; community themes get invariant/contrast/layout checks rather than pixel equality to Notebook.

Completion means a real author can package a theme, a real user can install it from the catalog, and both can update/recover without affecting work data.

## 9. Implementation status (B033, 24 November 2026)

**Built:** the package format and strict validator (section 4), local import, install, preview, keep, revert, choose, go back and remove, the built-in Notebook expressed in the same schema, atomic and recoverable activation, and the offline command `tk theme validate`. Every package imported this way is labelled locally supplied and unverified. The Go package is `internal/theme`; the service methods are `themes.*`; the screen is Appearance.

**Departures from this specification, on purpose:**

| Spec | What was built | Why |
|---|---|---|
| Settings sheet with density, text size, reduced decoration and motion | A full Appearance page, opened from a small header button; no density, text-size or motion setting | Those need layout work in components (B014/B022), and theme API 1.0 promises only what the stylesheet really reads |
| Token families including `radius.*` and elevation scales | Colours, three font roles, one optional texture, and a shadow colour | The components use irregular fixed radii; turning them into tokens is a separate, visible change |
| Install into a versioned app-data directory | Stored whole in the database | One transaction, a backup that carries it, and no extraction to disk at all |
| Contrast "required state pairs pass" | Primary text must pass everywhere; muted text must pass on paper and cards; the rest is advice | The approved Notebook itself is below 4.5:1 for muted text on the cover and tints; a stricter rule would reject the default |
| Texture "behind paper" | Header, tab strip and footer only | So no dense text ever sits on an image whose pixels are not measured |
| Preview in an isolated frame with fixture data | The real app, with a bar, Keep, Revert and Esc | An isolated preview needs the fixture screens of B022; this preview is honest about being the real thing |

**Built under B034 (24 November 2026):** `tk theme init`, `validate` (file or folder), `package` (reproducible, validates first), `preview` (a self-contained sample-screens page, real stylesheet, nothing loaded), `tk theme reset` (works with the service stopped and loads no theme), and a recovery launch, `tk tiimi serve <dir> --default-appearance`. The preview page departs from section 2's "isolated preview with fixture data": it is a static page of sample markup, not the app.

**Not built:** sticker packs, icon packs, the catalog, signatures and trust roots, update checks and publisher tooling (B044 to B046), and a VoiceOver pass.

**Visual fixtures (B022):** `pnpm --dir apps/desktop visual` runs section 8's visual cases: Issues list and board, issue detail, the editor, review, charts, forms, dialogs and errors. They are drawn in Notebook against its approved baseline and in a dark community theme (Midnight) for invariants and contrast, at 100% and 200%. Text size in the app is the window's zoom (View › Zoom In/Out, ⌘+ ⌘− ⌘0); there is still no separate text-size or density setting in Appearance. To check a community theme, add it to the fixture themes and run the same cases.
