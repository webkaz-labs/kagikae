package overview

import (
	"context"
	json "encoding/json/v2"
	"fmt"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const pinCreateDigest = "9f0c5e1b2a7d4c3e8f6a1b0d9c2e7f4a5b3c8d1e6f0a9b2c7d4e1f8a3b6c5d02"

// pinCreatePreviewJSON is a first binding preview of directory to side,
// shaped as docs/CLI.md's example. above adds a bound folder above whose
// codex binding stays and whose GH_TOKEN it keeps setting.
func pinCreatePreviewJSON(directory, mode string, above bool) string {
	now := `{"source":"home"}`
	kept, governing, keptEnv := "", "", "[]"
	if above {
		now = `{"source":"binding","directory":"/fixture/code","account":"main"}`
		kept = `,{"tool":"codex","result":"kept_above","now":` + now + `,"after":` + now + `}`
		governing = `,"governing_binding":{"directory":"/fixture/code","profile":"main","mode":"shared","accounts":{"claude":"main","codex":"main"}}`
		keptEnv = `[{"name":"GH_TOKEN","directory":"/fixture/code"}]`
	}
	return fmt.Sprintf(`{"schema_version":1,"ok":true,"dry_run":true,"directory":%[1]q,"profile":"side","mode":%[2]q,`+
		`"tools":[{"tool":"claude","account":"side","result":"bind","store":"new","now":%[3]s,"after":{"source":"binding","directory":%[1]q,"account":"side"}}%[4]s]%[5]s,`+
		`"companion_env":["GIT_CONFIG_GLOBAL"],"companion_env_kept":%[6]s,`+
		`"writes":[{"path":"/fixture/data/isolation/1f2e/dir","kind":"record"},{"path":"/fixture/data/isolation/1f2e/claude/shared","kind":"store"},`+
		`{"path":"/fixture/data/credstore/claude/side","kind":"credential_store"},{"path":%[7]q,"kind":"fragment"},{"path":%[8]q,"kind":"store_link"}],`+
		`"git_exclude":{"state":"will_record","file":"/fixture/repo/.git/info/exclude"},"review_digest":%[9]q}`,
		directory, mode, now, kept, governing, keptEnv, directory+"/.config/mise/conf.d/kagikae.toml", directory+"/.config/claude", pinCreateDigest)
}

func TestDecodePinCreatePreview(t *testing.T) {
	request := pinCreateRequest{directory: "/fixture/side-project", profile: "side", mode: "shared"}
	valid := pinCreatePreviewJSON(request.directory, "shared", true)
	plan, ok := decodePinCreatePreview([]byte(valid), request)
	if !ok || plan.directory != request.directory || len(plan.tools) != 2 || plan.tools[1].result != pinCreateKeptAbove ||
		plan.above == nil || plan.above.directory != "/fixture/code" || len(plan.companionKept) != 1 || plan.gitFile == "" ||
		plan.digest != pinCreateDigest || len(plan.writes) != 5 {
		t.Fatalf("valid preview: %+v %v", plan, ok)
	}
	if _, ok := decodePinCreatePreview([]byte(pinCreatePreviewJSON(request.directory, "shared", false)), request); !ok {
		t.Fatal("a preview with nothing above was refused")
	}
	for name, raw := range map[string]string{
		"another profile":            strings.Replace(valid, `"profile":"side","mode"`, `"profile":"main","mode"`, 1),
		"another mode":               strings.Replace(valid, `"mode":"shared","tools"`, `"mode":"isolated","tools"`, 1),
		"another folder":             strings.ReplaceAll(valid, request.directory, "/fixture/elsewhere"),
		"short digest":               strings.Replace(valid, pinCreateDigest, "abc", 1),
		"unknown member":             strings.Replace(valid, `"ok":true`, `"ok":true,"extra":1`, 1),
		"kept above with an account": strings.Replace(valid, `"tool":"codex","result"`, `"tool":"codex","account":"main","result"`, 1),
		"bound elsewhere":            strings.Replace(valid, `"after":{"source":"binding","directory":"/fixture/side-project"`, `"after":{"source":"binding","directory":"/fixture/code"`, 1),
		"bind without a store":       strings.Replace(valid, `"store":"new",`, "", 1),
		"unknown result":             strings.Replace(valid, `"result":"bind"`, `"result":"replace"`, 1),
		"exclude file missing":       strings.Replace(valid, `,"file":"/fixture/repo/.git/info/exclude"`, "", 1),
		"unknown write kind":         strings.Replace(valid, `"kind":"record"`, `"kind":"config"`, 1),
		"relative write":             strings.Replace(valid, `"path":"/fixture/data/credstore/claude/side"`, `"path":"credstore"`, 1),
		"flag-like account":          strings.Replace(valid, `"account":"side","result"`, `"account":"-x","result"`, 1),
		"duplicate tool":             strings.Replace(valid, `"tool":"codex","result"`, `"tool":"claude","result"`, 1),
		"null tools":                 nullMember(valid, "tools"),
		"null companion_env":         nullMember(valid, "companion_env"),
		"null companion_env_kept":    nullMember(valid, "companion_env_kept"),
		"null writes":                nullMember(valid, "writes"),
	} {
		if _, ok := decodePinCreatePreview([]byte(raw), request); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPreviewPinCreateRunsTheProfileForm(t *testing.T) {
	var calls []string
	exit := 0
	reader, err := NewReader("/fixture/kae", func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		calls = append(calls, request.Dir+" "+strings.Join(request.Args, " "))
		if exit != 0 {
			return runner.ReadResult{ExitCode: exit}, errRead
		}
		return runner.ReadResult{Stdout: []byte(pinCreatePreviewJSON(request.Dir, "isolated", false))}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	request := pinCreateRequest{directory: "/fixture/side-project", profile: "side", mode: "isolated"}
	if plan, problem := reader.previewPinCreate(context.Background(), request); problem != "" || plan.mode != "isolated" ||
		calls[0] != "/fixture/side-project pin --dry-run --json -i side" {
		t.Fatalf("preview: %q %+v %q", problem, plan, calls)
	}
	for _, flagLike := range []string{"-s", "--yes"} {
		calls = nil
		if _, problem := reader.previewPinCreate(context.Background(), pinCreateRequest{directory: "/fixture/a", profile: flagLike, mode: "shared"}); problem == "" || len(calls) != 0 {
			t.Fatal("a flag-like profile reached the CLI", flagLike)
		}
	}
	for code, want := range map[int]string{64: pinCreateNeedsNewerCLI, 7: pinCreateProfileMissing, 10: pinCreateCannotBind, 1: pinCreateCheckFailed} {
		exit = code
		if _, problem := reader.previewPinCreate(context.Background(), request); problem != want {
			t.Errorf("exit %d: %q, want %q", code, problem, want)
		}
	}
}

func TestDecodePinCreateApply(t *testing.T) {
	plan := pinCreatePlan{
		directory: "/fixture/side-project", profile: "side", mode: "shared", digest: pinCreateDigest,
		tools: []pinCreateTool{{tool: "claude", account: "side", result: pinCreateBind}, {tool: "codex", result: pinCreateKeptAbove}},
	}
	scope := `"directory":"/fixture/side-project","profile":"side","mode":"shared"`
	applied := `{"schema_version":1,"ok":true,"outcome":"applied",` + scope + `,"binding":{"profile":"side","mode":"shared","accounts":{"claude":"side"}},"git_exclude":"recorded"}`
	refused := func(code string) string {
		return `{"schema_version":1,"ok":false,"outcome":"refused",` + scope + `,"error_code":"` + code + `","message":"directory binding plan changed; preview again"}`
	}
	for _, tc := range []struct {
		name, raw      string
		exit           int
		state, reason  string
		gitExcludeWant string
	}{
		{"applied", applied, 0, pinCreateOutcomeApplied, "", "recorded"},
		{"applied with another profile", strings.Replace(applied, `"binding":{"profile":"side"`, `"binding":{"profile":"main"`, 1), 0, pinCreateOutcomeIndeterminate, "", ""},
		{"applied without the bound account", strings.Replace(applied, `{"claude":"side"}`, `{"claude":"main"}`, 1), 0, pinCreateOutcomeIndeterminate, "", ""},
		{"applied with an unknown exclude", strings.Replace(applied, `"recorded"`, `"maybe"`, 1), 0, pinCreateOutcomeIndeterminate, "", ""},
		{"applied with a failing exit", applied, 1, pinCreateOutcomeIndeterminate, "", ""},
		{"applied elsewhere", strings.Replace(applied, "/fixture/side-project", "/fixture/other", 1), 0, pinCreateOutcomeIndeterminate, "", ""},
		{"refused as changed", refused("unsafe_refused"), 10, pinCreateOutcomeRefused, pinCreateRefusedChanged, ""},
		{"refused as busy", refused("lock_busy"), 4, pinCreateOutcomeRefused, pinCreateRefusedClaudeBusy, ""},
		{"refused for a missing profile", refused("not_found"), 7, pinCreateOutcomeRefused, pinCreateProfileMissing, ""},
		{"refused before any scope", `{"schema_version":1,"ok":false,"outcome":"refused","error_code":"usage","message":"invalid binding review digest"}`, 64, pinCreateOutcomeRefused, pinCreateRefusedOther, ""},
		{"refused for another folder", strings.ReplaceAll(refused("unsafe_refused"), "/fixture/side-project", "/fixture/other"), 10, pinCreateOutcomeIndeterminate, "", ""},
		{"refused with a zero exit", refused("unsafe_refused"), 0, pinCreateOutcomeIndeterminate, "", ""},
		{"refused with an unknown code", refused("odd"), 10, pinCreateOutcomeIndeterminate, "", ""},
		{"not bound", strings.Replace(refused("permission"), "refused", "not_bound", 1), 9, pinCreateOutcomeNotBound, "", ""},
		{"not bound before any scope", `{"schema_version":1,"ok":false,"outcome":"not_bound","error_code":"error","message":"stopped"}`, 1, pinCreateOutcomeIndeterminate, "", ""},
		{"indeterminate", `{"schema_version":1,"ok":false,"outcome":"indeterminate",` + scope + `,"error_code":"error","message":"read the binding"}`, 1, pinCreateOutcomeIndeterminate, "", ""},
		{"not a report", "kae: something went wrong", 1, pinCreateOutcomeIndeterminate, "", ""},
	} {
		state, reason, exclude := decodePinCreateApply(runner.ReadResult{Stdout: []byte(tc.raw), ExitCode: tc.exit}, plan)
		if state != tc.state || reason != tc.reason || exclude != tc.gitExcludeWant {
			t.Errorf("%s: %q %q %q", tc.name, state, reason, exclude)
		}
	}
	plan.tools = []pinCreateTool{{tool: "claude", result: pinCreateKeptAbove}, {tool: "codex", account: "side", result: pinCreateBind}}
	if _, reason, _ := decodePinCreateApply(runner.ReadResult{Stdout: []byte(refused("lock_busy")), ExitCode: 4}, plan); reason != pinCreateRefusedBusy {
		t.Errorf("a busy bind without claude: %q", reason)
	}
}

// nullMember replaces the array value of the top-level member name with null.
func nullMember(raw, name string) string {
	var report map[string]any
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		panic(err)
	}
	report[name] = nil
	out, err := json.Marshal(report)
	if err != nil {
		panic(err)
	}
	return string(out)
}
