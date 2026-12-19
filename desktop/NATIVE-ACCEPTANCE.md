# kagikae Desktop: Native acceptance

Driving the demo with MyGo Automation and repeating a native visual review. Part of [kagikae Desktop](README.md).

### Drive the demo with MyGo Automation

On macOS, build both test executables from this module so they use the same MyGo
version. The `e2e` build tag enables Automation in a developer build.

```sh
qa_dir=$(mktemp -d /tmp/kagikae-ui.XXXXXXXX)
go build -mod=readonly -tags e2e -o "$qa_dir/kagikae" .
go build -mod=readonly -o "$qa_dir/mygo-automation" github.com/egoist/mygo/plugins/automation/cmd/mygo-automation
mkdir "$qa_dir/home"
printf '%s\n' "$qa_dir"
env -i PATH=/usr/bin:/bin HOME="$qa_dir/home" \
  KAE_LANG=en MYGO_AUTOMATION="$qa_dir/ui.sock" "$qa_dir/kagikae" --window
```

In another terminal, set `qa_dir` to the printed directory. Connect only to
this demo socket. Use the control reference shown in the snapshot.

```sh
export MYGO_AUTOMATION_SESSION=kagikae-ui
HOME="$qa_dir/home" "$qa_dir/mygo-automation" open --socket "$qa_dir/ui.sock"
HOME="$qa_dir/home" "$qa_dir/mygo-automation" snapshot -i
```

Replace `@eN` with the **Command palette** button's reference, then open and
dismiss the palette.

```sh
HOME="$qa_dir/home" "$qa_dir/mygo-automation" press @eN --settle
HOME="$qa_dir/home" "$qa_dir/mygo-automation" key Escape --settle
```

Verify that the palette closes, then close the demo window. The Automation
client uses the app's accessibility tree.
Keep the physical menu-bar lifecycle and spoken VoiceOver in the
native acceptance checks.
[MyGo v0.11.1 Automation](https://github.com/egoist/mygo/blob/v0.11.1/docs/plugins/automation.md)

### Repeat a native visual review

1. Read [Visual hierarchy across screens](DESIGN.md#visual-hierarchy-across-screens)
   and name the issue and the affected surfaces. Capture the current result
   and the candidate with the same fixture, window size, language, text scale
   and backdrop. Record the revision and appearance alongside each capture.
2. Use the offline render examples in [ACCOUNTS.md](ACCOUNTS.md#cli-connection-and-collection) to compare alignment and density.
   For materials, launch the unpackaged development binary without
   `--kae-binary` or `--window`, with temporary HOME and XDG roots.
   Use the shared Go caches for the build. Open Overview and Settings.
   Change **Appearance** and **Window background** there
   and verify that the open windows update. Compare Light and Dark for
   Opaque, Frosted glass and Clear glass, and confirm that Dark glass keeps
   white text in either appearance. Use both light and dark backdrops.
   A per-window capture can omit desktop composition. Use the visible
   macOS window to judge the blur and how much of the backdrop shows through.
3. Exercise the changed surface. In Overview, compare a selected account,
   a long name and a row with missing or stale readings. Open and dismiss
   account detail, check hover and keyboard focus, and confirm that rows
   and controls stay in place. In Management, check the title, sidebar
   and grouped settings at regular and narrow widths. Include Reduce
   Transparency and Increase Contrast when changing materials or color.
   The [filter contrast test](internal/overview/appearance_test.go)
   checks the theme's text and selection colors separately from compositing.
4. Compare the captures against the stated issue and keep the smallest
   change that resolves it. Close the demo windows and quit the demo
   menu-bar instance. Run the development checks in [BUILD.md](BUILD.md#development-and-preview-windows) and the
   [repository gate](../docs/VALIDATION.md#standard-suite) for code changes.
