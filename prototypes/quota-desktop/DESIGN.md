# Native overview design

The default surface is a compact panel opened from the menu bar, with a
single-column account list and selected-account detail reached on demand.
The theme approach and semantic palette reference sobalink's native prototype,
inspected at default-main revision
`50e869360c4e505dcffe47cc891611a2ebb4a126`:
[sobalink native theme](https://github.com/webkaz-labs/sobalink/blob/50e869360c4e505dcffe47cc891611a2ebb4a126/poc/native/theme.go),
[frame](https://github.com/webkaz-labs/sobalink/blob/50e869360c4e505dcffe47cc891611a2ebb4a126/poc/native/frame_view.go),
and [palette](https://github.com/webkaz-labs/sobalink/blob/50e869360c4e505dcffe47cc891611a2ebb4a126/internal/uibrand/palette.json).
This module does not import sobalink or its older MyGo dependency.

Additional visual references are [CodexBar's compact overview](https://github.com/steipete/CodexBar/blob/main/docs/ui.md#menu-bar),
[OpenUsage's provider dashboard](https://openusage.sh/), and
[Usage Monitor for Claude's window meters](https://github.com/jens-duttke/usage-monitor-for-claude#reading-the-progress-bars).
Apply compact labelled meters, overview-to-detail navigation and visible stale
states to the available quota readings. Forecast charts and pace markers require
their own data and interpretation; these references do not introduce them here.

Use the current native APIs documented by MyGo:
[views](https://mygo.run/docs/ui/views),
[checked elements](https://mygo.run/docs/ui/migration),
[themes](https://mygo.run/docs/ui/styling),
[layout](https://mygo.run/docs/ui/layout),
[accessibility](https://mygo.run/docs/ui/accessibility),
[testing](https://mygo.run/docs/ui/testing),
[native windows](https://mygo.run/docs/ui/windows),
[flyouts](https://mygo.run/docs/windows#flyouts),
[tray icons](https://mygo.run/docs/menus#tray-icons), and
[getting started](https://mygo.run/docs/getting-started).
Controls use `Context.Key` and deferred `OnClick` actions. Elements are local to
each build; only model data lasts. Worker I/O publishes through `Window.Update`.

Acceptance checks:

- Default view is visibly labelled synthetic; manual CLI readings keep the
  per-reading local/cache source and observation age.
- Each window has its own used percentage, progress bar and reset countdown.
  Values are never summed or used to rank accounts. Unknown window lengths use
  their supplied duration. No reading is an explicit unknown state.
- Account rows include compact meters for every available window, with its
  duration and numerical used percentage. The list supports comparison without
  opening each detail. Meters use semantic colors below 80%, from 80% and at
  100%, while selection and focus retain the desktop accent. High contrast uses
  the platform foreground. Stale readings have an explicit label and neutral
  meters; a missing reading has an empty neutral placeholder labelled unknown,
  never a fabricated zero. Meters do not animate or request extra refreshes.
- Account selection survives refresh when the account remains visible. Changing
  the tool filter picks the first visible account if needed. Refresh retains old
  data while loading, labels it stale and preserves it after a failure.
- System, Light and Dark use native appearance APIs. Copy the platform theme,
  retain font/spacing metrics, preserve a chosen OS accent and leave high
  contrast unchanged. Semantic status has numerical text as well as color.
- The default panel is approximately 450×500 DIPs. EN/JA light/dark screenshots
  keep the account list and independent window meters readable at that size.
  Details replace the list on selection; Back and Escape restore the list and
  selected account focus. Larger text remains reachable by scrolling. High
  contrast, a custom accent and 1.5× text scale are exercised with the native
  tester; actual OS assistive technology remains a desktop acceptance check.
- Startup creates a tray icon without opening a panel or reading the CLI. The
  icon opens the anchored native flyout; dismissal hides it and leaves the app
  resident. The tray menu provides Open and Quit. An explicit `--window` mode
  provides an ordinary preview window. No login-item installation is included.
  Check the actual tray click, outside-click dismissal, reopen and Quit on the
  desktop; headless renders cannot establish this lifecycle.
- Buttons and theme choices participate in native focus traversal. Enter/Space
  activate focused controls. Cmd/Ctrl+R refreshes the current source. Japanese
  uses installed system Japanese font candidates rather than bundled fonts.
- Empty, loading, error, stale and no-reading states preserve the surrounding
  interface. A failed initial manual CLI read retains the labelled synthetic
  accounts rather than relabelling them as live.

The prototype uses a minute display timer, not automatic data collection.
The module's README owns commands and operational limits.
