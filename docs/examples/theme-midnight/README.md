# Midnight: an example appearance package

A theme is a zip of `manifest.json`, `tokens.json` and optional images and fonts, renamed `.tiimi-theme`.
This folder is the smallest useful one: a dark palette that inherits the Notebook fonts.

```sh
cd docs/examples/theme-midnight
zip ../midnight.tiimi-theme manifest.json tokens.json
tk theme validate ../midnight.tiimi-theme      # exactly the check the app runs; changes nothing
```

Then in Tiimi: the **Aa** button in the header, **Import a theme**, choose the file, read what Tiimi found,
**Preview** it, and **Keep theme** or **Revert** (Esc also reverts).

Rules worth knowing before you write your own (the full list is in `docs/tiimi-foundation.md`):

- Colours are `#rgb`, `#rrggbb` or `#rrggbbaa` and nothing else. Surface and text colours must be opaque.
- Text must be readable on the surfaces it sits on: `text.primary` needs 4.5:1 on every surface and state colour,
  and `text.muted` needs 4.5:1 on paper and cards. `tk theme validate` prints every pair.
- Fonts are one of a fixed list (`{"builtin": "dm-sans"}`) or a `.woff2` you bundle with its license.
- There is no way to write CSS, a URL, a script or a layout rule, and a theme asks for no permissions.
