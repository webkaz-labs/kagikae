# Native overview design

The default surface is a compact panel opened from the menu bar, with a
single-column account list, short inline evidence, an in-panel global switch
review, and a separate management window reached on demand.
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
each build; only model data lasts. Worker I/O publishes into the app on the main
thread; visible windows update through `Window.Update`.

## Visual hierarchy across screens

The Dock and Finder icon use a white key silhouette on a blue-violet tile.
The circular opening and the K outline stay visible at small sizes. The
existing MyGo app packaging reads the artwork from `mygo.json`. The menu bar
uses its own compact logo and optional quota gauges. The menu bar panel's
header shows the wordmark: the key K in the theme's accent, then "agikae" in
the text color, read by assistive technology as the text "kagikae". Its
letters are hand-drawn paths, not font glyphs, so no font licence applies.
Below Retina scale the K is drawn without the ring's hole, which would blur.
The wordmark fits the header's height, so the header actions keep their place.
It keeps one size and does not follow the text scale, as a logo does.

- Read the account name, current usage and the next reset in the same scan.
  Keep the active-account mark in the switch action's slot. Give account names
  the space that optional labels would otherwise use. Preserve the row
  positions when data refreshes and when details open. Use account detail for
  history, forecast and supporting evidence.
- Use the overview's theme for management, switch review, and session and
  activity screens reached from the app. Navigation and content use the same
  text, focus and status colors. Group settings or related records on a quiet
  surface. Reserve a raised surface for a contained group or review that needs
  separation from what is behind it. In glass themes, keep the title and
  controls readable over both bright and dark surroundings.
- Put destination and return navigation at the start of the header. Keep the
  actions for that screen together at the end. A title identifies the screen
  once. Group headings identify the subject and stay near the data or controls
  they describe. Keep the account or session name visible even when optional
  metadata needs to wrap.
- Keep the information that changes a decision visible, including waiting,
  failure, and the impact of a change. Put secondary scope and provenance in a
  disclosure, tooltip, or accessibility description alongside the relevant
  control. A reading's time, source and staleness decide how far its values
  can be trusted: account details keep their short form visible as the note of
  the current usage, and the full provenance stays on demand. Help must also be
  reachable without a pointer. Preserve the chosen
  control and scroll position when data refreshes.
- Standard icon actions are frameless at rest, with a circular hover and press
  fill centered in the unchanged hit area. Use the same icons for equivalent
  actions across screens. Give each action a name for keyboard and assistive
  technology, and reserve text buttons for decisions that need a visible verb.
  A shortcut hint sits beside the icon's feedback. Keep keyboard focus
  distinguishable from pointer hover and retain the high-contrast outline.

Use [Repeat a native visual review](NATIVE-ACCEPTANCE.md#repeat-a-native-visual-review)
to compare changes to these surfaces and interactions.

Acceptance checks:

- The macOS app installed by mise uses its signed, verified bundled CLI.
  Development launches without a CLI and offline renders are visibly labelled
  synthetic. A CLI-connected startup has empty pending/stopped/failed states, never demo
  values awaiting a manual button press. Valid empty inventory is distinct from
  a pending or failed read. Account details distinguish local tool readings,
  remembered readings and dated provider responses. A dated provider response
  shows the recorded client receipt time. The refresh control explains
  the selected mode's read path. The default source label explains retained
  readings.
- Each window has its own used percentage and reset information. Windows below
  100% have a progress bar. At the limit, use that space for the period, reset
  weekday and time, and percentage on one line at regular widths. Keep the
  countdown available in account detail and hover and keyboard help. Give the
  reset its own line when text scale or width requires it.
  Below 100%, a known future reset shows a compact, muted countdown beside
  its period for every account, including inactive accounts and previous readings.
  The quota tooltip and account detail show the exact reset time.
  A small play outline beside an account name marks the CLI’s advisory candidate
  for the next launch. Account details show the reason, evidence source and
  time, and any known recheck time. With no dated evidence, show the check
  time. The mark expires at the deadline supplied by the watch.
  The clock shows the next eligible estimate across the filtered list.
  Per-period forecasts are available in the account's expanded evidence and
  accessibility description.
  At 100%, retain the reset presentation. An elapsed ETA never becomes a
  fabricated 100% reading.
  Values are never summed or used to rank accounts; the near-limit tier in
  [Account detail sections](#account-detail-sections) orders only the periods
  of one account. Unknown window lengths use
  their supplied duration. No reading is an explicit unknown state.
- The clock control opens an optional quota outlook within the current tool
  and account-name filter. In the account list, the control shows the shortest
  eligible estimate when one is available. Otherwise it shows the nearest known
  reset from an eligible reached window. Its tooltip and accessible description
  identify the account and window, mark a recorded limit, and include the local
  reset date, weekday and time. In the default outlook,
  show reached windows from fresh client responses, including a labelled unknown
  reset, and recorded limits from recent account-attributed local files with a
  known future reset. Sort reached windows by reset time. Follow them with
  eligible conditional estimates from the
  account rows in time order. When both appear, a compact action beside the
  heading shows the shortest estimate in two lines: the estimate
  (「次の上限目安 ~1h26m」), then its window and account (「5h、claude / main」).
  When it does not fit beside the heading it moves below it. Activate it to scroll and focus
  the corresponding event. If focus is on an estimate or its shortcut
  when it disappears, focus returns to the clock control. In local-only mode,
  show recorded 100% windows with a known future reset and a recent, attributable
  local or cached reading.
  Show the countdown and the local date, weekday and time.
  Every row with a known reset gives that window's time to reset in a short
  form on its own muted line (「リセットまで 3h」). A reached row puts the local
  date, weekday and time after the countdown, separated like the row's other
  parts, with no parenthesis. An estimate that falls before the reset also
  shows the status word Limit before reset (「リセット前に上限」) in the warning
  color with an icon, so color is never the only cue. The percentage in an
  estimate row is bold and in the warning color from 80%, and the row order
  (reached windows, then estimates by time) does not change. The 80% emphasis
  marks one window and never ranks accounts. The same-pace condition is stated
  once, in the list's accessibility description when the list has a numeric
  estimate, and not in each row's; a rough
  row keeps its own basis. A row's accessibility description writes reset
  dates in the screen's short form.
  Returning to the account list preserves its selection and
  scroll. Opening the outlook revalidates stale or missing quota through the
  same bounded path as account details. Keep eligible values and estimates
  visible during that read.
  An eligible estimate in the account list's detail opens and focuses the
  matching outlook row. Closing the outlook restores focus to that estimate,
  or to the detail heading when the estimate is no longer eligible.
  Select an event to open its account details without changing the account list.
  Put the selected window first with an outline and a labelled heading while
  its exact period remains in the current detail. If the selected period
  disappears, keep the account open and name the missing window.
  With an unknown reset, bind selection and return focus to the originating
  client response.
  Give a current reached window's known reset emphasis in account details,
  with its countdown and local date together in the period card's reset line.
  The event detail's Back icon names the outlook with a compact visible label
  and a full accessibility label.
  From an event detail, Back or Escape restores the event if the same period
  remains visible, or the clock control when it does not. When the account or
  live source disappears, the view returns to the outlook.
  While the search field has focus, Escape clears a filled field or closes an
  empty field and restores focus to its search button. Escape from the button
  follows the current screen's Back action.
  Empty outlooks distinguish no matching accounts, synthetic demo data, no
  recent collection response, and a current response with no reached limits or
  estimates. When a visible current window is still gathering enough history
  for an estimate, show that as the empty outlook's single message.
  While the response is still fresh, an elapsed estimate shows that the outlook
  is waiting for another reading. Reaching the limit still requires a reading.
  In local-only mode, distinguish an absence of current readings from an
  absence of recorded limits with a known reset time.
  Reuse the account list's no-match wording. Pending, loading and failed states
  keep their existing status messages without a second empty-state explanation.
- Account rows include compact meters for every available window, with its
  duration and numerical used percentage. The All filter gives the inventory count. Each tool heading gives its
  matching account count. Scroll the list to reach every matching account.
  At standard text size, rows showing both the 5h and 7d columns align across
  accounts, including rows with a forecast or an extra action. Give a single
  reported Codex period the full meter width. At narrower widths, put the name
  above the meters. At larger text sizes, give each
  period its own line. Meters use semantic colors below 80%, from 80% and at
  100%, while selection and focus use the active theme's accent. High contrast uses
  the platform foreground.
  Refresh and display use the CLI's separate
  [freshness deadlines](../docs/CLI.md#quota-freshness-deadlines). When a
  recorded reset is still ahead, a window stays current until the display
  deadline. A period without a recorded reset uses the shorter recheck
  deadline. Forecasts use their own deadlines.
  Account meters keep the usage color for an attributed previous reading.
  Keep its observation time and freshness in tooltips, accessibility
  descriptions or account detail. Use a neutral meter while a switch or account
  confirmation temporarily holds the data.
  A remembered 100% value stays labelled Previous.
  A missing Claude period shows a neutral dash and an unfilled track in its usual
  position and is announced as unknown. A measured zero keeps its period,
  percentage and meter even when the next reset time is unavailable. A missing
  expected Claude period qualifies for a recheck on focus or detail navigation.
  Codex and other providers show their reported windows and quota scope.
  Once a recorded reset time passes, the cell shows a small reset glyph and a
  neutral empty track across providers. A new record with a future deadline
  restores its window display. A supported fixed weekly cadence can supply an
  estimate in the reset tooltip. Keep the previous percentage in the record.
  Fresh exhausted windows retain the countdown and local reset time.
  Meters do not animate or request extra refreshes.
- Account selection survives refresh when the account remains visible. Changing
  the tool filter or the account-name search picks the first visible account if
  needed. The search opens on demand and narrows the active tool filter locally
  by a case-insensitive name match. Refresh retains old
  data while loading and preserves it after a failure. During an owned watch's
  read-only refresh, show the update in progress and retain readings and
  estimates until their original deadlines. Other replacement reads and
  refresh failures label held readings stale.
  Give the account name a flexible line of its own. Tooltips and accessible
  labels retain the complete name and status. Account details open in an
  inset card at the lower edge without changing the quota cells or row positions.
  The card is as tall as its content, up to the height limit below, so an
  account with no reading gets a short card.
  A compact date identifies a saved login deadline in the row, with its full
  meaning available to assistive technology and in the tooltip. A login that
  needs action is also named in words on the name line, in the warning color,
  so the state does not rest on color alone: "Re-login needed"
  (「再ログインが必要」) for a stale login, a pending re-login approval or a
  Codex login that must sign in again, "Expiring" (「期限間近」), followed by
  the deadline's date when known, for an expiring saved credential, and the
  short state word otherwise. "Approval needed" (「承認が必要」) takes precedence
  on a Claude row whose renewal needs a person (see **Approve in Chrome**); the replaced badge moves
  into its tooltip. A Codex row names its server login and leaves the saved
  deadline to details, and a rejected quota request alone gets no word; its
  own indicator stays. The words take the place of the warning icon,
  so the row keeps its height and its columns; neutral login states keep the
  info icon.
  The card fits its contents up to the space available in the lower half. It
  leaves the provider and account visible in the heading, with Switch options
  when available. [Account detail sections](#account-detail-sections) orders
  its contents. Each period's card puts remaining capacity, the reset
  and the eligible estimate together. Without an eligible estimate, a reason
  that comes from a failed, refreshing, waiting or inactive reading stays
  visible as a short word in the warning color, such as "Reading failed"
  (「取得失敗」) or "Refreshing" (「更新中」), under the card's two lines. The
  full reason is the tooltip and accessibility description, the period's
  Forecast line and an entry in the forecast conditions disclosure. A single
  observation is a dated point in the corresponding period. A replay with
  matching saved history uses the dated
  saved points. Keep provenance and credential evidence available on demand. Close the card with Escape or a
  click outside it, including on the selected row. The outside click only
  dismisses the card. Focus returns
  to that row. Put refresh and re-login beside the filters. The refresh
  tooltip describes the source, collection status and any failure. Announce
  refresh progress and failures to assistive technology.
  Source updates keep the viewport anchor by row identity when that row survives;
  rows above the viewport can be inserted, removed or change height. Account rows
  are built as they enter view, with the framework's overscan; the expanded
  previous-overview snapshot remains one row with no virtualization of its
  internal records.
- System, Light and Dark use native appearance APIs. Copy the platform theme,
  retain font/spacing metrics and leave high contrast unchanged. The overview
  and management share a blue-gray accent tuned to the current appearance and
  lightly blended with the system accent where available. Semantic status has
  numerical text as well as color.
- The macOS overview and management window share the selected background.
  Opaque is the default and uses solid light or dark surfaces. Frosted glass
  follows the same palette with a tinted blur. Dark glass keeps white text
  over deeper slate glass in both appearances. Clear glass uses a translucent
  light or dark surface with matching text and provider marks. In the
  overview, tool names and marks sit directly on the shared surface, with a
  subtle fill for account rows. Keep the provider identity and text fully
  opaque. Apply translucency to surfaces and use a quiet tint for selection.
  Reduce Transparency and Increase Contrast use the opaque surface.
  Settings saves one background choice
  and applies it to both windows. The command palette, switch review card
  and account detail popup use the
  overview's raised surface. Give it enough tint to keep the text readable
  over the list and the desktop. The palette uses the overview's accent for
  selection, input and keyboard focus, and repeats the same action icons in
  search results. The tooltip and accessible name give the full name of a
  clipped command.
- Derive hover, selection and focus from the active theme. Keep status colors
  tied to quota, authentication and warnings across appearances.
- The key-shaped K identifies the app and menu bar. The account switch keeps
  its arrow icon. Tool headings pair names with compact provider marks.
  A filter with a provider mark uses it with an accessible label and tooltip.
  Provider artwork retains its supplied colors and proportions.
  Selection uses a quiet surface, while focus keeps a distinct native
  indicator. The Settings page presents theme choices directly.
- The overview toolbar exposes Sessions, Settings and Hide in that order.
  Account, Project and current records are palette
  commands. Keep the toolbar's positions as account details change. In
  a switch view, place Back on the left and contextual actions on the right.
- The palette icon and its small shortcut label sit beside the refresh
  controls. Command+K in the
  overview opens a searchable palette of the available
  actions. It opens the same screens and switch review as their controls.
  Text inputs keep their own keyboard interaction. Use the close icon or
  Escape to close the palette and restore focus. Leaving the overview clears
  the search.
- The management window keeps Account, Profiles, Project, Companions, Existing sessions
  and Settings (アカウント, プロファイル, 作業先, 周辺ツール, 起動済みセッション, 設定) in a
  fixed left sidebar at regular widths. The page heading and actions sit above the
  independently scrolling detail pane. Narrow windows and larger text can
  use a horizontal tab strip to give the detail pane more width. The labelled
  tab list binds the active tab to its panel in either layout. Arrow keys,
  Home and End change the section while focus stays in the list. Tab leaves
  the list without starting a read. A switch progress or result shortcut,
  when present, comes before the selected section's controls in the Tab order.
  Group related settings in low-emphasis panels. Keep the state below its
  label and align controls in a second column when it fits. Keep compact
  actions beside the label when there is room. Stack controls below the state
  when the window is too narrow or the text is enlarged. Give the heading and navigation a
  readable surface in glass themes and place provider marks on small solid
  backplates.
- In Settings, the menu bar quota setting defaults to Logo only. Choose
  Global to select a tool and follow its effective global account, or Fixed to
  select one account. The global tool list is available before data loads and
  shows the resolved account when known. Both modes use the same account
  records. A missing or previous gauge triggers a short retry sequence for the
  displayed account. With a running watch, scheduled reads continue at the
  existing cadence after that sequence. Without a ready watch, slower cached-only
  retries continue until a usable reading arrives. A missing reported window
  keeps its empty track after reset. The desktop projection retains the original
  reset evidence when available. A Codex window absent from a reading that reports
  the other standard window is omitted and noted in the tooltip. Center a single
  reported bar. In the two-bar layout the five-hour window is above the
  seven-day window. Bar length defaults to
  usage, as in the overview. Choose Remaining to show available capacity.
  A cross marks exhaustion in either mode. With Used, the exhausted bar still
  runs from the cross to the end of the track; with Remaining, the track stays
  empty. Hollow bars indicate unavailable values. Show a previous reading with
  reduced opacity and its original timestamp while the recorded window is still usable. When the reset
  time is unknown, keep the measured percentage as a previous value once it is
  due for a refresh. Keep the last usable reading visible and marked as previous
  while Overview refreshes or reports a refresh error. If readings disagree on the selected account or
  registration, wait for inventory confirmation before showing its gauges.
  After switching,
  use account-attributed cached readings as previous values. Wait for a new
  reading before using shared local data from before the switch. The first
  report after a switch or a cleared collection applies its own CLI-selected
  previous periods at once. Readings held from before it and saved history
  wait for the next report.
  For a missing Claude period, consume the CLI-selected previous period
  for that registration, including an independently verified window omitted
  by a later partial response. Keep its original time and use the previous
  treatment until its reset. A verified elapsed reset replaces older readings
  for the same period. A newer observation for that period takes precedence.
  Each window uses a continuous bar. Choose Monochrome
  or Color after selecting a quota target. Color follows the menu bar's own
  appearance and uses the overview's quota colors. The logo mirrors current
  warnings and exhaustion across the two windows, with red taking precedence
  over orange. Increase Contrast uses the system's monochrome icon. Hover for
  the account, bar values and reading time. Each of the three choices (Logo
  only, Global, Fixed) carries one visible line under its radio that says what
  the menu bar then shows: only the logo with no gauge, the quota of the chosen
  tool's current global account, or the quota of one chosen account that a
  global switch does not change.
- The Overview source in Settings is a labelled choice of two buttons,
  「CLI の記録」 (CLI reading) and 「架空のデモ」 (Synthetic demo), not an icon
  action: it chooses a mode that stays selected, so its words stay visible. Like
  the shared and isolated mode choice, the selected one shows a check mark and
  the choice changes only when a button is pressed. Tab moves between the
  buttons and arrow keys do not switch, because a switch discards the current
  readings. The button of the other source performs the former switch or read
  action; an unavailable source is disabled. While the CLI is chosen but has no
  reading (a failed or pending read), a labelled 「CLI から取得」 (Read CLI)
  button beside the choice retries. While the demo is chosen but management
  holds a CLI reading, a labelled 「架空のデモに切替」 (Use synthetic demo) button
  stays beside the choice and clears that reading. When the source is the
  local-records-only reading, its status line stays under the heading. Section
  headings of disclosures in Settings name what they hold: Collection
  schedule and history (「計測の間隔と履歴」) holds the interval, retention and
  delete action.
- Settings ends with one small muted line naming the app's version and the
  connected kae's (「kagikae 0.27.0、kae v0.27.0」). The app's version is the one
  a release-shaped bundle was staged with (`build.sh --release` embeds it); any
  other build reads as a local build with the source revision Go recorded,
  when there is one, shortened to 7 characters with `-dirty` when the build
  had uncommitted changes. The kae version comes from `kae version --json` on
  the binary the app reads through, once per reader when Settings opens; a failed
  read says the version is unknown and is retried the next time Settings opens.
  Without a connected CLI (the demo and offline renders) the line says kae is
  not connected. When a release app and its kae report different versions, a
  quiet warning-colored note says so under the line; a local build is not
  compared.
- The effective shared account uses an accent check mark with a tooltip and
  accessible label. Use a neutral tone for the switch arrows and give the
  switch button the standard icon hover and press feedback. Leave both icons
  unframed at rest. Use a filled check badge and an outlined switch button
  in high contrast. Match their size and glyph stroke. Center the check, switch action,
  and inline progress vertically in the same fixed slot before the name.
  Other recorded selections keep their mode label, independent
  of the account selected for inspection. This indicator is
  not a directory binding or evidence of a running session's login. Watch
  snapshots distinguish the shared recorded selection from global isolated
  selection; unknown selection/mode stays explicitly unknown. A switch starts
  from the CLI's `global_selection` when every row of the tool carries the same
  decision. Missing, undecided or disagreeing decisions leave the starting
  selection unknown.
- The watch and saved overview request the [shared Claude reading](../docs/CLI.md#claude-statusline-input)
  separately from account rows. Both All and the Claude filter can show the
  shared reading, including when there are no registered Claude accounts.
  When Claude account rows are visible, their header has an info icon. It
  opens the separate shared record below the accounts. The provider heading
  also offers the official default-login check when the selected account's
  usage is missing or stale, or the selection is unknown. The check shows
  its own feedback below the accounts after activation. An elapsed window in
  this result uses the same reset glyph as the account rows and keeps its
  original reset time in the tooltip. Each other window follows its own
  deadline. Omit the shared disclosure when one visible Claude account
  already displays the same set of locally sourced windows, including cache
  replays. Compare known reset times at whole-second precision. A fresh
  verified provider reading for the selected shared account also covers the
  disclosure when it displays every still-open period in the shared file, even if usage
  differs. Keep the disclosure when the file has an unmatched period. Its
  values are never assigned to the selected account.
  If the final shared window resets or the record disappears with no Claude
  accounts, selection returns to All. If the disappearing filter held focus,
  focus moves to the selected filter. The shared usage card can show an
  observed limit's reset and stays separate from accounts and forecasts.
  In local-only mode, a current shared reading below the limit
  counts as a local record for the Outlook's empty state. On macOS and Linux,
  Settings offers a collapsed setup control for a connected CLI. The copy
  action writes a `statusLine` snippet to the clipboard. The snippet uses the
  connected executable. Claude Code settings
  and launch state are outside that action.
- A chevron and the account disclosure's accessibility state indicate whether its
  details are open. Its accessible name starts with the tool and account, followed
  by the recorded selection label when present and the usage summary. Its help
  gives reset times, reading provenance, credential status and forecast details
  when available. Previous usage appears in help when the name summarizes
  current windows. The reading time, its age with the stale label and its
  source are the first rows of the table that opens Reading and
  authentication. The palette's Accounts command opens the management window
  on the selected account's row.
  Recorded global selection and a directory's binding stay distinct.
- Codex overview rows show the login state of the account's verified
  kae-managed shared-config App Server when a completed watch report supplies
  it. Missing or ambiguous observations have an unverified state in the
  account details and re-login tooltip. The re-login list uses the verified
  server login state when available and identifies the unverified server scope
  when there is no saved classification. It retains saved expiry warnings and
  distinguishes a rejected quota request from the server login state. A dated,
  attributable provider response shows that authentication was accepted for
  that quota request. A cached or local usage reading provides no such evidence.
  During collection, the overview and re-login list can show a fresh file
  login confirmation scoped to quota when the App Server login is unverified.
  The re-login list can also show other scoped quota confirmation when neither
  managed login nor saved expiry is known. Details identify the server scope
  and report the saved relogin deadline independently. Other sessions and
  stores have their own authentication. The row key opens
  re-login in all three states. Foreground, manual and menu bar projections
  keep the original managed observation for the same registration, recorded
  selection and saved credential classification. The observation expires
  after 15 minutes and is withdrawn by a completed scheduled report without
  matching evidence, conflicting inventory, a credential or selection change,
  or stopping collection. The compact quota confirmation is also withheld
  while account inventory is in conflict.
- Show the independently verified provider percentage for each Claude window
  when available. If a statusline reading for that window has no usable
  percentage, an attributable previous provider reading for the same unelapsed
  reset can fill the disputed meter at its original age. Use the verified replay ahead
  of a remembered local percentage for that reset. An elapsed sibling keeps
  the timestamp of its own statusline record. With no matching provider
  reading, keep the disputed meter empty and its reset countdown visible in the
  overview and details. The compact meter can show the last accepted callback
  in the percentage slot with a previous-reading label and its original time
  in the tooltip.
  The menu bar uses its unknown gauge. Explain the missing percentage in the
  period's tooltip and accessibility description. The other valid period stays
  visible, and a new reset window can display its own value. If a partial
  statusline callback omits a still-valid period, show its display fallback
  with its own recorded time and freshness. When the fallback is the only
  visible reading, use its percentage, source and time in the account's
  accessible summary. In details, show the reading and its reset together.
- The regular provider-enabled watch can read Codex quota from the account's
  verified terminal-local App Server first when Codex automatic login maintenance
  is enabled. Overview activation can request a first
  server read before the previous cache expires. The watch coalesces requests
  and keeps previous readings while it checks. A usable saved App Server
  reading for the same registration can reappear after the watch restarts or
  loses its connection. Age that reading from its original receipt time, and
  keep the saved quota separate from the current login status and forecast.
  A live App Server response carries the CLI forecast and trend through the
  same checks as other sources; a saved replay carries none.
  Details and menu bar tooltips use `observation.app_server_received_at` to
  identify the source and original receipt time for cached replays. Mark the
  replay as previous after ten minutes and leave unelapsed gauges visible.
- After a confirmed browser login update, retire the affected account's previous
  approval notice and refresh the account listing and automatic renewal status.
  Codex discards the affected account's previous managed-login observation. If
  its watch is running, begin a fresh generation to verify the managed login.
- For a matching Claude shared-config selection, the overview and re-login
  list show the latest expected end when an official deadline observation is
  available. The observation retains the time Claude reported the date.
  When cached and scheduled checks disagree, accept the result of a check
  that began after the other finished. Conflicting overlapping checks and
  checks dated in the future leave the deadline unverified. A failed or
  partial cached read or an unordered clock rollback withdraws the date at
  publication. A delayed result from an earlier check cannot restore it or
  transfer its date to a different shared-config selection. Use a neutral
  unverified label in the overview and re-login list. In the details or tooltip,
  explain the verification failure when the CLI supplies a recognized reason.
  Give an explicit undated report its own label. A login the CLI reports as
  `rejected` reads "Login no longer valid" (「ログインが無効」) in the warning
  color, needs a re-login in the list, and gets no note that the account stays
  usable through its managed login. Descriptions retain the shared
  login's selection time and the saved snapshot's separate deadline. Refresh keeps a
  shared observation only while the same account registration and selection
  still apply, following the CLI's cached-inventory and scheduled projections.
- Saved-authentication views consume the CLI's snapshot `credential`/`relogin_by`
  classification. Missing classification means unknown; it does not establish
  healthy authentication. Usage reset, access-token renewal and the saved expiry
  estimate describe separate events. Outside the Codex overview, an expiring
  snapshot badge with a supplied estimate uses a short local month/day. Tooltip,
  accessibility and details show the recorded classification, full local estimate
  and check time. The check time is the watch report's observation time or the
  completion time of a manual list read. A missing
  classification stays explicit in details and screen-reader output. The clock
  does not reclassify retained credentials.
  Each watch snapshot replaces the saved-authentication
  projection using its optional fields, independently of usage success. Missing
  fields replace prior values with unknown; late snapshots from a stopped or
  superseded collector are rejected. Account details label the managed Codex scope
  explicitly. Account-attributed quota responses identify the account and time
  of the request.
  In local-only mode, the expanded account detail offers an explicit expiry check
  using the cached-only listing. It reads saved accounts and presents the selected
  account's result in the credential section with its own check time. The result
  stays separate from the overview rows, active selection and re-login guidance.
  Leaving the detail or losing window visibility discards the read and its result.
- Presenting the connected overview reads the CLI's renewal settings even if
  the window opens without focus. Returning focus during the same presentation
  follows the renewal status read interval. A tray that stays hidden does not
  check renewal.
  While the shared choice is pending, it shows an inline confirmation for
  eligible managed Codex logins. Enabling starts the CLI's user background
  watcher, which can continue after the app quits. **Keep off** saves a decline.
  Both initial actions require the CLI's choice to still be pending. Settings
  shows the same choice and whether its watcher is running, and provides on and
  off controls after confirmation. If renewal is on and the watcher is
  stopped, Settings offers to start it. The renewal setting is absent in demo and
  local-only mode. For a CLI that supports scheduled Claude renewal, the overview
  presents a choice until consent is recorded. Afterward the Settings icon's
  tooltip shows the Claude status. Settings shows a verified schedule between
  passes and, if registration is missing,
  offers to register the job. A disable result or a successful status read can
  report a saved Claude opt-out with cleanup pending. Settings shows renewal
  as off and offers to retry disable. Only a successful disable clears pending
  cleanup in the app.
  Each provider is one line in the renewal group: its name, its state after
  the name, and its actions in the settings action column. While a provider's
  renewal is on, a short muted line under it says when its job acts (from 30
  minutes before the Codex access token expires; from 7 days before the Claude
  login ends). Its tooltip and accessibility description keep the full
  sentence of what the job does, in the scope of the CLI's text status. When the CLI reports
  `job_binding_stale`, Settings shows that provider as on but stopped, never
  as only on, with the reason and that kae goes on by itself once the
  executable is back, or registers the one a terminal finds when `kae` runs there without
  arguments. The report does not tell a missing tool from a moved kae, so
  the commands follow for the moved kae only:
  `kae relogin --automatic enable` for Codex, whose stopped watcher keeps
  **Start background watcher**, and `kae relogin --automatic disable claude`
  followed by `kae relogin --automatic enable claude` for Claude, whose row
  offers **Resume automatic renewal**: it runs that pair in order through the
  same CLI write path as the other renewal actions, stops at the first step
  that fails or does not leave the job disabled, reads the status once, shows it
  and notes that the resume did not complete. The
  row keeps **Turn off automatic renewal** beside it. The overview tooltip
  shows the stopped Claude status too. A stopped provider shows one short line
  with the stop time and cause, whose tooltip and accessibility description keep
  the full reason and the exact time, then how the job goes on. Below
  that, Settings lists the report's `last_checks` as a table under small column
  headings: one row per account with its name, check time, result and, when
  any row has one, the Claude login deadline. A result that needs a person
  (the menu bar's attention table) or that keeps failing (`failing_since`) takes the warning color. Each row reads to
  assistive technology as the whole check line with exact times. A note sits
  under its row when the
  dedicated Chrome profile is not ready, the login is no longer valid
  (`login_rejected`), it may be signed out without confirmation
  (`signed_out_unverified`) or the Claude settings still name an earlier login
  (`reference_stale`, with `kae use claude` naming the account), or when a
  login was not checked or renewed, for Codex (`ownership_unverified`, `store_in_use`,
  `store_unverified`, `retry_record_unusable`) or Claude (the causes in ../docs/CLI.md
  § Automatic login maintenance), which a stopped job's rows leave out, or when the
  Claude account has no managed login (`not_covered`, with the command that makes one). Rows name
  accounts only, never an email. A check
  `reason` the app does not know keeps its row without the note. A report
  with an unknown result or other token, an account name that cannot be a
  switch target, a repeated account, or `job_stopped_reason` without
  `job_stopped_at` is unreadable.
  When the last status reads show something the job could not fix, the menu
  bar tooltip and the tray menu add one line each, and macOS notifications are
  not used: a job that waits for a missing executable, an account waiting for
  browser approval (`pending_browser_accounts`), and an account whose last
  check needs a person (`relogin_needed`, a rejected login, `login_rejected`,
  a login that may be signed out, `signed_out_unverified`, or a Codex login that kae
  cannot tell apart from the others, `ownership_unverified`), and a Claude account whose checks or
  renewals keep failing (`failing_since`), which names `kae doctor claude` because the cause decides the
  command. It does not count as an approval that is needed. Any other Claude account line ends with the
  row's `relogin_command` under the exact-match rule; a Codex account line
  names the account only. Lines name the provider and account, never an
  email or path. The tokens that need a person are one table, so a new
  check result or reason adds a row there. The lines follow the last status
  read, which a hidden tray does not repeat.
  When only Claude consent is pending, show its scope and background effect
  alongside the choices at compact width. When both choices are pending,
  show the short shared background note. Keep these choices in the scrolling
  list so they remain reachable at large text sizes alongside the account rows. Each renewal action has an accessible
  name that identifies its provider, and retry checks only that provider.
  Claude actions keep keyboard focus on progress and return it to the resulting
  control if the user has not moved focus. Holding Enter or Space through
  a status retry cannot submit a newly focused Claude choice. Renewal stays
  separate from quota collection and the deadline shown for each account.
- On macOS, open the common re-login path beside its Overview row when space
  allows. Keep the list and its scroll position in place. The modal panel
  restores focus to its row key on Escape or Close. Keep an authorized sign-in
  attached to the same account when the menu-bar panel hides as Chrome takes
  focus. Use **Advanced options in Management** for profile settings, additional destinations
  and recovery in Management. **Review login destination** is the initial action
  for Codex and in Management; a Claude row's key starts the one-step
  approval below. Opening the guide
  uses the selected account already in memory. The button requests a read-only shared-config preview. The reviewed
  destination and profile precede a separate confirmation to update the login.
  Require the CLI preview's Chrome review identifier for confirmation.
  A change to the reviewed account, store or profile returns the user to review.
  When the active shared Claude row has a verified ordinary reminder or an
  ordinary deadline matching its account and registration timestamp, its
  Overview sign-in panel offers **Copy re-login command**. With only an
  estimate, use the copy action after the managed browser action when both
  are available, or focus Copy when browser re-login is unavailable. An
  estimate raises no warning. Keep managed browser actions and any in-progress result in
  the same panel. When there is an active managed sign-in, its controls
  retain focus. Show a compact ordinary Claude deadline estimate on the matching
  globally selected Overview row, with the full date and time in its tooltip
  and the re-login list. Keep a date without a matching visible account above
  the re-login list. Opening Overview revalidates the consented ordinary
  estimate, retaining the previous date while its status read is pending.
  Settings can show the estimate in the renewal tooltip. Re-login actions
  use the CLI's separate handoff.
  A verified pending browser approval is surfaced on the matching account row.
  The confirmed guide offers **Continue in Chrome** for a pending approval.
  It opens the reviewed profile only after the user's action.
  **Approve in Chrome** is the one-step form of that approval, offered on
  every Claude account so that a re-login is one press. On a Claude Overview
  row it is the row's key, the row's only action button; Settings shows it as
  a button naming each Claude account below the check lines when they are shown.
  It needs browser re-login and the sign-in guide, not a readable renewal
  status. Where it is not offered (local-only mode, browser re-login
  unavailable, or the account holds a saved approval outcome), the key opens the sign-in panel as
  a Codex key does. Whether the renewal needs a person decides only the row's
  "Approval needed" word and, with the row's re-login warning, the key's
  warning color: a pending browser approval (`pending_browser_accounts`) or a
  last check in the attention table (`relogin_needed`, `login_rejected`,
  `signed_out_unverified`, `ownership_unverified`). A stale settings reference (`reference_stale`) is
  not in that table: its fix is `kae use claude`, not a re-login. An account
  whose Apply this app confirmed leaves that set until a status read reports a
  check newer than the Apply. Before the press, the key's and the button's
  label, tooltip and accessible description name the account, the login store
  the update saves to (shared-config, with its note about ordinary terminals)
  and that Chrome opens in the profile kae uses for the account; the key's
  tooltip and description then keep the row's credential evidence, and
  Settings also shows the description as visible text under the button. No
  request is made to show them. One press opens the row's sign-in panel, or
  from Settings the guide, and reviews the shared-config login, the managed
  login the renewal job watches, for every Claude account: the globally
  selected one too, even while Claude's settings do not name a managed login.
  The app takes the Apply's result as the CLI reports it: the CLI decides
  whether Claude's settings then name the renewed login and prepares a
  dedicated Chrome profile when none is mapped. After the press, the panel's
  Review login destination reviews the store of the result it shows. The review is the read-only `--dry-run --json` one and, only when that
  result would offer **Continue in Chrome** (the same conditions: a matching
  review identifier, `apply_supported: true`, a present or preparable profile,
  no settings conflict), the same Apply follows with that
  review's identifier. Nothing is applied without that matching review, so the
  separate Review page is the only step dropped. Any other result stops at the
  ordinary review result of the same panel or guide (its message, **Review
  login destination** again and the terminal routes), with one line saying the
  one-step approval stopped for review: asking the user to continue when the
  result still offers **Continue in Chrome**, and otherwise to resolve the
  result shown. The button and the Cancel it hands focus to ignore repeated
  activation, and from Settings focus rests on the guide's status, so a held
  Enter or Space cannot reach an approval, its Cancel or Back. A running
  operation disables every other account's Settings button, and a key pressed
  while a collection or another operation runs opens the panel without starting
  the review; each account is approved by its own press. Approving several accounts together does not exist yet: it
  waits until a same-account re-login is shown not to stop open conversations
  ([batch approval](../docs/ROADMAP.md#batch-approval-of-near-expiry-claude-logins)).
  A Codex row's key opens the panel at Review login destination.
  During the operation, ask for approval in Chrome only after the CLI reports
  the visible handoff. After the CLI finishes waiting on Chrome, show the
  update in progress until its final result arrives.
  A prepared Codex approval carries the binding through its separate apply step.
  Keep the primary control's focus through the pending status and the next
  decision. Held Enter or Space must not cross from review into approval.
  **Other sign-in options** starts collapsed and includes temporary verification
  and dedicated Chrome setup when available. When a matching CLI preview
  reports a missing dedicated profile with `prepare_on_relogin: true`, the
  normal update action prepares it. With older CLI previews, offer
  **Open dedicated Chrome** for a missing profile. That action opens the
  selected account's profile through
  `kae relogin <tool> <account> --setup-browser --json`.
  For an omitted or unverified profile or an unconfirmed mapping, keep setup
  under **Other sign-in options** and point to `kae edit` for mapping checks.
  The guide accepts a successful `browser_setup_opened` receipt for that
  account and prompts the user to sign in and close Chrome.
  When the guide finds a configured mapping, it hides dedicated setup. If
  the configured folder cannot be verified, it shows the reported alias when
  available and directs the user to check the folder and the mapping in `kae edit`.
  A successful preview that omits the profile clears earlier mapping evidence.
  A failed preview retains the mapping observed in that guide.
  For managed Codex, **Update shared login** authorizes the CLI to update
  the reviewed shared-config destination. Chrome opens when approval is needed.
  The guide shows the profile observed during the preview and the CLI reads
  the current browser setting when opening Chrome. The review describes unknown store occupancy as
  unconfirmed current use. When the CLI confirms a saved browser approval for
  the reviewed account and shared-config scope, the guide tries to apply
  it once if it stayed open and the update was not cancelled. The automatic
  attempt keeps the current keyboard focus, including Cancel if it is still
  focused. A typed retryable, busy or unsupported apply-only result leaves
  **Apply saved approval** available after reopening the guide or reviewing
  another account. A busy result with `unverified_codex_version` names the
  running Codex version that kae has not verified. If the CLI stopped before
  returning an approval ID, offer a fresh review. Defer temporary verification
  while a confirmed approval is pending. The automatic attempt and retries pass
  the same approval ID to the CLI's apply-only action. An unconfirmed write or
  an unusable result from either command keeps recovery guidance for that
  account and suspends sign-in actions for the rest of the app session. The
  guide asks the user to check the managed login and shows the preservation ID
  when available.
  A Claude update of the shared-config login of a row the CLI reports with
  `user_settings_reference: true` states that ordinary terminals also use that
  login, because the real Claude user settings name it. For any other Claude row
  it states that it renews the managed launches' login, and that, while
  Claude's settings do not point at a managed login, ordinary terminals read
  the global login instead. An Apply result with
  `user_settings_reference_written: true` (the re-login of kae's current
  Claude account pointed real user settings that had no reference at the new
  login) replaces that note: ordinary terminals now use this login too, and the
  note's tooltip and description give the result's `backup_id`, the backup
  `kae rollback` restores. A result without the field, as from an older CLI,
  keeps the note before it.
  A successful Codex update that reports `method: "app_server_reauth"` also
  states that the running Codex server loaded the new login, and that use in
  later session requests is unverified. Other successful updates show only
  the updated shared-config login.
  For Claude, start with a read-only `--scope shared-config --dry-run --json`
  review. Offer **Continue in Chrome** when a successful schema-version-1
  preview for the selected tool, account and scope includes
  `apply_supported: true`, also when it reports `in_use`: the CLI runs that login
  beside open conversations. The Chrome profile
  must be available or have `prepare_on_relogin: true` in the preview. Before the
  approval the panel says that conversations open from `kae run` stay on their
  previous login, or continue with the new one if theirs has expired. After it, a
  result with `login_replaced_in_place: true` says that open conversations continue
  about a minute later with the next message; any other says to reopen one whose login
  expired. Each is shown always, because the app cannot see the conversations. A preview reporting `in_use` without
  `apply_supported`, as from an older CLI, keeps review available
  so the user can check again after closing the sessions using the store.
  Show that advice alongside the mapping guidance when the mapped Chrome
  folder is unavailable.
  A `claude_settings_conflict` in the preview or Apply result says that a Claude
  shared link has a problem or that kae cannot read a Claude settings file. It
  offers the text `--dry-run` preview of the same scope with a copy action, which
  names each file and its fix, and leaves the review action available.
  When the preview reports `uncarried_settings`, the review says before Chrome
  opens which kinds of Claude settings the re-login does not carry, with their
  counts, and what to do about them. The notice holds nothing back: the
  one-step approval still goes on to its Apply. It stays while the Apply runs
  and on an applied result, because the user acts on it after the re-login. The
  Apply report carries no such list, so the result says that it is what the
  preview found. It does not show a setting that changed after the preview, or one
  that only the new store turned out to have no place for.
  An outcome this version does not know is left out, and an unknown kind reads
  "other settings".
  Apply calls the CLI with the same tool, account and scope. Confirm selection
  for subsequent managed launches only on a matching successful report with
  `status: "applied"`. Leaving the guide discards the review.
  Claude can verify a temporary login, with email-only matching shown
  separately. The guide for the recorded active Claude account in shared global
  mode also offers **Copy re-login command** for the account's
  `relogin_command` from the CLI. The app copies it only when it is exactly
  `kae relogin claude` followed by the row's account name, shows no copy
  action otherwise, and never composes the command itself. For a verified
  ordinary reminder it copies the status report's `ordinary_relogin_command`
  instead, only when it is exactly `kae relogin claude` or that command followed
  by the reminder's account, and shows no copy action otherwise
  ([CLI.md](../docs/CLI.md) § Automatic login maintenance). Surface it directly for a
  verified ordinary reminder or when browser re-login is unavailable. Otherwise
  put it under **Other sign-in options**. Copying writes the command to the
  clipboard. The CLI checks the active account when the user runs it.
  A Claude key starts the shared-config review above, so the Overview panel
  reaches the following review only when it shows no result of its own, as
  when the one-step review could not start. For the selected global shared
  Claude account, the Overview panel's explicit review then uses `--scope global --dry-run --json` instead of
  shared-config unless its row carries `user_settings_reference: true`, whose
  shared-config update also reaches ordinary terminals; an ordinary reminder is not required, because a credentials
  file beside the default item suppresses it. When the CLI refuses that review
  or its Apply with exit `10` and reason `ordinary_uses_managed_login` (the user
  settings name a managed login although the row carries no
  `user_settings_reference`, as after an older kae dropped kae's record), the
  panel says that ordinary terminals use the managed login and offers **Copy
  re-login command** for the error's `relogin_command`, only when it is exactly
  `kae relogin claude` followed by the row's account name. A pending or saved shared-config
  approval takes precedence over that review, and Management stays on
  shared-config. A finished Management result does not choose the Overview
  scope. The review binds to the reviewed registration and Claude selection; a
  recapture or a selection change, even away and back and even one a watch
  reports while the confirmed rows are kept for inventory confirmation,
  discards it, while started work completes on its own binding. The panel offers **Continue in
  Chrome** only for a matching global preview with a Chrome review identifier,
  `apply_supported: true` and a present Chrome profile, then applies with the
  same account and scope. A matching `status: "applied"` reports the login as
  saved; only `login_deadline: "extended"` with a valid `login_expires_at`
  reports renewal. Any other combination keeps the deadline unknown, and a
  date is shown only with a verified comparison. The short result keeps the
  readback in its tooltip and never claims use by open sessions. The global
  update shows no Chrome wait, because the CLI cannot observe that browser.
  Its progress row follows only the CLI's ordinary login phases for that
  invocation: **Claude sign-in in progress** once the CLI dispatches the
  official login after its final checks, then **Checking the sign-in result**
  after that login returns without a launch failure. Neither phase claims
  a visible Chrome window, an approval or a changed credential. Without
  phases, the row keeps the generic update text. A phase never moves back,
  managed Chrome stages are ignored here, and a phase after Cancel or the
  final result changes nothing.
  Its success refreshes the ordinary deadline estimate and leaves a
  shared-config handoff and observation in place. When such a handoff arrived
  during the update, the panel keeps the update's result or interruption line
  above the handoff's review action. A preview without apply
  support, or the CLI's `ordinary_login_awaiting_safe_application` refusal,
  shows the command copy as the route; a cancellation keeps its interrupted
  outcome.
  The Overview panel of the selected global shared Codex account reviews the
  ordinary login the same way, with the same precedence of a managed approval
  and the same binding to the registration and the Codex selection. It omits
  the managed login status line. After a failed refresh the previous list still
  selects this panel, because the CLI checks the selection again. It leads with what works now: `kae relogin codex`
  with **Copy command** as the primary action and first focus, for a terminal outside bound
  directories after stopping the sessions that use the login. That form logs
  the active global account in again and keeps the new login live
  ([CLI.md](../docs/CLI.md#outside-a-bound-directory)). Before the review starts, the panel says
  that a Chrome approval can only be saved and that this version cannot apply
  it, so the review and the save are secondary actions.
  A matching global preview with a Chrome
  review identifier and a present profile, or `prepare_on_relogin: true`,
  offers **Save approval in Chrome**. That action runs
  `--scope global --browser-login prepare` with the reviewed profile and shows
  the Chrome handoff. A matching `status: "prepared"` with a `prepared_id`
  reports the approval as saved and says that this version cannot apply it to
  the ordinary login yet. A repeated prepare after a restart can return the approval saved
  earlier without opening Chrome. The panel then shows the CLI's `expires_at`
  as the deadline. Without that field it says the approval expires 30 minutes
  after it was saved. An unreadable deadline makes the result unusable.
  The panel offers no update or apply action for it. The saved
  approval stays on the account for the app session while its binding holds.
  Management can still review and update the same account's shared-config login.
  Focus rests on its status, and **Discard saved approval** passes the ID with
  `--browser-login discard:<id>`. A confirmed discard, a missing approval, or
  the `prepared_login_changed` refusal ends the saved state; the last
  says the other approval was left in place. A busy store or an unusable
  discard result keeps the ID for an explicit retry. A cancelled approval
  reports the login unchanged. An unusable or unconfirmed prepare result has
  no ID, so the panel offers no discard and shows the terminal command for
  discarding before another approval.
  Codex can also verify a temporary login. The app keeps a browser operation
  tied to the displayed account when Chrome takes focus.
  Cancel signals the CLI and waits for its result. The CLI rechecks the
  target, controls preservation and owns the credential write. The terminal
  recovery commands are under a collapsed disclosure. Back from an Overview
  entry preserves its filters. Back from a direct Management entry reveals and
  focuses the account in Overview, clearing or changing filters that hide it.
  The re-login list orders its rows by need: a login to renew, an approval due,
  a deadline coming, then no warning. The state word leads each row in the
  Overview row's words ("Re-login needed", "Approval needed", "Expiring") with an
  icon for the first three; color only reinforces it. The word and the tier come
  from the judgement the Overview row and the Management accounts table share
  (the approval first), so the three agree, and the same tiers decide which
  accounts are candidates and what the key's tooltip counts: logins to renew,
  approvals due and deadlines coming. An account whose saved credential is stale
  or expiring stays a candidate even when its Overview row words something else
  (an estimate, a signed-in server login): its tier follows the saved state and
  the row's own word stays in the detail line, where the snapshot part names the
  snapshot without repeating its value. A Codex sign-in that is needed stays out of
  the candidates and shows in the list of every account, unless it waits for a browser
  approval or its saved credential is stale or expiring: then it is a candidate in the tier of a login to renew and
  the key counts it as one. A detail line under the word keeps the shared-login scope, the deadline
  or a rejected quota request, built from parts so that no part repeats the word.
  The re-login list uses the overview's header icon buttons. The back icon
  returns focus to the overview and names the account-list destination in its
  accessibility label and tooltip. Opening or returning to the re-login list
  can refresh cached account metadata.
  Opening an individual guide preserves the selected account and its review
  focus. Navigation adds no preview or provider request. Native Overview
  activation still reads the local automatic-renewal status and revalidates
  cached account readings when eligible. Headless navigation tests can exercise
  those reads through the activation callback with a fake runner.
- Connected management views automatically read the local CLI metadata they
  display. The Project and Settings pages can load shared inventories without a
  selected project. Revalidate the visible tab on return or focus, coalescing
  requests and respecting the refresh interval. The Account page reads cached
  inventory, selection and saved authentication, even with resident collection
  stopped. When a watch result disagrees with a cached inventory observation,
  confirm the changed account metadata through a bounded cached-only reread.
  Preserve compatible watch readings at their original times. Cmd+R refreshes
  the current management tab. Select an absolute project path before resolving tool places;
  desktop cwd is not the current project. The selected path is the subprocess
  cwd, and the CLI owns binding/place resolution. Kae locations are the returned
  directories, not a guessed exact configuration file.
- Successful management groups remain available when another group fails. Mark
  partial warnings and unavailable groups with fixed safe text. Do not display
  or store raw CLI diagnostics. Retained results keep their original source,
  context and observation time; a late result cannot replace another selected
  account/project or become live data after switching to the demo.
- Synthetic management and authentication examples stay explicitly labelled and
  never fill missing live readings. Management reads, explicit switching and resident
  collection are separate operations. Definition contents, upstream settings
  values, isolated switching, binding mutation, history charts and ACP
  connections are outside this app. Collection controls are app settings.
- The default panel is approximately 450×620 DIPs. EN/JA light/dark screenshots
  keep the account list and independent window meters readable at that size.
  Selection expands inline evidence. Escape and an outside click dismiss the
  card and restore selected account focus. Tabbing out dismisses it without
  moving focus back. Management content scrolls to long paths and settings
  locations without growing the compact panel. Larger text remains reachable by scrolling. High
  contrast, a custom accent and 1.5× text scale are exercised with the native
  tester; actual OS assistive technology remains a desktop acceptance check.
- In Management, the title area and sidebar share a surface. Use a slightly
  deeper tone for content and a restrained divider. Keep the depth difference
  subtle in Dark appearance so the content stays readable. Glass backgrounds show
  through the content with a lighter tint on grouped cards. On macOS, inset
  the header around the standard window controls and make its free space draggable;
  the header row's vertical centre is the controls' centre (Height/2 of the title bar). Keep
  content and provider icons readable across solid and translucent appearances.
- Startup creates a tray icon without opening a panel. Demo startup does not
  read the CLI or collection preference. An explicit CLI binary starts the owned
  watch after readiness unless the saved collection choice is stopped. The
  icon opens the anchored native flyout. On macOS each reopen places it again
  beside the clicked icon on that icon's display when MyGo reports the icon's
  screen bounds; dismissal hides it and leaves the app
  resident without stopping an enabled collector. Closing the management window
  also leaves collection independent of window visibility. Quit stops the owned watch and waits for exit;
  settings deletion also waits before clear and prevents a concurrent restart.
  The tray menu provides Open and Quit, after any notice lines. An explicit `--window` mode
  provides an ordinary preview window. No login-item installation is included.
  Check the actual tray click, outside-click dismissal, reopen and Quit on the
  desktop; headless renders cannot establish this lifecycle.
- Buttons and theme choices participate in native focus traversal. Enter/Space
  activate focused controls. Cmd/Ctrl+R refreshes the current source. Japanese
  uses installed system Japanese font candidates rather than bundled fonts.
- Empty, loading, error, stale and no-reading states preserve the surrounding
  interface. A failed initial manual CLI read retains the labelled synthetic
  accounts rather than relabelling them as live.

The minute display timer updates ages/countdowns while the panel is visible;
the separate resident CLI watch supplies data. The module's guides own commands,
preference storage and operational limits: [BUILD.md](BUILD.md) for commands and the window
and menu-bar preferences, [ACCOUNTS.md](ACCOUNTS.md) for the collection preference. The next slices follow
[the native management sequence](../docs/ROADMAP.md#native-management-sequence).

## ChatGPT apps in the overview

With a connected CLI on macOS, the overview opens the ChatGPT apps of
[`kae app`](../docs/CLI.md#kae-app-semantics). A person chose the place and the words
on 2026-12-17.

- Each codex row has a small speech bubble directly after the account name. It opens
  that account's own app, always the same one: after a switch the row does not turn to the
  shared app. Both show the same conversations and send with their own account. While the app is open the bubble takes the
  success color and the word 「開いています」 (Open) stands beside it, so the state does not rest
  on color. Hovering over an open app's control, or reading its description, adds that closing the
  window does not quit the app and that 「ChatGPT で ⌘Q」 (⌘Q in ChatGPT) quits it completely; a
  closed app shows none of it. It goes in the control's tooltip and accessible description, as the
  shared app's help does. The apps are offered on macOS only, so the key may be named.
- The codex heading carries the shared app: 「共通の ChatGPT（今は main）」
  (Shared ChatGPT (now main)). The account comes from the CLI's report and never from
  the selected row. Without one, and while a codex switch runs, the heading says
  「（未確認）」 (unconfirmed) in the warning color. With increased contrast, these controls take
  the text color and an outline, as the other controls do. Large text puts the control on a
  line of its own under the heading, so that the account is not cut.
- Meters, reset times and row height stay as they are without the bubble. A long name
  gives way first. Rows of other tools do not change.
- The bubble is a control of its own outside the row's details button, at least 24 points
  high. Its place is computed in the frame that draws it, so it never shows beside an old
  position after the list opens or a name changes. Tab reaches it after its row, and its
  accessible name carries the account and what a press does.
- Notes stand under the codex heading: one when the shared app was open before the
  last switch or the last time kae wrote the Codex login, and two while more than one app
  is open. They block nothing.
- A press runs `kae app open` once; the controls of these apps wait for it, and for an
  account operation. Exit `3` opens the
  re-login guide of that account, as the row's key does. One line each under the heading says
  another failure, a shared app that could not be brought to the front, a login that ends
  within 24 hours, and settings that were copied again. The last one asks for nothing, so it
  stands below the others with the information mark. The lines go at the next press and when the
  overview hides, unless they are less than 5 seconds old. When the overview is hidden as
  exit `3` arrives, no guide opens and a line says to log in; it also goes once that
  account's login is renewed.
- The state is read with `kae app list --light` when the overview appears, every 30 seconds while
  it is visible, after a press and after a switch, one read at a time. A read asks for no
  saved login, so it never reads the Keychain. It costs 0.05 to 0.1 seconds of CPU time, most
  of it `osascript`. A hidden overview reads nothing, and an account operation holds the reads
  back until it ends. The controls appear with the first answer, so a kae without this report
  shows none and is not asked again. A later failed read shows neither an open app nor an
  account.
- Deleting an app home stays a CLI command.

## Operation navigation and feedback

The overview labels updates by their current data source. Settings opens the
Settings page. Accounts in the command palette opens the Account page and
focuses the selected account's row. The palette's Project command opens Project. The outlook event
detail can open Account for its inspected row. Connected views with missing
management metadata load it as they open.
Overview rows reserve positions for expected Claude windows and omit unreported
Codex windows. Empty quota cells distinguish an unavailable measurement from a
measured zero. Provider identification and account boundaries support scanning.
An inset account detail shows period history without resizing the rows.
The Account page leads with a table of every loaded account:
account (tool and name, the row's heading), login state, deadline and whether the
account is the global selection (the column that states the global selection
for each row). Rows keep the tool and name order and never rank
accounts. The state word is the account's Overview row verdict, from the same
function: "Approval needed" for a Claude renewal that needs a person, "Re-login needed" for a
stale saved credential, a pending approval or a Codex login that must be
repeated, "Expiring MM/DD" (the date when known) for an expiring saved credential
outside Codex, and
the shared-login word for a Claude whose warnings come from the managed login.
Where the Overview row says nothing about a Codex saved credential, the table
fills in from the CLI's own saved-credential judgment, because Management is
the place for details: stale reads "Re-login needed", expiring reads
"Expiring MM/DD" (the same word for Codex), anything else "No expiry warning".
Only a row where the Overview row shows no word is filled in; a row whose
warnings come from another source, or from none, and that shows no word reads
"No expiry warning". A filled-in word takes the warning
color only where the details' re-login key would warn, and a row with no
warning source never shows a warning. Urgent words carry an icon, never an icon
alone. The deadline column shows the saved deadline for every tool, or "No
expiry estimate", in the short form with the exact time as its tooltip and
accessible description.

The table is how the page chooses an account. The account cell of each row
selects it, says it is selected to assistive technology and outlines the row.
The table fetches nothing, and choosing a row reads nothing.

The selected account is shared with Overview, with no state kept between the
windows. An entry from Overview opens the account selected there. An account
chosen in the table becomes the Overview selection at once; when Overview's
filter or search hides it, the filter opens All and the search clears, so the
tool filter never follows the account. The switch result's route to Project and
the re-login guides keep the account they open with. While an operation runs,
no window changes the account: entries open their page on the operation's
account, the table's choice says why it waits, and a listing without the account
keeps it until the operation ends. Choosing an account leaves the session page,
its tool and Project's work in place; the management and session reads cover a
tool and a project, never an account.

Where the content has room for the table and the details side by side (the
navigation rail and a content width of at least 600 points at standard text
size), the details sit beside the table and focus stays on the row, also when
the window narrows. Otherwise choosing opens the details in place of the table,
focus moves to their heading, and Back (アカウント一覧に戻る) or Escape returns
to the table with focus on the row. When the latest listing drops the selected
account, the selection clears and focus moves to the first remaining row of the
same tool, or the first row.

A row offers the Overview row's switch action where the Overview row does, with
the same eligibility, `startOverviewSwitch` route and conditions. A switch that
needs its review brings Overview forward on the review while the Account page is
shown; another page keeps its work and shows the notice, since hiding Management
would close it. While a review is open or a preview runs, the rows' switch
actions are unavailable and say why. A line says that the review is open in
Overview, with **Review in Overview** (概要で確認) to bring it forward, above the
account table or at the top of another page. The quota panel's route to
Overview waits while that review is open. When the re-login guide is available
for the tool, a row also has a re-login guide action, in the warning color where
the details' key would warn. A Tier 2 row has neither.

Beside the details, the table has two columns: the account cell, which also
holds the account's state, deadline and global selection on lines of their own
with the titles the cards use, and the actions, one width in every row. Below
the table width threshold (narrow windows, enlarged text) rows stack as cards
with the same words and keys, so nothing scrolls sideways.
A table row lines its cells up on the middle of the row, so the words and the
icon actions read as one line. Beside the details the account table lines its
cells up at the top, so the account and its actions share the first line.
A card titles its deadline and its global selection. At standard text size in a window at least 440 points wide, the
titles of a card sit in one column beside their values; otherwise each title
sits above its value. The cards of the bindings table and of the batch
re-login demo title their values the same way.
An account's details lead with a heading of its name, the table's word for its
login and the tool's recorded global selection, with the Global selection and
projects disclosure. Panels follow: Quota (the Overview row's meters and values
for the current windows, one window per line beside the table, and an action that returns to Overview with the
account's details open for history and forecasts), the global switch, Authentication
and re-login, and Projects bound to this account (the recorded bindings that
name it, from the bindings Management already read; it reads nothing and says
when Project has not read them). A Tier 2 account has no bindings panel and its
switch panel keeps the refusal. The switch preview owns its impact explanation.
The palette's Project entry focuses the directory field in connected mode; the demo
has no focus stop there, since its bindings table is read-only. Tab from the directory field reaches the
project refresh icon. During a read its clock and accessible status preserve
the row geometry. Until the first reading arrives, the tab says that it is
reading where it otherwise says that nothing is read. A completed binding
operation offers a labelled reread action.
Use a compact header with the destination title for the Settings, Sessions and
switch-result binding entry points. Focus the settings control on direct
Settings entry.
In the main management views, Escape follows the header's return to the
overview when no dialog is open and no focused control handles it. Account
details that replaced the table return to the table first. Returning
restores the opening control's focus. Embedded activity keeps its own Back route.
Holding Escape after returning does not dismiss or change the overview.

Use the overview summary for stale and expiring saved logins across tools.
For a Claude account with a recorded managed shared-config login, use the
shared login's evidence for overview alerts and the launch candidate. Keep the
saved snapshot's expiry in details. When that snapshot is stale, or its expiring
deadline passes while the panel is open, name in details the launch routes that
apply it and cannot use the account until a re-login.
When that account is selected in global isolated mode, use its saved expiry
alerts.
Open candidates in the overview without changing the current filter or requesting
another read. Selecting a candidate opens its existing account guide.
When the candidate clears, return focus to the summary or the filter.
With no warning, keep the key beside Refresh and allow account selection
without interpreting an unknown verdict as a warning.

The warnings above the account list share one attention band, the same part as
the account details' band: the stopped quota watch with its **Restart now**
button ([Collection and forecasts](#collection-and-forecasts)),
the plaintext Claude login, the login of another
account and the moved plaintext login below. They sort by severity (danger,
warning, then information; the band itself sorts, whatever order it is given),
the band shows at most two lines, and the count
(「ほか 1 件」) is a button that shows the rest and turns into "Show fewer"
(「表示を減らす」). With two lines or fewer the band is always closed. Each line has a word and an icon, and a line that has help
gives it as its tooltip and accessibility description. A line that carries an
action keeps it (the Dismiss button of the moved notice), so the count opens
that line rather than dropping it. Dismissing moves focus to the active filter,
which is always drawn. With no warning the band is absent.

When the latest account listing or watch snapshot reports a
[`claude_plaintext_fallback`](../docs/CLI.md#kae-ls-semantics) path, show one
warning line in that band: "Plaintext Claude login found. Check
kae doctor." (「平文の Claude のログインがあります。kae doctor を確認してください。」).
Its tooltip and accessibility description name each path, say that kae moves
the file into a preservation record once no Claude uses it, and say that
`kae doctor` identifies the login and gives the steps to move the file into a
private folder ([Recovery guidance](../docs/CLI.md#recovery-guidance)). The menu
bar tooltip adds the same short line; the menu bar icon is unchanged. The app
itself does not read, move or delete the file. Its quota watch asks the CLI to
move a file that is no longer in use
([Watch plaintext moves](../docs/CLI.md#watch-plaintext-moves)). Each listing or snapshot replaces the
paths, and a report without the field shows no warning. A string list that is not
distinct absolute paths of `.credentials.json` is dropped the same way; the rest
of the listing or snapshot is still used. A session without Keychain access gets
no warning, because the app itself runs in the macOS login session.

When the latest account listing reports
[`claude_login_mismatch`](../docs/CLI.md#claude-login-of-another-account), the
row of its `account` (kae's current Claude account) shows a warning badge:
"Signed in as side" (「side でログイン中」) when `signed_in_as` names a registered
account, otherwise "Signed in as another account" (「別のアカウントでログイン中」).
The row's details repeat it with **Re-login as main** (「main で再ログイン」), which
copies the finding's `relogin_command`. The menu bar tooltip adds one line for
it. The finding is used only when `tool` is `claude`, `account` and
`signed_in_as` are names that can be switch targets and differ, and the row
exists; the copy action appears only when `relogin_command` is exactly
`kae relogin claude` followed by `account`. The tray menu shows the same line. The app shows no email address or
provider ID, and changes nothing back. Each listing replaces the finding, and a
listing without the field clears it; a watch snapshot keeps the last one. The
band above the list also gets a warning line, "claude / main: Signed in as side"
(「claude / main: side でログイン中」), while that row is listed; its tooltip and
accessibility description are the menu bar line with the re-login command. The
row keeps its badge.

When a watch snapshot reports a `claude_plaintext_moves` entry with outcome
`moved`, show one information line in that band: "Moved a plaintext
Claude login into kae's preservation." (「平文の Claude のログインを kae の保全記録へ移しました。」).
Its tooltip and accessibility description name each moved path with the
`kae preservation restore <id>` command that puts it back. A Dismiss button
(「閉じる」) clears the notice; otherwise it stays until the app quits, and a
later move adds its path to the same notice. The other outcomes add no notice. A
file that stays at its path is still listed in `claude_plaintext_fallback`; a
`leftover_kept` renamed file is not, and the next kae launch of Claude warns
about it. A
`moved` entry needs a distinct absolute `.credentials.json` path and a
lowercase hexadecimal preservation ID; an entry that fails, or a field that does
not decode as a list of such objects, is dropped and the rest of the snapshot is
still used.

Keep the sequential re-login demo in disconnected Account management, entered
by its action below the account table.
Its fictional selection, simulated confirmation and results stay in memory
and use no CLI runner. Real batch execution is tracked in
[the authentication maintenance roadmap](../docs/ROADMAP.md#authentication-maintenance).

Account owns credential evidence and switch status. A fixed-width, frameless
key action opens the guide from each connected Claude and Codex account row.
Use the warning foreground for an expiring saved credential whose CLI
decision names that store. The warning follows `relogin_warning_store` and its
matching login evidence. When browser
sign-in is available, use it for a stale credential or a rejected usage request.
Other rows use the neutral style. Keep the summary key beside Refresh, with counts in its
tooltip and accessible name. The guide starts with a button to review where the
login will be saved. The resulting plan offers update or browser continuation
for that destination. Guide instructions distinguish shared and bound stores.
Show the available saved-credential expiry estimate beside the scope it describes.
For shared credentials, surface the checked login state or the recorded update
time that the CLI supplies. Flag a missing expiry estimate in the key's
help and in account details. Keep the recorded shared update time and saved
expiry estimate independent.
Keep browser progress and Cancel visible
in management regardless of its current section, and keep the confirmed result
tied to the account. During refresh, keep the guide on that account and show
the new verdict. Offer terminal recovery in a collapsed section of the guide.
For Claude, terminal recovery shows the account's `relogin_command` as one line
with its own copy action, under the same exact-match rule, plus the command for
a directory bound to an older per-account store. Codex keeps its active,
inactive and bound commands. The commands that verify the account and store
first sit on the same surface as the recovery commands.
Show the guide deadline while the saved credential is expiring. Back restores
the originating shortcut or its account row if the shortcut is unavailable. The
Account section returns to its table, and a retained switch
result stays reachable.
Account owns each account's recorded global selection. Existing sessions owns
the session controls. Project owns the
shared bound-directory inventory, project selector and refresh control. Settings owns
appearance, collection and source controls, along with the kae locations and
the tool locations. Keep
collection progress and warnings in the management header. During switch Apply,
a blocked Quit opens Account and prioritizes operation feedback.

The bound directories of the inventory are always listed, as one table in a
panel headed 「作業先の固定（N 件）」 (Project bindings, with the count), the
same panel as the Account page's account states. An inventory with no binding
keeps the same panel and heading and says inside it that the reading has no
entries. The columns are Project, Account, Mode and Store, plus an Actions
column when a row has an action. The project path leads its row on a line of
its own at the full width of the table, so a path does not wrap inside a
column; account, mode, store and the action share the line below it, and the
column titles are laid out the same way. A connected row's action shows
「選択」 (Select); its accessible name stays 「この作業先を選択」 (Choose this
project) with the full directory path. The selected directory's row, outlined,
has none because its panel above the table holds its actions. When two records
name one directory, only the first row's action takes keyboard focus by name.
The store paths are a column, never hidden: each shows its tool and path
under the note that a recorded store's existence is not inspected. A connected binding with no recorded store shows 「保存先の記録なし」
(No recorded store) in the muted tone, since the CLI simply has none to report.
The synthetic demo uses the same table without actions, and its absent store is
a state word 「保存先なし」 (No store) in the warning tier, with the path it would
use below it; the note that the paths are synthetic and not inspected stays under
the table. When the content width is under 560 or the text is enlarged, each
binding stacks as a card with the same labelled lines and action, keyed like the
table's cells so focus survives the change. Opening Project from the switch
result focuses the first row's action when inventory is loaded and no valid
directory is selected.
In Project, a selected path with an exact record keeps a compact binding panel
above the table, headed by the binding's name. If an available or partial inventory
has no exact match, identify the absence in that reading. Show the binding
mode in the current UI language. Include the full directory path in each
selection action's accessible name.

「フォルダを選ぶ」 (Choose folder) beside the project field opens the system's
folder dialog on the Management window, starting at the selected directory. The
field keeps taking a typed path. A chosen folder becomes the selected directory
as a row's Select does: a read for another directory is canceled, and focus goes
to the project field. Choosing the selected directory again rereads it. Closing
the dialog without a choice changes nothing and returns focus to the action. A
dialog that cannot open and a path the field would refuse are reported under the
field, and the selection stays. A choice that arrives after the Management window
closed or left Project for another page is dropped. The selected directory is
checked off the main thread for up to a second first; one that does not answer as
a folder is not used as the start.

When the selected directory has no exact record, the read also asks the CLI which
user level Claude and Codex each use there
([places](../docs/CLI.md#kae-ls---json)), one line per tool: the binding of a
folder above, with its name and account, or the global selection. An isolated
global selection is named with its account, unless the account list contradicts it
or waits for confirmation. A shared one is never named: the places report no
account for it, the account list can be older than they are, and a list read for
this line would read every saved login from the Keychain, where `security` can
raise a dialog. The folder is named only when one recorded store is the one the
CLI reports; 「main-app へ移る」 (Go to main-app) selects it, and until then the
chosen folder stays selected. A tool whose report failed or came with a warning is
unconfirmed, never called unbound. The lines speak of a newly started tool and say
nothing about running sessions. When the CLI resolves the directory to a recorded
binding and the file system confirms that both paths are one folder (`/tmp` and
`/private/tmp`, a symlink), the record is used: the field changes to the recorded
path, a line names the chosen one, and reads and rebinds run in the recorded path.
A directory that is missing, is not a folder or cannot be opened is named as such;
the bindings table stays.

A folder with no binding of its own can be bound from this page, as
[approved](../docs/ROADMAP.md#approval--create-a-binding-from-desktop-2026-12-18).
Below the per-tool lines, 「このフォルダを固定する」 (Bind this folder) opens a form with one
profile, chosen from the list the Profiles page reads (read again when the form opens),
and the mode, 「共有」 (Shared) or 「独立」 (Isolated), with Shared selected each time; the
tree mode is not offered. 「確認する」 (Check) runs
[`kae pin --dry-run --json -s|-i <profile>`](../docs/CLI.md#kae-pin---dry-run---json--s-i-profile)
in the folder. The confirmation shows the folder's absolute path, the profile and mode;
the binding above; per tool whether the new binding replaces that tool's binding above
(from which account to which), leaves it on the binding above, does not bind it in this
mode, or replaces the global selection, which it names; the companion variables the
binding above keeps setting; every path the apply writes, a path inside the folder shown relative to the folder; where Git records the exclusion; that open
sessions keep their environment; and that mise may ask for `mise trust` in the folder.
It leads with these points; as decided on 2026-12-18, the list of paths the apply writes sits under
「詳細: kae が書くもの（N 件）」 (Details: what kae writes (N)), closed at first. Its summary line does
not repeat the folder path the form shows above it, so a folder chosen under another spelling
gets a line naming the path kae records it at. A path under the home, among the paths kae
writes, the Git exclusion file and the paths in that line, is shown as `~/…` (`~\…` on Windows)
while the tooltip and the accessible name keep the absolute path.
Changing the folder, the profile or the mode, rereading the bindings or the profiles, and
an automatic reading whose bindings differ discard the plan. 「固定する」 (Bind) runs
`kae pin --json --expect-plan <digest> -s|-i <profile>` in the folder with the plan's
digest, under the operation guard and collection pause of a rebind. A refusal returns
to the form with its reason and asks for a new check; `not_bound` says the folder was not
bound and that a new check comes first; `indeterminate` says the result is unknown. After
the apply the page reads the bindings again and says 「固定済み」 (Bound) only once that
reading lists the folder with the profile and mode; a reading without it says so. A CLI
whose preview answers with a usage error (`64`) is named as needing an update. Desktop
writes no configuration or binding file itself.

For the selected directory, a bound account present in the loaded account list
opens Account for the exact tool and account. Back returns to Project and
restores focus to the original account when that binding is still available.
An applied shared switch's short overview result shows the account and that
it switched; it omits session adoption. The operation detail shows the reported
session adoption alongside the applied default credential: unverified, pending
or unknown. When an open-session check has no observation (unverified or
unknown), that line also asks to check the account each open session uses
instead of repeating the session check. A pending line keeps the separate
session check, since that route observes the sessions. Below it, the detail lists one row per conversation with its adoption
state (waiting for the next request, handled with the new login, still on the
previous login with the restart or resume action, or unknown with its reason).
Claude rows come from the offline `kae sessions claude --json` when the detail
opens and on manual refresh. Codex rows come only from the manual existing
session refresh, which connects. Native displays the CLI states and adds no
attribution of its own. See
[Session adoption after a switch](../docs/CLI.md#session-adoption-after-a-switch).
The overview's switch result links to Project. With a valid selected path, show
any exact record for that path from the available binding inventory. Without a
selected path, open the inventory disclosure. The route retains the manual
read action and returns to its originating overview control. An exact record
does not establish the account of a running session.
Keep availability visible. Choosing a directory collapses the group and returns
focus to the project field while automatic reading begins.
Keep instructions next to the project field as hover and keyboard-focus help.
Opening Project or Settings obtains shared inventories. Tool places require an
absolute project path; Settings reads them with the inventories when one is
selected, and Project and Settings share a pending read for the same scope.
Opening Existing sessions reads nothing. Choosing a bound path or committing an entered one starts
the scoped read. Keep the original scope and timestamps on retained results.
Cancel stale reads when their scope changes or the window is hidden. Show session
connection notices alongside the explicit session action.
In Project, the exact binding and the loaded accounts enable a tool and account
choice for a single-tool rebind. Choosing an account is navigation. An explicit
Preview project rebind action reads the plan in that project directory. Show the
current and proposed account, binding mode, profiles, resulting bindings and
companion variable names. Keep keyboard focus at Preview while the read is
pending and when the plan arrives. Announce each visible completed preview once,
including the account change on success or the preview error on failure.
The close action and Escape cancel or dismiss that preview and return focus to
Preview. The close action's accessibility help names that destination. Both
actions keep the selected target and project.
Discard pending and displayed previews when the scope, binding inventory or
recorded global selection of an unbound tool changes, and when leaving, hiding,
minimizing or closing management. If an overview update discards a plan while
Apply or Close has keyboard focus, move focus to the current project's read control.
Use the project field while that control is unavailable.
Show Apply on a matching preview with a review digest. Its tooltip and
accessibility description identify the reviewed directory, account change
and binding mode. Run the guarded CLI in the reviewed directory after pausing
collection and consuming the preview.
Cancel stale readers before writing. Hiding or navigating leaves the operation
running, and ordinary Quit opens its Project status until it finishes. Resume
collection according to its existing preference. Show the verified target on
success and keep stderr as a warning indicator. Clear the old binding inventory
on Apply. For a refusal or an unknown result, prompt the user to read the exact
project before constructing another plan. When a busy lock (`lock_busy`) refuses a re-bind or a
first binding that includes claude, name both possible holders: another kae on the folder or the
account, and a `kae run` conversation of the account. Without claude, name another kae on the
folder alone.
Expose the operation result and its visible target together in one screen-reader
status region. Update the region in place for that project.
An explicit reread after a confirmed Apply compares the selected project's
account and binding mode with the applied target. After an unknown result,
compare with the original requested target and retain the operation's
unconfirmed status in the message. Announce each comparison in the same
region. Keep the receipt when the read fails, the project row is
ambiguous or a partial inventory has no exact project row.
Keyboard Apply hands focus to that project's read control. Once the control is
available again, a fresh key press can reload the project. If the user moves
focus during Apply, the new position stays in place.
Existing sessions keeps the tool choice and that tool's session list; the page
is headed Sessions, since its panel is headed Existing sessions. Settings keeps
directory availability visible in the tool directories panel, below the same
tool choice. Both pages put that choice on its own surface above their panels.
That choice is Claude or Codex and independent of the
selected account: an entry from Overview fills in an unset choice with the
Overview's Claude or Codex filter, Claude when a Claude observation is supplied,
Codex with a connected CLI, otherwise Claude. The Sessions entry also takes
the Overview's Claude or Codex filter when one is set. Choosing the tool closes
that tool's session work and leaves the account's switch in place. Settings'
groups are panels with a heading each, as on the other pages. In an account's
details, Global selection and projects explains how
project bindings and running sessions relate to the global selection. The
refresh action of the tool directories sits at the end of their heading line.
Locations and reading time opens the full paths,
original scope and timestamp. A location shows its source, mode, account and
applicability on a line of their own only when the CLI reports one of them. If
selection changes, keep the warning, original scope and time visible with the
results. The demo heads its tool directories the same way and shows the
fictional Claude paths under that heading.

## Japanese text

Every Japanese string of the app follows [L10N-JA](../docs/L10N-JA.md): the
`ja` column of the message catalog (`internal/overview/i18n.go`), the Japanese
argument of `text(en, ja)`, and any literal that holds kana or ideographs. That
includes 使える文字 (no East Asian Ambiguous character such as U+00B7, the
ellipsis, an arrow or the multiplication sign) and the space between half-width
letters or digits and full-width text. Desktop has no exception to those rules:
the `usagelimit` separator exception does not apply, because the app does not
use that helper. English text is unchanged.

- Items that code joins into one description, tooltip or accessible name use
  `separator` (` · ` in English, `、` in Japanese). A slash would collide with
  the `/` of `claude / main`. A sentence that ends with 。 takes no separator
  after it. A part that can be a sentence is joined with `joinParts`, never with
  `+ separator +` (`Join(…, separator)` included).
- Every slash that code uses to join items (a row label and its result, the
  caption and its counts, the switch summary, the usage source line) is
  `itemSlash` (` / ` in English, `、` in Japanese; `joinSlashed` when a part can be
  a sentence). The switch scope is one item and joins its words with ・
  (グローバル・共有モード). The slash that stays names a hierarchy or a field
  list, not joined items: `claude / main`, a session and its topic, a
  session and its subagents (either order), a location and its session id, a
  group and its kind, a scope and its project, a mode and its profile, the
  session reference fields.
- Nouns listed inside one item use `listSeparator` (` · ` in English, `・` in
  Japanese), as in 入力要求・実行失敗. Code does not write the middle dot as a
  literal, and a catalog string joins its items with 、.
- The one slash that stays in a catalog string is the field list of the session
  reference (取得元 / エージェント / 種別 / ID), which names fields rather than
  joining items. A string that mixes 、 with a colon is a sentence.
- A range of two instants uses `rangeSeparator` (` – ` and ` から `).
- A progress text ends with `…` in English only; Japanese has none.
- A missing value shows `—` in English and `-` in Japanese (`missingValue`),
  and so does the name of a window with neither an id nor a duration. A
  previous-period value is `Prev.52%` and `前回 52%` (`previousValue`).
- A reset countdown in Japanese separates number and unit: `2 時間 12 分`.
- The divider between an account and its mode in the fixture bindings is not
  drawn in Japanese.

`TestDesktopJapaneseHasNoAmbiguousCharacters` reads the Desktop source by syntax
and fails on an Ambiguous character in any string or rune literal outside an
English position. It does not see Japanese text that code builds from
non-literal parts.

## Collection and forecasts

The collection policy is recorded in [Approval — native forecast collection policy (2026-11-17)](../docs/ROADMAP.md#approval--native-forecast-collection-policy-2026-11-17).
By default the app owns one `kae quota watch --include-local-usage --json --refresh-stdin` child and consumes its versioned
snapshot stream. The CLI owns cadence, cache/backoff, request-scope continuity,
bounded local history and estimation under [kae quota Semantics](../docs/CLI.md#kae-quota-semantics).
Under [CLI-owned quota freshness and reconciliation](../docs/ROADMAP.md#approval--cli-owned-quota-freshness-and-reconciliation-2026-12-10),
the CLI also owns reading freshness: the app requests
[freshness deadlines](../docs/CLI.md#quota-freshness-deadlines) from its
listing and watch children, compares the current time with them and treats a
missing deadline as stale. It derives no threshold or evidence time for a
reading's freshness itself. The app's own state still holds readings: a switch
or account confirmation in progress, a starting, stopped or failed collection
and a replacement read. The evidence ages the app still computes are listed as
[remaining CLI-owned reconciliation](../docs/ROADMAP.md#cli-owned-quota-reconciliation).
When a listing is already acquiring quota for the same provider, the watch
keeps available readings while the other provider can refresh.
While a refresh-capable watch is collecting, it is the only reconciler of
quota. A cached-only listing that arrives then supplies the inventory, the
selection, the saved authentication and its freshness, and does not replace
quota. A row whose registration, selection, credential, re-login deadline and
shared-config login still match the watch row keeps the watch's quota: usage,
forecasts, history, previous periods, state, request authentication,
unavailable reason, live-file status, snapshot time and the shared Claude
reading. A changed row shows the listing's reading held, with the short status
"Checking quota after the account change" (「アカウント変更後の利用枠を確認中」),
and the app asks the watch for a stdin refresh. The menu bar shows the held
reading as a previous reading, not as current usage. The next watch snapshot
replaces the hold. Before the first watch snapshot, after the watch stops and
without a refresh-capable watch, the listing's quota is shown as reported: the
app switches sources and compares no evidence.
The CLI can read through the verified account's selected managed Claude login
on macOS when the saved credential cannot supply a request. The official
client can renew that login. Other sources and the remaining acquisition
work are described in the [roadmap](../docs/ROADMAP.md#required--automatic-quota-credential-acquisition).
The [account workflow target](../docs/PRODUCT.md#target-account-workflow)
defines the intended CLI and desktop behavior across acquisition and account actions.
The desktop does not load history or call
providers directly. Cache replay and a file timestamp change alone are not new
response evidence. Client-response provenance does not prove a new internal
provider measurement or a running session's authentication.
When an account has `request_authentication: "rejected"`, show a compact
rejection indicator beside its independent saved-credential freshness status.
In expanded details, place the rejection with the authentication evidence.
Its help and accessibility description give the quota snapshot time. Mark
the source of a file-login response as a quota read using the verified Codex
file login. An unverified eligible Codex file login has its own reason in the
quota details. In the default Overview, the watch's stdin refresh projection
carries the reason and the original scheduled snapshot time while the
snapshot is recent and the registered account and saved authentication state
still match.
For `unavailable_reason: "saved_access_token_expired"`, show the
reason in the compact update tooltip, accessibility description and expanded
reading details when a standard window is missing or stale. Keep the window
values and their evidence visible under the usual rules. The reason describes
the saved access token used for quota eligibility. The re-login badge and
actions still use their own authentication evidence.
Use the same update and detail locations for
`unavailable_reason: "saved_credential_unreadable"`. The watch's request-free
refresh projection carries this quota diagnosis and the scheduled snapshot
time while the registration, selection, and reading still match.
For `unavailable_reason: "claude_store_credential_fallback"`, show the
temporary credential finding in the same compact warning and reading detail.
Keep prior readings and login actions based on their own evidence. Only
completed provider watches carry this finding.
For `unavailable_reason: "claude_store_revision_changed"`, show an
information indicator in the same locations. The original observation
and history remain available. Live estimates still expire under the usual
forecast freshness rules.
For `unavailable_reason: "claude_store_worker_wait_ended"`, show the refresh
indicator with the short reason in the same locations, and add in the reading
details that the read may finish separately without its result being used.
Mention the previous quota only while a reading is shown. It claims no running
worker or renewal.
For the other `unavailable` reasons of the watch stream, show the short reason
in the same update and detail locations. `claude_store_read_busy`,
`claude_store_login_busy` and `claude_store_deferred` use the refresh
indicator because a later tick can proceed on its own; the others use the
information indicator.
The fields and collection side effects are defined by
[the watch stream contract](../docs/CLI.md#watch-stream).

An explicit `--quota-local-only` launch option requires `--kae-binary` and
selects the fixed `kae quota watch --local-only --json --refresh-stdin` child.
It accepts only complete snapshots with local or cached usage and without
forecasts or authentication fields. After the first snapshot, foreground and
manual overview refreshes ask the owned child for a new snapshot so the same
process resolves file attribution. While the stream is starting, stopped or
unavailable, the app can read the cached-only listing,
which can report saved-credential freshness from that read. The quota
paths read local records without provider requests or writes to the cache or
history. The outlook shows eligible recorded resets. History deletion is
available in the default mode.
An unsupported local stream leaves the saved overview reads available.

An explicit `--quota-codex-live-file` launch with `--kae-binary` passes the
CLI trial flag to the owned overview watch. Use the same baseline, complete
snapshot and stdin protocol. The CLI can retain a numeric file-login forecast
on manual or foreground refresh after revalidating the same verified login.
The estimate keeps its original timestamps. A usage error before the
first output leaves collection unavailable and the saved overview available.
Settings also offers the same trial above Start or Resume in the automatic
collection controls. Its checkbox is editable after collection stops, and its
help explains the scope and how to change it while collecting. When selected,
show whether the inventory records an isolated Codex account. The status
describes the recorded selection. Login verification still belongs to the
collector. The choice belongs to this app launch. Picking it changes the next
watch's startup options without starting a watch or writing preferences.
Capture the selected command once per watch start.
Local-only collection has no trial control.

Settings shows a shared Codex trial when the inventory confirms one
active shared account. The checkbox names that account. Choosing it while
collection is stopped fixes the name for this launch and selects the owned
watch's `--codex-shared-file ACCOUNT` option. Require `--full-inventory` with
the local projection so an older CLI rejects the command before replacing
the overview with a one-account snapshot. If the recorded selection changes, keep
the original choice visible with a status and leave provider acquisition
paused for that choice. Stdin refresh displays the local/cache projection
until the next eligible scheduled response. With the watch's
`refresh_projection` marker, a local projection for the selected shared
account shows the wait for the next scheduled quota reading. Scheduled
collection diagnostics stay attached to scheduled snapshots. A CLI that
rejects the option leaves the cached overview available.

The default startup receives the CLI's saved-reading baseline, then complete scheduled snapshots.
Local-only startup receives the complete local/cache projection. If the normal
startup window is still shown and its first watch result has not arrived after
a short grace period, it tries the cached-only listing once. The watch stays
active and its next accepted result takes precedence. An unopened tray has no
startup fallback timer. Once a
refresh-capable watch is collecting, opening Overview, restoring it after an
application hide, and manual refresh ask the same child to project the saved
view and acquire eligible gaps through its configured routes. On reopen, the
app keeps the prior reading and revalidates a reviewed switch preview against
the new selection. It checks freshness and missing windows on ordinary focus or
when someone opens account details or Outlook. Standard refreshes can use the
verified selected or dedicated Codex file route when a saved access token has expired.
A retained sample uses its original response and snapshot time for forecast
eligibility. Claude provider replays show their verified original receipt time
in account details. When the owned watch ends without the app stopping it,
including a failed lock, an unreadable line or a failed start, collection
becomes unavailable and keeps the displayed overview. The app starts the watch
again after 5 s, 30 s, 2 min and then every 10 min; a watch that reported for
5 minutes resets the delays. It does not start it again by itself after a
`usage`, `invalid_config` or `unsupported` exit
([Exit Codes](../docs/CLI.md#exit-codes)), which another run cannot clear. A
watch the app stops, for quit, the stop setting, clearing, the demo or an
account change, is not started again by this rule. While the watch is stopped,
the account list's attention band gives the reason, says whether the app
restarts it by itself and offers **Restart now**; the line leaves while a new
watch starts. The menu bar adds a line from the fourth stop without 5 minutes
of reporting in between, until a watch reports. With no refresh-capable
watch ready, foreground reads including manual refresh use
`kae ls account --cached-only --json`.
The foreground fallback is a bounded and coalesced local projection. Focus
and detail navigation use the foreground throttle.
The child retains the existing per-account cooldown. For an unavailable provider
read, identify a usable local or saved record by source and show a missing-record
status when neither exists. Check actual readings, original times
and reset boundaries rather than the enclosing snapshot's age alone. For
Codex local readings, foreground revalidation considers both the file update
time and the verified recording time. A newer watch result invalidates an
older foreground request. Explicit demo selection
stays demo. Stop still prevents resident watch/history writes; foreground reads
may show saved data without changing that preference. Management uses separate
local metadata reads. Session connections, transcript reads and the Claude
default-login quota check require their own actions.

Codex account details use account-attributed overview readings. The standalone
[`kae quota codex`](../docs/CLI.md#kae-quota-semantics) command uses the Codex
home selected by its calling environment and can renew that home's login.

Expose one explicit `kae quota claude --json` action in the Claude heading
in the connected overview. Label the result as the default Claude Code
login. Keep its receipt and windows separate from registered account meters,
status-line observations and forecasts. If a window has a percentage and an
unknown reset, show its percentage with the reset marked unknown. Offer the
action when the selected Claude account's readings need refreshing or the selection
is unknown. Preserve a
check already in progress and its successful receipt until dismissal. Disclose
possible Claude Code login renewal in its help. Cancel and discard the result
on hide, close, entering account detail,
or leaving the supported overview filters. Keep it unavailable in local-only
launches.

Show supported per-account provider outcomes alongside retained readings in the
default mode. A credential change is stated without claiming that the
forecast restarted; a response extending a series carried across a proven
Claude re-login arrives as `sampled`. Distinguish a replay from a new response
and keep request authentication rejection as the primary status when both are
reported. The collapsed rejection shows the retained reading’s source and makes its timestamp
available in the tooltip and accessibility description.
Keep the credential-change label compact in the overview. Reading times
remain in account details.
The native CLI children opt in to optional Codex quota recording
times. Account details show a supplied recording time and make the original
file update time available in the tooltip and accessibility description. Use
the recording time for the display's stale state. An older dated rollout can
give way to a current provider reading from the same account capture, as
described under [Subscription windows in listings](../docs/CLI.md#subscription-windows-in-listings).
Without recording time, show the file update time and the unknown reading time
in details.
Keep overview
refresh and failure separate from per-account watch outcomes. Cache replay does
not supply a numeric forecast.
In the Codex file trial, show the scheduled observation's local eligibility
reason when the CLI supplies it. Mark new accepted responses that use the
current file login in the collapsed account row or at the reading source in
the detail. Retain visible reading times and forecast states separately. Cache
replay carries no success label.

An elapsed reset removes a value from current-capacity/ETA calculation, not from
historical presentation. Render the accepted row's past window neutrally as a
previous period with its original observation and reset time. After a Claude
weekly reset, label the next scheduled date approximate and derive it by adding
one week to the recorded date. Drop the estimate when that date arrives. Claude's
five-hour window starts on use, so the next reset requires a new measurement.
For a stale reading whose recorded reset is still in the future, show the recorded
date, weekday and time. A reset affects the matching period independently. A
different period follows its own deadline and the evidence for its observation.
Account-owned Claude statusline windows carry recorded resets through the first
overview load. A disputed period keeps the current meter unknown. Show an
available pre-conflict callback with its original receipt time in details and
tooltips. An unconfirmed early reset (`early_reset_unconfirmed`) keeps the
stale provider reading in the period's place, labelled stale, with a countdown
to its own reset. Below the empty track, the row always shows the unconfirmed
value as a possible reset in a small muted line.
Details, tooltips and the menu bar add the stale reading's observation and
reset times and the unconfirmed value's record time
([PRODUCT.md](../docs/PRODUCT.md#early-provider-resets)). Codex meters use the
periods present in the reading.
For a missing Claude window, use the CLI's selection from the registration's
stored evidence. A newer stored measurement with an unknown reset rules out
older reset evidence for that window. Keep a callback already accepted for the
same registration when the CLI no longer has it and no newer evidence supersedes it.
A period with `"supersedes": "cache_replay"` takes the place of the replayed
window when the registration, window and exact open reset match and its
observation is newer than the replay's validated Claude provider receipt. A
replay without that receipt stays current. Show it with the previous treatment and its
original time in the row, detail and menu bar. Saved history and readings or
callbacks held from earlier reports replace neither a replay nor that entry. An
unknown qualifier, a malformed entry or a failed match leaves the replay current
and keeps the other periods. Check each entry alone. A malformed, invalid or
repeated entry, including a `supersedes` that is null, empty or not a string and a member
name that is unknown, differently cased or repeated,
drops only its own window, together with any other entry for that window. An
entry needs a numeric `used_percent`; a measured 0 is valid. An entry without
`supersedes` is a plain period.
Use the original reset date, a clock with the saved measurement while that date
is in the future, and the reset mark and empty track after it passes. Keep
remembered evidence out of current capacity, refresh eligibility and forecasts.
The account detail identifies its original time.
Foreground refresh continues to revalidate elapsed resets. An estimate can
return when the watch publishes a new eligible sample. If a later projection loses those readings,
retain at most one independent, collapsed previous-overview snapshot containing
only original tool/name, usage source, windows and their evidence times. A
retained Codex recording time stays distinct from the file update time. Never join
it into current account rows or carry auth, active selection or forecasts into
it. Inventory changes, credential-change evidence, switch, demo and clear discard
that snapshot. A response extending a series carried across a proven Claude
re-login arrives as `sampled` and is not itself credential-change evidence; a
`credential_changed` row reported before it, such as a cooldown at the
re-login, still discards the snapshot. Its collapsed form uses one compact
disclosure row.

In the default mode, the UI uses the CLI estimator and its unavailable states.
The header ages a numeric `seconds_to_limit` from the
account's `usage.observation.at` client-response time, including time spent
collecting later accounts before the snapshot. It does so only while collecting,
with recent `remote_response` / `client_response` evidence, a matching future
reset and a positive ETA before that reset. Missing or future timing, a response
after its snapshot, cache replay, observations/snapshots at least fifteen minutes
old, an elapsed ETA or unavailable reset continuity hide the numeric label.
The visible overview schedules a redraw for the earliest reset, reading expiry,
estimate arrival or estimate freshness deadline before the regular minute
redraw. Reading expiry uses the original Codex record time when supplied and
the observation time otherwise.
This redraw uses the same carried evidence and does not request a new reading.
The overview shows a compact forecast label when the period has a fresh
response and a matching reset time. The period tooltip and account's accessible
description use the same validated approximate outlook or observed flat trend
as the detail when available. In the detail, an App Server reading received
without a forecast says the outlook for that reading is unavailable.
The outlook also lists the CLI's rough estimate for an uneven pace (an
`unstable` forecast with `rough.limit_at` before its reset) under the same
fresh-response and matching-reset checks. The row and the next-estimate action
label it rough with the existing rough wording and basis, and the row opens
its account detail like other estimates.
If the filtered outlook has no events, report unverified reset continuity
first, then an elapsed estimate from a fresh response, then warmup. Otherwise
show a common reason when the current windows all report flat usage, unstable
pace, a reset before the limit or an unknown reset time.
A period at 0% without a reset has not started. Show its warmup or flat label
and accept launch advice that counts it as fully remaining.
At normal text size the account heading spans both period columns. The 5h
reading uses the left column and the 7d reading uses the right, including
when only one survives. Larger text stacks the available periods.
Account details lead with remaining capacity for a current window and keep
the recorded reset separate from the predicted time to the limit. Old
readings retain their original usage percentage. The normal watch requests
an optional series of observed usage from the CLI. The outlook places a small
sparkline beside the percentage for estimates. Account details give the chart
more room and show it even when usage is flat. Trend tooltips report usage
consumed, while the detail heading reports capacity left. The plot uses the
actual response times and a shared 0–100% scale. It ends at the latest verified observation. The existing
row or period heading provides the span and endpoint percentages in its
tooltip and accessibility description. Account details use a shorter plot at
narrow widths or enlarged text sizes. Reached periods keep their reset
presentation.

When the live trend is unavailable, account details show the latest saved
segment for each window with its recorded time. A single reading has a dot and
a short status. Any historical estimate uses the observation as its time origin
and appears separately from current forecasts. When the reset-period chart below
shows the same window, the chart already plots those readings: omit the saved
segment and put its historical estimate on one line under that chart, only when
the saved segment ends in the chart's reset period. The estimate's tooltip
gives its recording time. The period then has no Forecast line, so it shows a
single estimate statement; the reason stays in the heading's accessible
description and the forecast conditions disclosure. A rejected authentication
or a reason from a failed, refreshing, waiting or inactive reading is not
folded and keeps its warning word on the card. When there are no live events,
Outlook shows saved segments
under their own heading. When every period of an account shares the same
recording minute, its saved card shows that time once beside the account name;
otherwise each period keeps its own. The card's accessibility description keeps
each period's time. Each account's saved card opens that account's details and returns to Outlook like a limit event.
This display is available during startup and in local-only
mode. A gap, reset discontinuity or consumption decrease separates segments.

Account details add a reset-period chart for a current 5h or 7d window. The
app runs `kae quota history --account <tool>/<account> --json` when the detail
opens, including through accessibility while the window is covered. The open
detail refreshes after a new reading while visible. A result attaches only to the same
account, capture generation, window and reset, within Claude's one-second
tolerance, or one and a half seconds when the account shows a local (statusline)
reading, whose whole-second resets are compared with the provider's. The
horizontal domain is the whole period, from reset minus its length to the reset; a 7d chart also offers the last 24 hours up to now or the
reset, clipped to the period. Compact Full period/Last 24h and Cumulative/Pace segmented controls
above the charts keep their choice while the app runs; the range control
appears only with a 7d chart. Cumulative plots each observation on a fixed
0–100% scale with the dotted even-use guide, so headroom stays readable. Pace
plots each adjacent pair's increase divided by its elapsed time, in percentage
points per hour, as a step across that interval. Its scale rounds the highest
current or previous pace up to 1, 2 or 5 times a power of ten. The current
period is solid; the previous period is dashed and placed at the same elapsed
time with the same verified source. A short legend beside the readout under
the chart names its dates, omitting the end date when it matches the start; its
tooltip and the chart's accessible label give the full sentence. Without
previous evidence neither the legend nor the dashed series appears. The caption
above the chart names only the window; the reading count stays in the chart's
accessible label and tooltip.
Lines stay within the CLI's segments. In Cumulative a single-point segment is a dot, and a
ring marks where a gap, decrease or source change restarts the line, because a
long range can draw the break less than a pixel wide. Pace omits the
disconnected interval. Vertical ticks mark each elapsed day, or every six hours
in the 24-hour view. Axis labels give the unit, the view start and the reset.
The chart is focusable: Left, Right, Home and End, or pointing, select a current
reading. The readout under the chart and the chart's accessible value give its
time and percentage with up to two decimal places, or in Pace the interval's rate; the newest reading
is the default. The chart's accessible label and tooltip give the shown range,
its reading count and first and last usage, the whole period's breaks, omitted earlier readings, the
previous period and the highest pace. "If the previous period repeats" (「前回と
同じ使い方なら」) states the CLI's crossing interval, or the projected usage where
the previous readings end; it is text only, changes no estimate or pick, and
disappears once its starting reading is fifteen minutes old. It stays visible
in a short form, such as "Previous pace: limit 20:30–20:40" (「前回ペース:
20:30〜20:40 に上限」), that omits the date on the current local day and
the end's date when it falls on the start's day; its tooltip and accessibility
description give the full sentence. It follows its period's line in the
Forecast section. The chart has no live-trend point limit and appears only in account details, so
overview rows keep their height.

The detail identifies a missing 5h or 7d window when a fresh Codex reading includes
the other standard window and still has a current period to display. Check the
window IDs supplied by the CLI before filtering expired periods in the view.
The notice describes the displayed reading, including a retained projection.
The Reading and authentication section shows the recorded client response time
or states that it is unknown. An unknown time is also the collapsed forecast
trigger's tooltip and accessibility description, so it is reachable without
expanding. The disclosure itself is described in
[Account detail sections](#account-detail-sections).
Group usage and reset by window in account details, with estimates or provider
outcomes in the default mode. In the standard order, rows follow the status
tiers in [Account detail sections](#account-detail-sections). A shared reading keeps one original
observation time. In local-only mode, the settings help explains the source
of the historical outlook.
After a restart, the CLI may reuse a recent history chain only after a successful
provider response confirms the captured account generation and exact quota reset.
Long gaps, account recapture and reset rotation require fresh warmup.
Native account details can show the CLI's rough estimate for insufficient
history or uneven pace. The estimate ages from the last response and ends at
expiration or reset. The compact estimate rounds the
displayed duration without moving it past the reset. Its tooltip gives the
observed span and usage change. The overview and outlook use the primary CLI
forecast for prioritizing windows.

Settings shows status, cadence and the stop and resume actions in both modes.
Stop requests termination and waits for the owned child. In the default mode,
collection details include retention and the stop-and-delete action. The same
disclosure explains the conditional pace in the default mode and estimate
availability in local-only mode. Opening the delete confirmation leaves collection
and history intact until the explicit delete choice. Cancel is the default.
Delete serializes child exit confirmation before the
fixed `kae quota clear --yes --json` and leaves collection stopped; failure stays
visible. The saved boolean is separate from CLI history. A preference load
failure leaves collection stopped; a save failure warns that persistence is
uncertain. Switching to the synthetic demo pauses collection without changing
that saved choice and rejects queued old-watch results. An unsupported CLI or
invalid stream marks collection unavailable. Manual reads remain available with
a CLI that supports the selected listing mode, and
retained watch data is stale and carries no numeric ETA.

Desktop acceptance must exercise the built app with an inert CLI fixture:
startup without a panel, hide/reopen, stop/resume across restart, delayed stop
before clear, clear failure, unsupported watch with manual reads, and Quit while
results are pending. In-memory views and synthetic renders cannot establish
those native lifecycle behaviors or live-provider forecast accuracy.

### Account detail sections

Account details stack an optional attention band, the period cards and three
headed sections in a fixed order: History (reset period)
(「履歴（リセット期間）」), Forecast (「予測」) and Reading and authentication
(「読み取りと認証」). The inset card and Outlook's event detail use the same
order. The cards sit directly under the band and have no section heading; the
Current usage section (「いまの利用枠」) opens Reading and authentication.

- The attention band holds at most two static lines, ordered by severity, then
  the count of the others ("2 more", 「ほか 2 件」); a line about one period names
  its window. An expired saved credential (stale, or expiring with its deadline
  passed; 「保存済み認証の期限が切れています。」) leads the band as a danger
  line, before every limit line, because nothing else the account does works
  until it is renewed.
  Then come a fresh reading at 100% with its reset, an estimate (numeric or
  rough) that reaches the limit before the reset, a failed read or a rejected
  authentication, and a stale reading. Outlook's event detail reports it the
  same way, so the deadline line under Reading and authentication is never the
  only cue. Each line has a word and an icon; color only reinforces them. The
  band is not a live region.
- The period cards are one card per current period, never a table, which would
  push the reset-period charts below the first screen of the inset card. A
  card has two lines. The first is the period heading
  (「5h、残り 48%」; "5h · 48% left") with the small trend chart on the same
  line. The second is the reset in its short form, the countdown and the
  local date, weekday and time joined with 「・」 (「3h0m 後・11/16 月 21:00」),
  with the exact time in the tooltip and the accessible description, then the
  status word of a period near its limit. A period with a limit estimate has
  its estimate action under the two lines. In an account's details opened from
  Outlook, every period with an estimate shows it as text
  (「上限目安 ~1h28m」) instead, since the action would open Outlook again.
  Without an estimate, the short word of a failed, refreshing, waiting or inactive
  reading is there in the warning color. There is no used-percentage
  line or bar: the remaining capacity states it, and the heading's accessible
  description ends with the usage (「48%（使用 52%）」). At standard text size,
  where the window is at least 440 points wide, two periods sit side by side;
  otherwise they stack. The cards are followed directly by the History charts,
  so that in the inset card at 450 by 620 points, standard text size, the whole
  5h plot (100% to 0% and the time line under it) is visible without
  scrolling. To leave room for the History controls on that line, the History
  heading is drawn as 「Reset period」 (「リセット期間」), its visible name, and
  keeps 「History (reset period)」 as its accessible name.
- Each period has a status tier. Cards sort by tier, then by the order within it.
  A period selected from Outlook stays first with its outline.

  | Tier | Condition | Status word | Order within the tier |
  |---|---|---|---|
  | 0 | 100% in a fresh reading | none (the band says it) | original order |
  | 1 | an estimate, numeric or rough, reaches the limit before the reset | none (the band says it) | nearest limit first |
  | 2 | 80% used or more in a reading that is not stale | Near limit (「上限に近い」) | most used first |
  | 3 | otherwise | none | 5h, then 7d |

  The attention band always reports tiers 0 and 1, so only a period near its
  limit has a status word on its card.

  A stale reading never enters tiers 0 to 2, so it keeps its original order. A
  stale reading, a failed read or a rejected authentication does not move a
  card; the band and the reading section report it, and its card shows no
  status word. The 80% tier orders the periods of one account and never ranks
  accounts.
- Forecast, after History, gives one line per period with an estimate, a trend
  note or an unavailable reason: the estimate with its current-pace condition,
  the note, or the full reason, in the warning color for a failed, refreshing,
  waiting or
  inactive reading. The short "If the previous period repeats" sentence follows
  its period's line. A period whose saved estimate sits under its chart has no
  line. The collapsed Forecast conditions and reasons (「予測の条件と理由」)
  disclosure explains the same-pace condition and lists each period's
  unavailable reason.
- History (reset period) follows the cards and shows the reset-period charts by
  default in both the inset card and Outlook's detail, with the range and view
  controls beside its heading, and the saved segments after them.
- The Reading and authentication heading is also its disclosure trigger,
  collapsed in the inset card and expanded in Outlook's detail. Its content is
  one table of labels and values, so every value says which item it is. The
  label column is as wide as its longest label, and at 450 points every label
  stays on one line beside its value in English and Japanese. Headings that
  span both columns divide it, and a section without rows is not drawn:

  | Section | Rows |
  |---|---|
  | Current usage (「いまの利用枠」) | time, age (「2m 前」) with the stale label, source, client response time or the notice that it is unknown, update reason |
  | Saved credential (「保存済み認証」) | state, or a check's result; expiry estimate; check time; a rejected quota request |
  | Sign-in (「ログイン」) | the shared login's update time (「共有の更新日時」) and expiry (「共有の期限」); the running session's sign-in, or Codex's shared App Server login (「共有 App Server のログイン」), which names the server scope |
  | Earlier readings (「以前の記録」) | previous windows, a conflicting window's last statusline reading and remembered periods, each labeled by its window |

  A value drops the words its label says: 「期限の目安」 reads 「なし」, not
  「保存済み認証の期限目安なし」. Values use body text color and labels the muted
  one; the stale label and a rejected request stay in the warning color. A
  check's result is announced as a status that names its label
  (「確認結果: 再ログイン間近」). The time row is the one place the body states
  the reading time, as the time alone (「11/16 17:58」), so the time does not
  repeat in another format further down. Notes that are sentences (a stopped
  wait for the quota reply, no reading yet, the management connection) follow
  the table at full width. The cells carry no table roles: the grid has no
  subgrid, so a row element cannot hold a label and value and still share the
  label column; assistive technology reads each label before its value.
- Body text writes every instant in the short local form: `01/02 15:04`, with
  the weekday for a reset. A status word that gives a deadline writes the date
  alone (`Expiring 01/02`), assembled in one place for the Overview row, the
  login badge and the Management accounts table. The tooltip and accessibility
  description give the exact local time, and the precision follows the
  purpose: seconds for a saved login deadline and check time, the client
  response time, the Activity record and observation times, the Claude session
  import time and the Management observation time; the date and minute for
  the shared login, the ordinary deadline, the launch advice, the automatic
  renewal checks and stop time, the session adoption evidence and observation,
  the Codex approval deadline note and the previous-record evidence line (finer
  when the record time is known); the date, weekday and
  minute for a reset and for a reading's observation time; the full precision
  for a Claude delegation's launch time. An accessibility description that
  replaces the on-screen text starts with the short form shown, then the exact
  one. An Overview account row's accessible description opens with the state
  that most needs the person (a login to renew or approve, a login of another
  account), then gives each other item as a sentence of its own with its instants
  in the short form, and ends with "Exact times:" (「正確な時刻:」) followed by
  the name of each item that has a time (a window, or the item's own label) and
  only its exact instants, never the item's whole sentence again. Each instant
  carries its own name once, and one with another meaning is named as such: a
  window's recorded reset and its estimated next reset are two entries. An
  instant that has no label of its own keeps the words before it (「リセットまで 2h13m、2026-11-16 20:13 月」). The lead is the
  word the row draws: a pending approval, the saved-credential expiry line, or a
  login word in the warning color; a row that draws no word (an expiring Codex
  saved credential, say) gets no lead, and the credential item does not repeat
  the lead's words at its start. An item with nothing to say is skipped, so the
  description never opens with an empty sentence. An unconfirmed early reset
  gives its stale value and its unconfirmed value as two items, each with its
  own observation time. This covers the reading time, the card reset lines, the client response
  time, the saved and shared login times (in Reading and authentication and in
  Management), the previous windows, remembered periods and statusline
  readings in Reading and authentication, the launch times of Claude
  delegations, the Activity record and observation times, the Claude session
  import time, the Management observation time, the launch advice, the
  previous-record evidence line, the automatic renewal checks and the Codex
  approval deadline note. A saved Claude record from another year adds the
  year to its body clock. A saved Claude
  record shows its clock to the minute, so responses in the same minute share
  one clock and a group of them shows no range.
- Escape keeps the card's order: an expanded Forecast conditions disclosure
  closes first, then the card. The card's height limit and the row positions
  stay unchanged.
- Japanese text in these sections follows [L10N-JA](../docs/L10N-JA.md); see
  [Japanese text](#japanese-text).

### Even-use guide in quota details

For the target workflow, overlay a dotted even-use line in account details when
the displayed quota period has a verified duration and reset. Use the existing
usage scale and time axis. The guide goes from 0% consumed at the window start
to 100% at reset, clipped to the visible plot. Keep the observed line solid
and stop it at the last observation. A single measured point can show the
guide even without a forecast. Use the verified period as the time domain
when a single point has no observed span. Omit the guide when period boundaries
cannot be established. Describe it in the tooltip and accessible description.
Use existing quota history and keep the Overview row layout.

## Explicit global account switching

With `--kae-binary`, the switch action at the start of an eligible live
Claude or Codex row previews and applies the target in the current recorded
global environment. It uses one click when that environment is known from a
current account list; an older list opens the review.
A shared Codex switch uses the CLI's managed turn wait and handoff so open
managed terminals can reconnect to the same conversation.
The inline request uses `--json` without `--no-restart` or `--yes`.
When the preview detects an open ChatGPT app, show a warning in the review
and require Apply before allowing the CLI to quit and relaunch it. Keep the warning
on any plan that authorizes reopening ChatGPT, regardless of its current state. A missing
global selection opens the review for an explicit choice. Opening the row
inspects it and exposes Switch options, including for the active account.
The switch action is a sibling of the row disclosure. Management retains
the advanced switching surface. Synthetic accounts cannot be execution targets. The app
also refuses hyphen-leading account names, including `-`, `--`, `--config` and
`--yes`, before invoking the switch command; the CLI argument grammar treats them
as flags. The same
eligibility governs the controls and execution, with a distinct unsupported-name
label. Isolated mode also excludes `.` and `..`, which are not per-account path
segments. Safety flags precede the validated tool/account positionals. Plans identify
the tool, target account, global scope, selected mode and applicable restart policy. Shared use
replaces real-home credentials and removes that tool's global isolation setting;
directory bindings stay unchanged and running Codex sessions may retain another account.
On macOS a shared Claude switch is described on its own: ordinary Claude uses the
account's managed login, open conversations move to the target account at their
next turn, and conversations in bound directories, in an isolated environment or
started with `kae run` do not change ([CLI.md](../docs/CLI.md#kae-use-semantics)).
Elsewhere Claude keeps the shared wording, because the CLI copies the saved login there.
The operation runs from the selected CLI binary's directory with its existing
environment, not from the inspected project. The native module delegates to the
CLI without reading or writing credential stores itself; the CLI owns validation,
preservation, locks and writes.

Isolated use selects the account's private home and regenerates the global mise
fragment. Use the new selection by starting a new client from the next prompt
in a mise-enabled shell outside any bound directory. Existing directory
selections and running sessions stay in place. The isolated plan exposes the
home and fragment in its details. Its
successful execution report establishes the reported setup. Watch snapshots and
direct account listings confirm the recorded global mode and isolated account.
The explicit result check uses `kae ls account --cached-only --json`, preserving
the collection preference. While collection is enabled, the explicit check
reports selection separately and the watch continues to own the overview.

The left slot shows the opposed-arrow action, progress on its target, or
the status of the effective account. Keep the last observed status on the
outgoing row during an inline apply. Check the result against subsequent
overview readings before drawing the new active mark. With collection stopped,
an inline apply requests a cached read. An active direct terminal can keep its
previous login. Reopen the conversation with the CLI when needed.

The review defaults to shared mode and shows an environment selector above its
effects. A mode change cancels the previous plan, clears any restart choice, and
requires an explicit new preview. The same selected mode is part of the operation
identity through preview, Apply, and the result. The separate switch review starts with leave-running
(`--no-restart`). The explicit managed-restart choice
uses `--yes` instead: it allows the CLI's managed codex daemon restart and, where
applicable, ChatGPT quit/relaunch, which can interrupt work. The UI does not launch
or restart clients independently. Offer this choice only for Codex. Claude shows
a fixed explanation that CLI-managed restart does not apply; its new targets
always use `Restart=false` and `--no-restart`, including when management retains
a Codex restart choice. Use the effective target for policy text and Apply
descriptions. Do not rewrite old preview or operation targets to make them match.
For a managed Codex restart, Apply shows that it is checking turns before
switching. When the CLI verifies an active turn, show the wait in the Overview
status and switch details. Add elapsed time after five seconds and update it in
five-second increments until the initial check finishes or the switch returns.
During the verified wait, the switch details offer **Switch now without
restarting** and **Stop switch**, with one line on what a switch without the
restart leaves running. Either interrupts the CLI, which ends only its wait
(`codex_turn_wait_canceled`); the app never kills it. Switch now then applies
the same target with `--no-restart` in the same operation. A wait the CLI reports
after its check offers neither. A stop that reaches the CLI after its final check
cannot stop the switch; the applied result then says that the wait had already
ended.
The CLI can refuse before writing if its turn observation fails, finds a new
turn or times out. The result states the typed CLI reason, why the check runs
and the next step. It offers **Review switch again** (below) and **Switch without
restarting** (`Restart=false`, `--no-restart`) beside the same line on a switch
without the restart. The latter applies without a new preview, because the refusal
came before any write.
See [the CLI switch contract](../docs/CLI.md#kae-use-semantics)
for the limits of this observation.

A Claude switch that stops before any write because the account has no managed
login (`managed_login_required` without a `recapture`), or because that login signs in as another
account (`ownership_mismatch`) or as none the CLI could read
(`ownership_unverified` with a `relogin_command`), names that reason, in
shared and in isolated mode. It offers **Open re-login
steps** and the CLI's `relogin_command` with a copy action, in the failed preview
and in the result. The first opens the account's re-login panel in Overview, or
its guide in Management.

`ownership_unverified` without the account's `relogin_command`, or
`managed_login_required` with a `recapture` in its place, means that the
saved account records no identity, and a re-login would stop at the same check. The
app then offers no re-login and does not take the command of the account's row. It
says that the identity is missing and offers the report's `recapture` command with
a copy action, only when it is exactly one the CLI names for that account
([CLI.md](../docs/CLI.md) § Output Rules). The app never composes it: the wrong
login can replace the active account's live one. With `switch_first` the hint asks
for a switch to another account first. After `managed_login_required` it adds that the
next review offers the re-login, which the account still needs. Without a usable command, as from a CLI
before `recapture`, it asks to update kae and review the switch again.

`login_unverified` means that the CLI could not read the account's saved identity now.
The app says so, asks to review the switch again, and names no login. In shared mode it
keeps the `--dry-run` command below. A dry run does not read the secret store, so its
message has the CLI's step after that only when the account's record cannot be read.

A failed shared switch says in one sentence what it left of the current login, from
the `live_state` of the CLI's error report ([CLI.md](../docs/CLI.md) § Output Rules):
`unchanged` as not changed, `restored` as put back from the backup. A refusal adds
the sentence to its reason; any other failure leads with it, after "Switch failed".
Without the field, or with a value the app does not know, the app says that it could
not confirm the state and never that nothing changed. A failed preview and an
isolated switch, whose report never has the field, add no such sentence.

**Review switch again** stands in the result, in Overview and in Management, only when
another try can clear the failure: a busy lock (`lock_busy`), Claude
conversations that may stop (`claude_account_choice`), a saved identity the CLI could not
read (`login_unverified`) and the Codex turn refusals. The
first three need a known `live_state`, since a busy lock can also follow a write. The
Codex turn refusals keep the offer without it, for an older CLI. The action opens the
review in Overview with the same target, its restart choice and its consent to quit
ChatGPT, and reads a new preview; it applies nothing. If a preview of an open review
finds ChatGPT running while its target leaves the app alone, the review previews again
with the quit and states it, because the plan names a restart that the first target
would skip. While that review is open the action is unavailable, so a second press
starts nothing. No other failure offers it.

The status in Overview adds the CLI's reason to an unconfirmed result, as the details
do. When the CLI refuses a shared switch with `unsafe_refused` and no reason the
app has words for, the failed preview and the result offer the text
`kae use -s --dry-run` of the same target with a copy action. It changes nothing,
and a refusal there prints the CLI's own message, which the app does not show. It
does not repeat every check of the switch itself, so it can pass where that stopped,
and the result says that a pass does not clear the last switch.

A refresh does not hold back a switch while the app has a previous list: neither a
read in flight nor a failed one disables the action, because the CLI resolves and
checks the target again. The CLI's plan does not report whether the current
selection is shared or isolated, so an older list cannot confirm the mode of a
one-click switch: while a read is in flight, after the last one failed, or after an
account-only read ended with CLI warnings and left the previous rows in place, the
plan opens the review instead of applying. A failed menu bar read counts too,
although its failure shows nowhere else. A full read that ended with warnings
replaces the list, so the list counts as current. The review in Overview and the
one in Management then say why the list may be older and that the current mode
comes from it, and the Overview review offers to read the CLI state again. A plan is
compared with the new list when it arrives, and a changed selection or target asks
for a fresh plan; a failed read keeps the plan. The action stays disabled before the
first list, while a disagreement about the selection is being confirmed, while collection settings change, while the source
moves to the demo and while another change runs. The reason is then text on the
screen, in addition to the tooltip: in Overview below the account list and in the
open account card, in Management in the selected account's switch panel, or below
the account table when no such panel is shown. A long table would push a line
below it out of sight of the panel. Placing it below the list keeps the rows
still. A running switch has its own status instead.

A shared Claude switch can stop open conversations at Claude's account choice.
The preview carries the CLI's count of those that may stop
([CLI.md](../docs/CLI.md#kae-use-semantics)). One click applies only at a count of
zero; otherwise it opens the review. The review and the Account confirmation
show the count as an attention line and the CLI's approval command with a copy
action, and Apply reads "Switch anyway". A second, informational line counts those
the CLI could not judge; they hold back neither route. Only "Switch anyway"
passes `--force`. Because `--force` covers every conversation open when the CLI
runs, that Apply first previews again: when the count, or one owner's, grew, the
review shows the new count and waits for another press; otherwise the switch
runs. A conversation that opens between that reading and the CLI's own is covered
without having been shown. A switch applied at a count of zero carries no
`--force`, so the CLI refuses it without writing when a conversation has opened
since, and the result names that reason. The app never writes an approval.

Every Claude row that offers a shared global switch, in Overview and in the
account table, shows the CLI's per-candidate count from the listing
(`account_choice` of `kae ls account --json`,
[CLI.md](../docs/CLI.md#kae-use-semantics)) before any preview. That count is
the shared `kae use`'s, so a row whose switch repeats a recorded isolated
selection shows none; a row whose selection is unknown shows it, since its
review may choose the shared switch. A count above zero adds a short warning
line to the Overview row; the full sentence with that count, or a count kae
could not tell, joins the row's and the switch action's tooltip and accessible
description, with "or more" when some conversations could not be checked. The count changes no order and does not block the action, which
still goes through the preview and its review.

In the switch details, a conversation whose
`pending` row carries the reason `account_choice` keeps "Waiting for the next
request" and adds a muted line that it may be stopped at Claude's account
choice and is answered in that conversation's own screen.

The overview and Account routes use the same optional restart checkbox. Its
accessible description and selected policy name the possible Codex daemon
restart and ChatGPT relaunch. Preview and Apply remain separate actions.
A restart choice in Account belongs to the selected Codex account and is
cleared on Apply, when selecting another Codex account (from any route,
including a row of the account table), or when closing or hiding management.
A fixed `use -s --json --dry-run --no-restart <tool> <account>`
request supplies the default preview; the restart choice replaces `--no-restart`
with `--yes`. A separate Apply runs the same target/policy without `--dry-run`. Changing the target or policy invalidates
the preview. A preview is advisory, not a reservation or a guarantee of complete
preflight; the CLI resolves and validates again at execution. Failed or timed-out
previews enable a new preview, never Apply.

The compact review groups the target, global scope, environment selector
and selected environment's effects. Shared mode shows the restart choice or
its fixed explanation, with the current policy next to Apply. Once a matching
plan is confirmed, the effects that interrupt work lead as an attention band
of at most two lines below the restart choice: ChatGPT quitting and reopening,
then Codex turns started after the check, announced as a status when the plan
arrives. They replace the restart choice's
long explanation, which moves to the plan details with the full advisory and
the report scope. Keep resident observations visible with a short heading as a
table of target, current state and plan at standard text size; once applied the
columns read "Before applying" and "Result". Narrow widths or larger text use cards with labelled values.
When the CLI counted the Codex terminals the switch does not move, one row shows
how many keep their starting account, are not confirmed or have a separate
login, and a line below the rows says how to move one. These counts never hold
back a switch: a one-click switch applies, and its result keeps the row. Apply
requires a successful matching preview.
Changing the policy invalidates the plan. An inline preview survives quota updates while the effective selection and target
stay valid. A change opens the review for a fresh plan. When a watch update
discards an explicit preview, explain the update and require a fresh plan.
Work from an isolated environment applies with `-i` and `--no-restart`.
Full plan details stay in the overview panel.
The completed compact preview's notification includes the outcome, account,
scope and restart policy. Deliver it at most once and only in a visible frame,
keeping keyboard focus in place. An explicit retry can announce its own result.
In Account, a matching preview keeps the selected environment's effects visible,
including shared-mode restart effects and resident observations when applicable.
The confirmation repeats the target, selected global mode and policy next to
Apply. The plan-details disclosure carries shared-mode file actions or isolated
paths, the full advisory and the repeat-preview action.
Keyboard focus follows Preview through the read status to the plan disclosure.
A failed read returns that position to Preview. The Account view announces the
failure and any recognized reason together. In
either switch view, Escape closes expanded plan details and returns focus to their
disclosure. The reviewed
plan remains ready for Apply.
In the Account view, activating the focused Apply button moves focus to the
operation status. That status keeps its focus position as the result replaces
progress. Completion preserves an intervening focus move.

Quick-review intent is distinct from ordinary account/project inspection. An
unrelated management change must not silently retarget or cancel its review.
Back before Apply invalidates that review and restores its source action's focus,
filter and scroll; Back after Apply is navigation rather than cancellation.
Apply focuses the compact view's Back action while progress replaces the review.
When the source action is unavailable on return, focus its original account row
if it is still visible.
Running and completed outcomes stay available from the overview after dismissal.
The compact overview result leads with the original target and reported
outcome. Summarize observed restarts and follow-up on the same result,
with scope in details. After an applied shared switch, the status in the
result details carries the CLI report and the requested restart policy in its
help and accessibility description; other outcomes keep the policy visible
beside the scope. The target and chevron open
progress or result details. The separate folder shortcut opens Project after completion and
retains the destination name in hover help and accessibility. Status is
available to assistive technology independently of either control. The account
rows show selection from the CLI inventory.
Reopening never repeats a preview or Apply.

Apply temporarily pauses only the app-owned watch and waits for its actual child
exit before invoking the CLI. The saved collection choice is preserved. During
the drain and execution, source changes, manual reads, collection controls,
previews and further Apply requests are blocked. Existing account/management
reads and previews are cancelled; old watch snapshots and terminal events cannot
revive the previous generation. After any terminal outcome, one watch resumes
if collection remains enabled and the app has not closed. The default watch may
restore a recent forecast chain from quota history after a successful response
confirms the same captured account generation and reset. Independently started watchers
remain outside this boundary.

On macOS, a confirmed shared Codex Apply can hand an exact local record's
display assignment to the replacement watch and cached-only overview reads.
The app retains the bounded handoff in memory. It uses a private local socket
and checks the macOS-reported PID of the direct child before sending data.
The CLI checks the parent PID before reading or replying. The next CLI read
checks the same complete record, captured account generation and creator veto.
This display evidence supplies no forecast sample. The handoff expires after
ten minutes and closing the app discards it.
When a different complete record shares the old file timestamp, the resolver
uses the current account and reapplies the creator veto.

Close waits for owned watch/collection IO, never for the unbounded Apply worker
or a main-thread result callback.

The app owns one in-flight execution. Closing/hiding views or selecting another
account does not cancel or retarget it; only the Codex turn-wait actions
interrupt it, and only during that wait; Demo source changes are disabled while it
runs. Ordinary Quit is blocked during execution and opens management status; the
user can quit again after completion.
Execution does not inherit the read-only 20-second timeout. OS session ending
cannot be prevented and may interrupt result delivery. Reports are capped at
1 MiB and stderr is reduced to notice presence; raw diagnostics are not shown or
stored. A nonzero exit whose report has no known `live_state` or typed refusal, an
external timeout/interruption or an unreadable/lost execution report leaves the
outcome unconfirmed, not established as unchanged. There is no automatic retry.

The UI shows the CLI's credential result separately from each resident result.
Restart failure, pending status or lack of verification does not undo a reported
credential application, and success does not establish that every running session
changed. Results retain the original target/policy. Previous selection, global
mode and saved authentication become unknown at Apply;
usage remains stale without numerical forecasts until a new observation. The
requested target is never assigned optimistically. A fresh watch snapshot or
an account listing with the selection field can confirm the recorded global
selection and mode. Read the cached listing automatically if collection is
stopped or the restarted watch fails during startup. In the compact result,
an explicit read compares an
unambiguous recorded account and mode with the operation's target. Report a
match, a different recorded selection with its account and mode, or an
unverified selection. For an unambiguous reading, explain the observed mode’s
effect on new and running sessions. Keep this feedback separate from the CLI's
Apply and resident reports. Scheduled watch snapshots do not complete the explicit read.
A default watch snapshot and account listing can
provide the CLI's saved-credential classification when available. In-memory tests
and renders use fixtures. Real-account switching and restarts have separate
acceptance checks.

## Subsequent management

Resident collection and forecast controls follow [Collection and forecasts](#collection-and-forecasts).

The activity priority is recorded in [Approval — existing session visibility priority (2026-11-17)](../docs/ROADMAP.md#approval--existing-session-visibility-priority-2026-11-17).
Connection provenance and session/account association remain explicit; an active
account or matching directory alone is not evidence of a session's login.
The Claude session panel distinguishes fictional, empty, partial and unavailable
session results and keeps process status and job lifecycle separate. In the
fictional session view, the session card opens the latest saved action in the same
management window. Its card leads with the short work location. Process status
and job state stay visible, and the observation-details control opens the full
paths, identifiers, candidate source and observation time. The action history
expands on demand. The process tab shows
observations for the same session and labels the observation times. Back returns
to the card and restores the opening control's focus.
Supported integrations must establish what existing-session state they can
observe before presenting it. Session context usage stays separate from
subscription quota and credential health.

The Codex management section has an in-memory source selector, defaulting to the
managed server, and a separate explicit manual session-read action. The managed
source uses fixed `kae sessions codex --json`. Opening the window, selecting an account,
changing the project, reading other management information and quota ticks do not
invoke it. Disable concurrent session reads and reads during switch Apply or
collection drain. Initialization may cause upstream network access or login
reload/refresh; show that notice immediately before the action. Keep the
source scope concise beside the selector. Put the full provenance and limits
in a disclosure after the results. The CLI owns the socket,
protocol and resource checks in [Existing Codex session observation](../docs/SECURITY.md#existing-codex-session-observation).
The scope is one real-home managed server, excluding standalone terminal and
embedded desktop servers. Current recorded selection is separate from these
observations and never establishes their actual login.

Show thread ID, separately supplied session-tree ID, allowlisted runtime status
and flags, working directory and observation time in the existing management
scroll surface, with compact semantic status indicators. Actual authenticated
account stays unknown. Available empty, partial/truncated, unavailable and
unsupported results remain distinct. Keep prior successful rows after a failed
refresh only with their original time and an explicit stale/failed indication.
Name the unavailable source. A failed refresh with retained managed rows
reopens the existing source and retry controls while keeping list focus.
When a managed read is unavailable or unsupported and inherited Herdr launch
context is present, offer a direct action to select Herdr and read its caller
pane. The read validates the caller. Use the same source change behavior as
the selector and keep focus on Herdr.
Use the same short local observation time in the list, session details and
embedded activity header. The tooltip and accessibility description retain the
full date and time in the device's time zone.
Do not persist results or use them in quota forecasts. Cancel/invalidate pending
reads on Apply, Demo and Close; reject superseded callbacks. Worker completion
must not wait for the UI publisher while Close waits for worker completion.

Selecting Herdr performs no read. Its explicit action uses fixed
`kae sessions codex --source herdr --json` and a separate strict decoder for the
CLI's current-caller report. Capture the launching process's expected session ID
once; require the returned reference to match it. Reuse genuine inherited caller
context only, with no caller transfer into an existing resident app. A normal
desktop launch without that context shows an unavailable-context notice; it does
not discover another pane or fall back to the managed server. The CLI owns full
context, socket and ownership validation. A direct executable launch from the
exact task is the bounded positive path under
[the source integration work](../docs/ROADMAP.md#explicit-herdr-current-pane-source).

Changing source invalidates pending reads and clears the previous source's rows.
Failed refresh retention is limited to the same source and launching context.
Herdr rows show their supplied session reference, Herdr-reported status, directory
and observation time; they never become managed thread IDs or Codex approval
flags. After one minute, mark the status as an older observation in the list,
details and open activity header. The redraw uses retained data and preserves
the independently checked saved-activity binding.
Authentication stays unknown. This is manual observation, not automatic
monitoring or evidence that an account switch reached the running session.

### Tool session lists and account tables in management

- Every page heads its groups the same way: a panel on its own surface whose
  heading is the group's name, with the state of its reading after the name and
  its actions at the end of that line. The app's settings groups in Settings use
  the same heading size and keep their controls beside the heading.
- A state is an icon with its word, never an icon alone, in the account's
  details as in the table: the saved credential's verdict, and for Codex the
  App Server login and the saved credential, each word naming its subject
  (ログイン: 再ログインが必要, 保存済み認証: 期限の警告なし). The full statement
  stays in the tooltip and the accessible name.
- The Authentication and re-login panel does not repeat the account name that
  the details' heading shows; its group carries the tool and name for assistive
  technology. For Codex they do not repeat the saved-credential statement that
  the state above them already spells out.
- The re-login guide leads with the word the account table gives the account,
  in the table's color (the warning color when it warns, otherwise the muted
  tone) and with its icon. The Codex App Server login and a
  saved-credential verdict that differs from that word follow as supporting
  lines. Codex has two subjects, so its guide keeps both statements, each naming
  its own, even when the saved verdict reads like the leading word. A Claude
  account with no saved verdict says so in one sentence.
- A table's cells are the direct children of their row, in the path-led table
  too, so the row and cell keys carry keyboard focus between the table and its
  cards. The Claude session list is one panel named Existing sessions before
  and after a read: its read action, with the progress, the failure and the
  reason it cannot run, stays inside that panel, first under the heading once a
  list is shown, and keeps keyboard focus when the first list arrives. When the
  Existing sessions page is entered from Sessions for the Codex sessions, the
  notes on reading the list close the page as a panel headed How to read this
  list.
- A line that says a group has nothing to show (no entries, not read, not
  connected) uses the size of the state lines around it.
- Decided on 2026-12-18: a button, choice or field with a short value is as wide as its
  content or at most 24 rem, never stretched across the page; a field for long values,
  such as a path or a search, keeps the full width.
- Decided on 2026-12-18: a press anywhere on an account's row or card selects it, with the
  hover and press look on the whole row. Keyboard focus stops only at the row's name; a
  press on the row from assistive technology does what the name does, and the buttons
  inside the row keep their own press.
- The global switch panel names its target in its title (`Switch globally to claude / side`,
  `claude / side を全体に切り替える`); without a switchable target it keeps the plain title.
- The batch re-login demo selects from the same table as the Account page's
  account states: the Account, Credential status and Deadline columns, with a
  checkbox in the Account cell. Narrow windows and larger text stack each row as
  a card. A review button that cannot be pressed yet says why next to it.
- Claude and Codex head the session list with the same term (Existing sessions,
  起動済みセッション; see [L10N-JA](../docs/L10N-JA.md)). Before a read, the
  Claude list gives one line that says what the read does and that the login is
  unknown; the statusline and coverage notes sit in a disclosure named for them
  (About this read, 取得の前提). A read action that cannot run names the reason
  beside it and in its description, together with the connection notice. The
  Codex action says so while an operation is running or a collection is
  refreshing; the Claude action while an operation is running. The reason stays
  after a failed read.
- Codex rows put the state and the observation time on one line, show the full
  thread ID once (not in both an accessible name and its description) and list
  rows that wait for approval or input first, keeping the order of the rest.
- Below the Codex list, two points change how the list is read and stay visible
  under a heading with bullets: the list is not filtered by account or project
  (the Herdr source names its one pane instead) and the login of each session is
  unknown. The scope and connection text is the supplement; its disclosure is
  named Scope and connection (取得範囲と接続).
- A disclosure is named for what it opens: Credential check evidence and time
  (認証の確認の根拠と時刻) in Account (with the Chrome profile added to the name
  when the account can map one), Locations and reading time
  (場所の一覧と取得時刻) in Settings, Global selection and projects
  (全体の選択と作業先の関係) in an account's details, and Source: Real-home managed server (change or refresh)
  (取得元: 実ホームの管理サーバー（選択と再取得）), which keeps the name of the
  selected source.

### Profiles in management

Decided in [Approval — profiles in Desktop (2026-12-18)](../docs/ROADMAP.md#approval--profiles-in-desktop-2026-12-18).

- The Profiles page lists each profile with its label, its account for each tool
  and whether it is the default, read from `kae profile list --json`. It reads on
  entering the page, on its reread action and after a change, never on a timer.
  The same reading is the list the Project page offers when it binds a folder
  to one profile.
- Desktop writes no configuration. Creating or changing a profile runs `kae profile
  set` for each account chosen and `kae profile unset` for each removed (sets
  first); deleting runs `kae profile rm`, with `--force` for the default; the
  default action runs `kae profile default <name>` or `default --clear`. Every
  change is checked first: a fresh reading of the list and the same commands with
  `--dry-run --json`. The review's summary comes from the form and that reading
  (an account before the change is the one the reading shows); everything beyond
  the profile itself comes from the dry-run reports. A check whose reading
  contradicts the change (a creation of a profile that exists, a change of one
  that is gone or whose accounts moved, a clear of a default that moved) fails
  with a reason instead of a review.
- Apply checks again, like switch Apply. When the reading or a report differs
  from the review, it applies nothing and returns to the review with the new
  findings and a line that says so. Otherwise it runs the commands in order
  without a deadline (the CLI refuses at once when another kae holds the config
  lock), stops at the first that fails and says how many it applied. The Apply
  button is named for the change: Create, Apply changes, Delete, Make default or
  Clear default.
- The review names the projects bound to the profile, from the reports'
  `bound_directories`, each with the `kae pin` that re-binds it in its mode
  (`kae pin -i main`): a change leaves them on the accounts they were bound with
  until that runs there; a deletion, or a change that removes the profile's last
  account, leaves them bound to a missing profile and also deletes the profile's
  companion settings, which the review names. When the CLI could not read every
  binding, the review says the list may be incomplete. Any change that clears the
  default says so, and changing the default says what the default is used for
  ([kae profile Semantics](../docs/CLI.md#kae-profile-semantics)).
- A change that would leave a profile with no account is refused in the form, which
  points to Delete. Names follow the CLI's rule, without a leading hyphen.
- Decided on 2026-12-18: the name field's example is the first of `side`, `alt` and `main`
  that no listed profile has, or none, and the account choices sit in a grid of as many
  columns as fit about 16 rem each (one at 360 points, two or more in a wide window).
- Changes need a connected CLI and a successful reading of the list from the same
  executable, so an older CLI never yields a review that misses bound projects;
  a CLI too old to list profiles is named as needing an update. A creation that
  stopped partway made the profile, so its form becomes a change of it. The
  demo shows fictional profiles without actions. Apply holds the app's operation
  guard, so a switch or another apply waits for it, and its result stays when the
  page is left.
- The form and the review open above the list in their own panels. The list is a
  table that stacks its rows as cards in a narrow window or with larger text; row
  actions keep their words.

### Companions in management

Decided in [Approval — companion identity view (2026-12-18)](../docs/ROADMAP.md#approval--companion-identity-view-2026-12-18).

- The Companions page (周辺ツール), after Project in the sidebar, only shows. Reading
  runs every bound folder's mise configs, so entering the page runs nothing: it reads
  [`kae companion show --json`](../docs/CLI.md#kae-companion-semantics) only from its
  read action 「読む」 (Read), its reread action and Cmd+R, never on a timer. Until a
  first reading succeeds the body says it is not read and that reading runs those
  configs, or that the first reading failed, above Read, and the heading shows no
  reread action. While a first read runs, the heading says it is reading and the
  body offers no action. Leaving the page, closing management or closing the app
  cancels a read in flight. It offers no change: no add, remove or token input. A CLI that
  answers the read with a usage error (`64`) is named as needing an update. The demo
  shows fictional directories.
- One entry per bound directory. In a wide window it is one table row: the folder
  (a path under the home as `~/…`, the absolute path in the tooltip) with its
  profile beneath it, git, and gh. In a narrow window or with larger text the row
  stacks as a card of two or three lines: the folder and profile, then git and gh.
- git shows `name <email>` of the author; gh shows the login. Each value is followed
  by its source as a short word: 「kae の周辺ツール」 (kae companion), 「kae 以外」
  (Not kae) or 「未設定」 (Not set). A gh token whose login kae cannot know without a
  network call shows 「ログイン不明」 (Login unknown) as the value. Name and email
  share one line when they share a source, as `kae companion show` prints them, and
  take one line each otherwise. When the binding sets a different value, a muted
  line beneath names only the parts not in effect (「固定の内容: side」, Bound: side).
  A committer that differs from the author adds one line for it.
- A directory where mise does not apply the kae binding says why beside its folder in
  one word — 「mise 未信頼」 (mise untrusted: mise does not trust kae's config there),
  「mise なし」 (No mise) or 「mise 読み取り失敗」 (mise failed) — with a sentence in its
  tooltip and accessible description.
- Where each value comes from (the variable and the file) sits under one closed
  disclosure below the list, 「詳細: 設定元」 (Details: sources), one line per value:
  the author's name and email, the committer's only when it differs, and the gh
  login. A directory where nothing is set takes one line, 「なし」 (none).
- Cancelling a read, or its one-minute limit, interrupts kae rather than killing it,
  so kae ends the mise and git runs it started; kae itself stops at 45 seconds and
  reports the directories it did not finish as failed.
- The source words keep their meaning across pages: kae's binding, anything kae does
  not write, nothing. The page does not judge which is right.

## Activity timeline and summaries

The [activity timeline work](../docs/ROADMAP.md#activity-timeline-and-local-summaries)
owns source activation and acceptance. Show the latest activity compactly and
expand a session's chronological actions on demand. Group repeated reads and
searches, but preserve failures, supplied input requests, agent boundaries and
observation gaps. Keep original event time distinct from collection time.
The current Codex digest counts open the corresponding tool category. Keep
gaps and explicit results visible in a filtered list and provide a way to show
all records. If a refresh would hide the focused record or the row behind an
open detail, clear the filter so that the same record remains reachable.
The saved-record detail leads with its tool category and record kind, and marks
the record time unknown when only observation time is available.
Agent-authored progress, observed actions and generated summaries have distinct
labels; none establishes the running session's authenticated account.
Each record button's accessible name includes the displayed record or observation
time, so repeated actions remain distinguishable to assistive technology.

For AI summaries on macOS, prefer the available Apple on-device model through
Foundation Models. [GPT‑6 Luna](https://learn.chatgpt.com/docs/models) (`gpt-6-luna`)
through Codex signed in with ChatGPT is an explicitly selected alternative. A
local error leaves the model selection unchanged. An unavailable model leaves
the observed timeline usable. Model output does not set execution, completion,
approval or test-result state. Bound and coalesce requests, skip unchanged
inputs and reject late results from a superseded session or input generation.
Measure the helper and shared model-service costs separately; helper RSS is not
total model memory.

The fictional model comparison defaults to the on-device model even when the
test connects a Luna provider. Selecting a different model clears the earlier
task label and cancels pending generation. The cancel control keeps the selected
model and restores focus to generation. Luna receives only operation types and
generated ordinals. The fictional preview exposes generation status and the
result as status text. A Luna result identifies its model and Codex connection in
the tooltip and accessibility description. Current-caller task labels identify
the on-device source in the same places.

The standalone current-records pilot offers Luna only with a pinned guard
binary and model catalog. The on-device model stays selected initially.
Choosing Luna shows the destination and the input fields before generation.
One ephemeral `codex exec` uses an empty working directory and a read-only
descriptor bound to the current Codex login file. The guard checks the complete
outbound inference request before dispatch, and the app verifies the returned
label against its supplied ordinals. A guarded Codex 0.171.0 build (2026-11-25)
returned a validated label for fictional input and, in a signed AppKit trial,
for one summary of the current Codex session.

Use fictional events to establish the projection and summary behavior first.
Real source selection, permitted content fields, continuous collection and
retention require their own bounded source contract. The existing manual
session observers and project-local lifecycle trial remain separate sources;
this design does not enable transcript reads or server creation.

### Session sources and activity correlation

The standalone Claude list can display an explicitly supplied metadata
snapshot with reported locations and statuses. Label its time as import time.
Filter the imported rows by their reported working directory. The snapshot
requires its own verified launch binding before offering saved activity.
Use the short location in each row. Number repeated location names in snapshot
order, and keep those numbers when filtering. Use the same name and number on
the location disclosure, which shows the full reported path and stays attached
to the row while filtering.
The connected Sessions tab can display the same bounded list via stdin.
Give a supplied list the Claude tab as the default when no tool is selected.
The connected app accepts both launch options with one object containing the
parent descriptor and the supplied array. Show the parent card above the
snapshot. Offer saved activity exclusively on the separately bound parent, even
when a reported row has the same session UUID and working directory.
The Herdr parent descriptor also accepts three reduced status-line fields as
its binding. Check the complete UUID, original project directory and exact
transcript path against independently supplied launch evidence.

The target view lists sessions with their observed status and opens the saved
activity for an explicitly selected session. The [managed-server and current-pane
observers](../docs/CLI.md#kae-sessions-semantics), current-caller Codex records,
and fictional Claude timeline retain their existing entry points. An integrated
view requires the [integration checks](../docs/ROADMAP.md#session-source-integration-checks).
Expanded live reads require separate source-specific approval covering scope,
fields and lifetime.

Open sessions from the overview into the Existing sessions page. Use the current Claude or
Codex filter as the initial tool when available. The explicit [supplied Herdr
observation](PILOTS.md#selected-claude-parent-pilot) appears in the Claude tab of
the connected overview. When the Sessions shortcut lands on that observation,
open its disclosure and focus the saved-activity action when available.
Opening Sessions shows the observation without reading the transcript.
The parent and direct-child views share the standalone
entry's verified binding, one-child allowance and dismissal rules. Present the session list before
tool locations. A managed Codex list with multiple observations can be filtered
locally by reported working directory or thread ID. Prioritize reported waits
and keep the observation's row order when its wait indicators expire. After a
managed observation arrives,
put source selection and refresh behind a disclosure. Keep observation time,
coverage and refresh errors visible. Show the connection warning before the
explicit read action whenever it is available. Entering from the waiting count
shows all observations. Preserve the filter on detail return when the exact
row still matches. Select a Codex row to inspect its work location and observation
in the same management window. Managed subagent rows use the reported child
working directory name and an abbreviated thread ID. If the directory is
unknown, use the abbreviated ID alone and keep the full ID accessible.
The accessibility description includes the full reported working directory.
The fictional Claude list also filters by displayed work name or session ID.
Returning from its timeline restores the filtered list and the chosen action.
The fictional Claude activity keeps the chosen
row's short location and process observation above both activity tabs. The
location and status tooltips carry the full path and the observation source.
The adjacent observation-details disclosure exposes both from the keyboard.
The fictional refresh keeps the selected tab when the verified launch and
conversation still match. Preserve saved detail while its evidence is unchanged.
If the same launch reports a new conversation, discard prior activity and
return focus to its new row. Mark any retained older pane observation in the
collapsed list. Process observations require their own originating launch.
The Codex detail wraps the project heading and shows the work theme and
observed status near the top. Keep the saved-activity action above the collapsed
Session identifiers disclosure. It reveals the full thread or session reference,
the session-tree ID when supplied and the reported working directory.
Within the embedded history, Back and Escape go from a
record's details to its activity row, then from the activity list to the session
details. Returning to sessions restores the list scroll and row focus. Returning
from a direct waiting-session entry reveals the focused row in the list.
Returning to the overview restores the previous filter, account and
opening control, or the Sessions action when a wait expires. A completed
session observation keeps its original time and expiry across close, hide or
minimize, including when it reported zero waits. Hiding or closing cancels a
pending read and dismisses saved activity. Session and saved-activity reads keep
separate observation times. Navigation does not request session data. Overview activation retains its cached-account
refresh rules.

| Tool | Session listing and status | Herdr | Saved activity |
|---|---|---|---|
| Codex | Observe loaded threads in the existing real-home managed app-server, including reported approval and input flags. | Use the validated current caller pane's session reference and Herdr-reported status when present. | Render supported records from the identity-bound rollout JSONL. The live trial remains scoped to the app's launching session. |
| Claude | List the sessions running in the real-home registry through the offline `kae sessions claude --json` on an explicit read. `claude agents --json` in a verified configuration root remains the candidate for background sessions. | Use the pane's full Claude session UUID, reported working directory and status when available. | Resolve one exact project JSONL in the known launch root and verify embedded identity before projecting supported activity. |

In the connected app without a supplied list or parent, the Claude tab offers
an explicit read of the offline [`kae sessions claude --json`](../docs/CLI.md#claude-sessions)
and the same action again to refresh; navigation does not read. List the
sessions the report shows running in the registry with the reported working
directory name, status (busy, idle or unknown) and observation source. A
statusline is not required. Recorded sessions that are not running stay with
the switch detail. Keep the observation time visible. Show an unavailable or
truncated registry reading as such, never as an empty list; a truncated reading
says the registry read hit its bound, so more sessions may be running. Native
runs on macOS only, so an unsupported reading shows as unavailable.
Keep the list in memory only; hiding or closing the management window
discards it.

The [selected Claude parent pilot](PILOTS.md#selected-claude-parent-pilot)
opens Management with one supplied observation. Saved activity requires a
verified launch binding. The supplied state and timestamp remain visible if
the selected saved activity is unavailable. In parent and direct-child activity,
show counts within the retrieved records and let the user filter by operation
type. Keep the parent filter when returning from the child. Its redaction and disposal rules follow
[Claude parent saved activity pilot](../docs/SECURITY.md#claude-parent-saved-activity-pilot).

Correlate by tool, verified identity scope and an exact comparable identifier.
For Claude, two observations can share a row when the full session UUID matches
and both refer to the same verified scope. A background job's short ID identifies
the job. For Codex, a thread ID identifies a conversation and a session-tree ID
may identify several threads. Attach a pane or log to a thread only when the
source supplies the thread identity or an independently verified binding.
Matching a session-tree ID alone does not identify an individual thread. Keep
ambiguous or unmatched observations separate. Working directory, pane title,
account selection and timestamps do not establish identity or authentication.

Keep the source, observation time and freshness with each status. If reports
conflict, expose both with their provenance. A missing source says nothing
about another source's status, and missing history leaves the status visible.
The fictional Claude management view exercises this correlation. Its observation
disclosure signals a conflict and shows each report's status, source, observation
time, freshness and available waiting reason. The selected row keeps its context
when a saved history or process timeline is unavailable.
The collapsed fictional list keeps the session rows and the empty or partial
state visible when applicable. Success and login/scope notes are available
through the observation-details control when the list can be expanded.
The identified demo row uses the same project and work name as its saved and
process timelines. The activity control's accessible name includes that work
name. Rows without the matching fixture scope, UUID and directory keep their
own location label.
Hiding the macOS application or minimizing the management window dismisses the
selected fictional Claude activity. Restoring the window returns focus to the
session row that opened it.
The macOS Claude exact-file fixture reader takes an explicitly supplied
configuration root, project component, full UUID and launch directory. It opens
one owned regular JSONL with strict no-symlink checks, revalidates its file stamp
across the bounded read, and uses the existing saved record projection. Other
project files remain outside the selection. An oversized transcript can use a
separate recent projection of complete rows within the byte and line limits.
The recent projection requires the selected UUID and launch directory on both
records of a pair, retains their original times, and reports partial coverage.
An oversized complete line is checked for valid JSON and conflicting scope.
Its operation fields are skipped, and only records after that line can pair.
A standalone parent can use the same projection for a complete file within
the read budget when one of its lines exceeds the line limit.
If the newest segment yields no events, independently verified earlier requests
can appear with their recorded times and no outcome.
Invalid or conflicting complete lines in the retained suffix make the result
unavailable.
Its row IDs use absolute byte positions and content-block indices. These
fixture readers remain separate from live acquisition.
The [approved one-session pilot](../docs/ROADMAP.md#approval--one-session-claude-saved-activity-pilot-2026-11-21)
uses an isolated macOS prototype. Verify launch-root and project binding
independently of the transcript before connecting it. Keep the acquisition
bound to its selected view and reject publication after the view is dismissed.
The standalone entry also checks the supplied reduced Claude status line against
independently verified launch fields. It uses the exact parent view with an
unknown process state and leaves child acquisition to the Herdr trial.
Saved tool events retain their own recorded times, and a saved response alone
does not establish a successful command or a completed task. The parent entry
reads the selected parent. The separate [direct child trial](#subagent-activity)
requires an explicit action within that view.
Keep the process observation visible when a supplied binding is absent or
does not match, with a distinct reason for each. A verified read with no
supported operations has its own empty state.
Show the descriptor's optional display project label on the supplied parent
row and in the parent and direct-child timelines. Keep it separate from
launch identity, and keep source and transcript paths out of the timeline.
Both views fold adjacent recorded responses of the same read or search type
within one turn. Show the count and recorded time span with keyboard access to
each original record. Keep errors, other actions and records without outcomes
visible as individual rows. Break groups at gaps or delegation records.

In the macOS management detail, the Herdr current-caller row can explicitly
open the existing current-caller records when its validated reference matches
the captured Codex launch identity. Use the launch store already resolved by
the current-caller reader. The row never supplies a path or chooses a file.
Keep the Herdr observation visible during the read and when history is
unavailable. The operation records retain their own source and times. Closing
or hiding the view disposes the reader under the current-caller rules.
When the managed server is unavailable or unsupported, Sessions can open the
launching Codex session's saved records on an explicit action. The exact
captured caller supplies the binding. Escape returns to Sessions and restores
focus on the action. Work-name generation stays with the dedicated and matched
Herdr views.

### Return to a running session

Put the return action on the session row and in its timeline header. Label it
with the destination, such as “Show in Herdr” or “Show in Ghostty”. Offer it
when the session resolves to one verified live destination. If that destination
has closed or changed, explain why the action is unavailable and keep the saved
timeline accessible. The project-folder action remains a separate control.

Use the session source for identity and reported activity. Use process metadata
to verify liveness and locate the terminal. Read the owner, start time and
controlling TTY for the supplied local PID. Keep PID and start time together
once the source confirms the process binding. Revalidate both the binding and
destination when the user clicks. In Herdr, verify the recognized agent in a
pane on the verified server. In a standalone terminal, match the exact TTY in
an existing tab or split. On macOS, require a same-user process in the TTY's
foreground process group and match the terminal's character-device identity
to the process's controlling TTY. A matching process still needs a fresh source
conversation and a verified terminal destination before activation.
The action brings the existing
destination to the front. See the
[return-to-session checks](../docs/ROADMAP.md#return-to-session-checks).

### Native workflow entry points

- A configurable global shortcut opens the existing compact panel. If the
  fresh Codex wait count is actionable, focus it so Enter or Space opens the
  existing observations. Other views, including a switch review, keep their
  ordinary shortcut behavior.
  Keep the selected account and project stable as focus moves among apps.
  Settings reports the registration or desktop assignment for a shortcut
  requested at launch.
  [MyGo launchers](https://mygo.run/docs/launchers) documents the native
  shortcut and panel pattern.
- Add a candidate menu-bar indicator when a fresh observation reports any
  approval or input wait. In the panel, show the observation time and a short
  list of affected sessions with their reported wait reasons. The count links
  to all observed rows. Each displayed wait opens that session's detail
  from the current observation. Returning restores the row's focus or falls
  back to Sessions when the row leaves the preview.
  Treat missing or stale evidence as unknown. The indicator
  complements the direct keyboard route and can be evaluated without a banner.

#### Deferred workflow candidates

- Prototype a single “Return later” session target. Keep its identity when
  the user opens other apps. Reopening the panel highlights the saved row and
  offers the existing return action when the destination is still verified.
  An ended or replaced session opens its saved activity where available.
- Offer optional macOS notifications for a newly observed input or approval
  wait, a quota threshold crossing, or a known authentication expiry. Use a
  neutral preview that identifies the event type. A click opens the relevant
  kagikae row and checks its current state. Use one notification per transition
  and group related events. [Lunavect](https://github.com/lovach/Lunavect)
  illustrates some of these events, and
  [MyGo desktop APIs](https://mygo.run/docs/native#notifications) describes
  grouping and notification click handling after launch.
  Compare global alerts with an explicit one-shot “Notify me when this session
  next needs input” action, armed for a new observed transition on that session.
- Evaluate App Shortcuts for “Show sessions waiting for me” and “Show usage
  and reset times” after the corresponding app views are stable. Use the
  same view routes from Spotlight and Shortcuts.
  [Apple's App Intents session](https://developer.apple.com/videos/play/wwdc2025/260/)
  covers these system entry points.
- Evaluate a desktop widget for a chosen account's current windows, reset
  times and observation age. Feed it a compact projection of the existing
  snapshot. [CodexBar's WidgetKit design](https://github.com/steipete/CodexBar/blob/main/docs/widgets.md)
  uses a packaged extension and a shared snapshot.

Use the [native workflow checks](../docs/ROADMAP.md#native-workflow-candidates)
to decide which candidates to adopt.

### Subagent activity

For Codex and Claude, show a compact subagent section under the parent session.
Each child row shows the delegated task label or role when available, the
latest supported status or outcome, and its time and source. Keep the parent
timeline readable during parallel work. When an approved activity source is
available, the child view shows its own activity and place in the parent chain.
Use a generic label when the task name is unavailable. Distinguish a recorded
delegation, an observed child state and a reported result. A missing end record
leaves the outcome unknown.
In Claude saved work, a matched `Agent` or `Task` response with
`status: async_launched` and an agent identifier records the launch.
Show the launch with an unknown outcome. Adjacent matched request and launch
records share one row with separate times in its details. If other records
come between them, keep their timeline positions. The launch references the
projected request without carrying the provider's child identifier or result text.
In fictional parallel work, the Codex session tree and Claude saved work,
keep the parent visible and collapse its subagents by default. Show the count
of direct children for each delegation level. A collapsed section names the
child branch containing a recorded input request or a failed action, with the
word for each. If several child branches contain them, show their count. The
accessibility description identifies these as recorded requests or failures.
Expanding a child opens its own recorded actions. Closing a section containing
the selection returns the topic target to its parent.
In the embedded Claude saved-work view, Escape returns from record details
to the originating row. In the list, it collapses the open actions on the child
whose disclosure or action has focus. Otherwise, it collapses the selected
child's open actions. Focus returns to the collapsed child's disclosure.
A child disclosure pairs the latest recorded status or
outcome with its timestamp and can wrap at narrow widths. When all descendants
share the default partial-coverage marker, show that coverage once on the
top-level subagent disclosure. Retain each child's coverage in its accessibility
description. Individual history warnings stay on their cards.

Associate a child through supplied, verified identifiers or an explicit
delegation link within the source's identity scope. A pane, name or nearby
timestamp cannot establish parentage. The fictional Codex app-server tree
groups supplied `thread/read` summaries by exact `parentThreadId` matches
within the example. Each card shows the observed session state and time.
The example has no action history or outcome data.

Managed Codex list rows mark a validated subagent and count its observed
direct children when present. The count uses the whole observation before
applying the search filter. The row's accessibility description includes the
same relationship. When observed threads share an ID suffix, extend their
abbreviations using the whole observation so filtering preserves each label.
In the managed Codex session detail, show a collapsed subagent section when
the same observation contains an eligible direct child of the displayed thread.
For a fresh observation, its heading counts direct children waiting for
approval or input. Each child keeps its observed reason, status and time.
Opening a child leads to its metadata detail. Show the subagent role under
the linked child's project heading.
Returning to the parent opens its subagent section and restores focus to the
child action. Distinguish opening the parent from returning to the list.
The parent action exposes the destination's working-location name when
available and the thread ID in its tooltip and accessibility description.
A missing link leaves the row
independently visible. The [parent relationship decision](../docs/ROADMAP.md#approval--parent-relationships-in-the-codex-observation-2026-11-22)
governs this metadata route. The manual managed-server read uses the [CLI
opt-in](../docs/CLI.md#session-observation-json). Opening the section reads
from the observation already in memory.

In the Claude parent Management trial, verify the recorded delegation before
showing a direct link. Render the ordinary recent parent projection while a
longer approved read supplies delegation evidence. If the stamped parent exceeds
the proof size limit, leave its recent records readable and mark subagent links
as unverified with the reason in help. Opening a link consumes the
trial's single child selection and verifies the child's identity. Show the child's
own reduced records with the selected child number and recorded delegation time.
Keep the Herdr status and observation time on the parent view. After Back, the
subagent disclosure shows that the one read was used.
Mark the Herdr status as an older observation after one minute in both the
parent entry and its saved activity. This update only redraws the status.
Closing the application waits for canceled parent and child reads to exit.
The reads signal completion before queueing their final results for the UI.
Back returns to the parent and restores focus in the child
section. When the child is unavailable, keep the parent
reachable. Give a specific explanation when the parent transcript's metadata
confirms a change during child selection. The [Claude pilot source and lifetime rules](../docs/SECURITY.md#claude-parent-saved-activity-pilot)
govern this single-child trial.

The Claude fixture projector accepts
complete, bounded transcripts supplied by the caller. It checks each link
against the spawner's launch and the child messages' session UUID, actor
identifier, launch directory and sidechain marker. API trace records do not
contribute tool events. For a nested fixture, the caller supplies the sibling
transcripts in the same scope. The saved-work preview projects both sibling
branches from their supplied records. A competing grandchild claim from the main
transcript or a sibling with a verified launch suppresses the grandchild.
A supplied sibling whose root launch claim or transcript cannot be verified
also leaves the grandchild unresolved. The independently verified direct child
remains visible. Each child view uses a reference derived from its spawner's
projected request and shows its own activity with partial coverage.
The accessible name of a nested disclosure includes its spawner.
Opening live child transcripts or consuming additional provider events
requires source-specific approval and verification.

### Attention in activity

The session list puts attention first. A session, at the top level and at each
subagent level, that holds a recorded input request or a failed action (a tool
error or a nonzero exit) moves ahead of the others, whether the item is its own
or in a descendant branch. Order is stable: both groups keep source order.
The count of sessions stays a plain muted line. When the list holds a request
or a failure, an attention band under it states each count that is above zero,
in words ("Input requests 1 · Failed actions 1" / `入力要求 1 件・実行失敗 1 件`;
a list with only requests names only them). It uses
the shared attention band look, danger when a failure exists and warning
otherwise, with an icon on the line; color only reinforces the words. The band is
one button: pressing it opens the subagent disclosures on the path and moves
focus to the first such session. With no request and no failure, no band is
drawn. The band also stands in the Management Claude saved-work list, where the
order applies. While a record's details are open the band is not a control; its
counts stay in the line under the title. Failed actions are not ranked against
input requests.

The note that observed times are labelled and reports do not verify results
belongs to the times, not to the screen edge. Each time in the list carries it
as its tooltip, and the list's accessibility description repeats it. The Claude
state example gives its own note that each time is when the state was observed.
No footer repeats either.

In the current Codex view the category counts follow a visible caption that
says pressing a category filters the records. A missing-observation row names its
reason in one sentence: records outside the range that was read are not shown,
so some actions may be missing.

### First activity slice

The activity preview is explicitly fictional and separate
from the real quota overview and existing session observers. Its deterministic
projection lives in `internal/activity`; native presentation adapts that projection
without a transcript reader, provider registry or account association. Session
identity includes source and identity kind as well as ID. Supplied parent/actor
relationships govern grouping; names, working directories and account labels do
not establish those relationships.

Pair action starts, polls and finishes only by supplied action identity within
the same actor/session. Consecutive reads/searches may be collapsed, with failures,
input requests, gaps and uncertain actor/turn boundaries remaining visible.
Preserve source order. Missing original timestamps display the observation time
as an observation, not as execution time. A command's exit code does not establish
task completion or a test-suite result. Agent reports remain labelled reports.

The manual Apple topic action passes only versioned, preselected descriptors
(`id`, `kind`, `label`) to an owned Swift helper. Session identity, timestamps,
results and raw progress text stay out of that private helper request. The
bounds are 32 descriptors, 96 runes per label, 32 KiB stdin and 8 KiB stdout.
Accept a single strict response with a short topic and unique evidence IDs from
the submitted descriptors. Fixed helper-availability reasons are separate from
generated text. Reject malformed replies, including a topic that contains a
generated action ordinal.

Use one synchronous bounded executor at the runner boundary. The preview owns
one in-flight manual request, cancellation/generation checks and the last input
fingerprint/result. Session/input changes cancel and invalidate old output;
unchanged successful requests reuse the last result; errors and unavailability
remain manually retryable. The preview has no resident scheduler or cloud
fallback. The signed app bundles the helper when built with
Apple SDK 26 or newer. The fictional view verifies the owned bundled executable
against the build digest on each request. A missing helper or unavailable Apple
model leaves the observed timeline usable. The development preview also accepts
an explicit helper path. The bundled helper follows the application's English
or Japanese language selection. The helper uses installed Apple tooling and the
normal CLI dependency graph remains unchanged.

### Original progress trial

The isolated manual original-progress window follows
[One-shot original progress display](../docs/SECURITY.md#one-shot-original-progress-display).
It keeps agent-authored reports visually separate from observed tool records and
labels their outcomes unverified. Show the latest report in the compact view and
allow the remaining reports and full text to expand on demand. Preserve literal
text and negation; a report is not evidence of execution or completion.

Its entry owns one read and one transient window, with no model helper or refresh
action or account/session switching control. A hidden or closed window disposes
that lifetime; any future integration must also dispose it before switching, as
required by the linked security contract. Keep unavailable and zero-report states explicit; neither causes a second read. The production
current-record window and resident collection remain separate.

### Current-caller tool records

The resident overview action and standalone `--activity-current` open a separate
window and resolve its caller before its first read. The macOS management entry
captures and validates the inherited identity and declared store path at launch
with a Herdr caller and CLI connection. It first opens the store on an explicit
saved-activity action in that caller's list row or session detail. The list
action is a separate control beside the inspection row. Both open the same
activity view, whose Back action leads to the corresponding session detail.
These views follow the same
[Current Codex saved-event trial](../docs/SECURITY.md#current-codex-saved-event-trial)
and reuse its controller. The inherited `CODEX_SESSION_ID` and `CODEX_THREAD_ID`
must both be present and equal. Account selection and ordinary management
navigation do not open the store or read activity records.
The managed list and detail offer the same explicit action for a fresh exact
thread match when the captured caller store matches the CLI's declared default
Codex home. The list action opens the activity directly, and Back leads to the
matching detail. Managed status and saved work retain their respective sources.
An expired or replaced observation closes the attached view and invalidates
its action. The managed path uses only the neutral saved-record projection.
The separate window reacquires on activation, every 15 seconds while focused,
and on manual refresh. Automatic updates pause during work-name generation and
while a generated label is shown. Resume updates clears the label, refreshes the
records and restores automatic updates while the window has focus. Blur stops
the timer. Hide, minimize and close dispose the source. The management entry
refreshes explicitly. Coalesce concurrent reads through publication.
The [refresh handoff decision](../docs/ROADMAP.md#approval--current-record-refresh-handoff-2026-11-18)
governs replacement reads. Keep the previous projection and working location
visible with an explicit previous-records/refreshing status until publication.
Resolve selected details by the validated source-record key against each new
projection; a missing key closes the detail and focuses Refresh. Retain numeric
scroll offsets, without promising pixel anchoring after leading records expire.
An unavailable replacement clears retained records, selection and working location.
If the reader rejects its binding, disable Refresh in that view. Focus the
return action in a resident or inline view and the context disclosure in a
standalone window. A new explicit open verifies the source in a fresh lifetime.

The observed caller is the app's inherited launching Codex context, independently
of the selected quota account or whichever agent is currently focused. Missing
context opens an unavailable view without discovery or fallback. A repeated
explicit open focuses the existing visible activity window. Hide, close, return
to the overview and app quit dispose its controller/source and clear retained
records and working location; reopening creates a fresh lifetime. Return preserves
the overview's account, filter and scroll and restores its activity action focus.
Before Apply, dispose and drain the activity view along with the existing reads.
New activity opens stay blocked throughout switch drain and execution; this entry
does not bypass the manual-read guard. The standalone entry remains available.

Tool request and response records are neutral observations with fixed operation
categories. They have no command phase or result. A response does not become a
finished command, test result or completed task. Unknown/code-mode contents stay
unclassified. Pairing a validated call reference may transfer only its fixed
category to a response; references do not leave the source boundary. Source
timestamps label record time, separately from collection time. Exclude these
records from the existing action-only model descriptors.
In a paginated Codex rollout, a same-thread structured `FileChange` completion
can also supply a neutral edit record. Keep one per item ID and prefer a prior
direct edit request. File paths, contents and outcome are outside this projection.
A same-thread structured `CommandExecution` completion with a matching status
and exit code shows the recorded command result under Commands. Keep one
outcome per item ID. A process exit does not identify the command or establish
a test result.
A same-thread structured `SubAgentActivity` item appears under agent coordination
as a lifecycle notice, distinct from the tool call and response. Show recorded
starts, interactions, interruptions and completion notices in source order.
Completion describes the notice Codex recorded. Each row shows its recorded
time and the common coverage warning remains visible.
The [local work-name trial](../docs/ROADMAP.md#approval--current-codex-local-work-name-2026-11-22)
uses the same bounded projection in the dedicated current-caller window and
in saved activity explicitly opened from the verified Herdr caller.
The user selects the generation action. The [bundled Apple helper](#first-activity-slice)
receives bounded descriptors under the
[saved-event input and lifetime rules](../docs/SECURITY.md#current-codex-saved-event-trial).
Use explicit file targets from recognized tool requests. Missing targets leave
the category available. If every descriptor contains only its operation
category, explain that the work subject is unknown without starting a model
request. Prefix a verified file whose name matches its operation category with
`./` in the descriptor so it remains distinguishable. Place the generated label
under the working-location heading and retain its AI attribution in record
details. Place the generation control with the working location in the records
overview. Explain a missing helper in the record information disclosure and
show model or language availability beside a requested generation. Keep
observed records and outcomes separate.
While generation runs, offer a keyboard-accessible cancel control beside its
status. Cancel discards any late result and returns focus to the generation
action. Leave the loaded timeline available.
When a saved-record read succeeds without a usable task subject, distinguish
an empty tool list from records whose subject is unknown. If refresh removes the focused action,
move focus to the record information control. Include the reason in that
control's accessible description.
Saved-record timestamps use the device's local clock. Short timestamps include
the date when it differs from the observation date.

Observed records show the fixed current-session name, category, record kind,
permitted times, explicit command exit codes and working-location metadata.
Classify exact supported tool names in either qualified form or the separate
`namespace` and `name` fields used by Codex. An unrecognized namespace leaves
the request in the remaining-record group.
Keep raw tool names, saved-event source paths,
session/call identifiers, arguments, output and unprojected metadata private.
Group current activity records behind one disclosure without asserting semantic work
boundaries. In the collapsed view, the last supported record in source order
opens directly. The detail header's Back action and Escape return to the
record list and restore focus to the originating card or row. The view counts
records by reading/search, editing, commands, agent coordination and remaining
records (unclassified code and other tools). Commands include structured
outcomes. Agent coordination includes lifecycle notices. Selecting a count
filters the list and keeps gaps and failures visible. Closing that list with the
disclosure or Escape restores focus to the count that opened it. If an update
removes a focused count, focus moves to the disclosure or Refresh. A record with no original time
has an unknown time. Counts describe records in the loaded range. The full list
keeps source order and gives consecutive neutral records of the same supported
category a shared heading. Outcomes stand on their own. Each record remains
directly openable. Gaps and unclassified records interrupt a group. When the helper is
unavailable in the app, show a compact missing-theme label beside the
working-location heading. Keep the full context
explanation in the information disclosure and observation gaps visible when
collapsed.
Real-record details show the restricted projection. Authentication remains
unknown. Command outcomes require an explicit structured exit code. Missing or
failed reads never show fictional data or relabel a retained record as fresh.

Keep source acquisition in a source-specific module and the event projection
free of I/O. Use read-only, current-UID checks, strict no-symlink opens and
before/after directory/file binding validation. On macOS the standard-library
open can use the SDK's `O_NOFOLLOW_ANY` flag; an unsupported flag fails closed.
Do not substitute `os.Root` containment for strict nofollow or add an open
fallback. Other platforms remain unavailable until equivalent checks exist.
Bound enumeration, header, tail and individual records. Select the latest
complete records within the bounded tail, preserving their source order. Apply
the [saved-event retention limits](../docs/SECURITY.md#current-codex-saved-event-trial).
Cap, malformed, oversized, unsupported and truncated input remain incomplete
evidence.

The indexed macOS trial is selected at bundle build time. The app checks
the bundled helper against the signed helper digest linked into the executable.
For each acquisition, it checks the declared index and sidecars and asks one
bounded read-only SQLite connection for the exact supplied thread. It compares
the path and SQLite data version before and after projecting the rollout.
A detected pathname identity change or failed helper leaves the indexed
source unavailable.
The published view describes an observation during acquisition. A commit after
the last sample can appear on a later observation.

Bind the initially verified source once. Revalidate that binding on refresh;
ordinary same-file append or unrelated directory entries do not change its binding.
Rotation, shrink or ambiguity stops that source without selecting a replacement.
Close cancels work, invalidates callbacks, drains the owned read without waiting
for UI publication, and clears source records, selected details and file handles.

#### Current-session working location

The [recorded decision](../docs/ROADMAP.md#approval--current-session-working-location-2026-11-18)
owns this display. Obtain `cwd` only from the selected source's
identity-verified first session metadata. A valid absolute directory string may
supply a short working-location name in the list and its path in the restricted
detail view. Make the basename the prominent heading, including when no tool
records are available. Put it before the latest saved record. Keep the
launching-session scope and record count visible. Put the availability of
project and theme, work purpose, boundaries, login and outcomes in the
contextual help beside the heading or status. Include the working-location
label in the parent record disclosure's accessibility description.
Do not treat the basename as verified project identity, a source
selection key, an account association or evidence of the current theme.
Missing or invalid metadata leaves the location unknown.

Do not resolve or inspect the reported directory, traverse its parents or read
project files. Keep the location only in the open view's normalized in-memory
state, clear it with replaced or unavailable readings, and discard it on close.
Never log or persist it or pass it to a model. The location display adds no
source fallback or background collection. The separate
[local work-name trial](#current-caller-tool-records) uses the location only to
compare it with the user's project root before including relative file targets.
