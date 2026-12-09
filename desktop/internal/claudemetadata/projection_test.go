package claudemetadata

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

var observed = time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)

const (
	background        = `{"kind":"background","id":"main","state":"working"}`
	backgroundProcess = `{"kind":"background","pid":42,"cwd":"/code/main-app","startedAt":1794960000000,"status":"idle"}`
	interactive       = `{"kind":"interactive","pid":42,"startedAt":1794960000000,"status":"idle"}`
)

func projectOK(t *testing.T, input string) Report {
	t.Helper()
	r, err := Project([]byte(input), observed)
	if err != nil {
		t.Fatalf("valid synthetic input rejected: %v", err)
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal("output serialization failed")
	}
	for _, forbidden := range []string{"CANARY", `"pid"`, `"claimed_process":`} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatal("output leaked dropped content")
		}
	}
	if r.Source != "claude_cli_agents" || r.Scope != "unverified_config_root" || r.ActualAuth != "unknown" || !r.ObservedAt.Equal(observed) {
		t.Fatal("provenance or unknown-auth boundary changed")
	}
	return r
}

func TestJobWithoutProcessDoesNotReportProcessStatus(t *testing.T) {
	row := projectOK(t, `[{"kind":"background","id":"main","state":"done","status":"busy"}]`).Rows[0]
	if row.JobState != "done" || row.ProcessStatus != "unknown" || row.WaitingFor != "" {
		t.Fatal("job-only row exposed a process state", row)
	}
}

func TestRepresentativeFixtures(t *testing.T) {
	fixtures := []struct{ name, input string }{
		{"background_process_without_job", `[` + backgroundProcess + `]`},
		{"background_process_mixed_with_job", `[` + backgroundProcess + `,` + background + `]`},
		{"background_process_ignores_state", `[{"kind":"background","pid":42,"startedAt":1794960000000,"state":"done","status":"idle"}]`},
		{"background_working_no_pid", `[` + background + `]`},
		{"background_blocked_no_pid", `[{"kind":"background","id":"side","state":"blocked","startedAt":1794960000000}]`},
		{"done_and_busy", `[{"kind":"background","id":"main","state":"done","pid":42,"startedAt":1794960000000,"status":"busy","cwd":"/code/main-app"}]`},
		{"interactive_idle_without_job", `[` + interactive + `]`},
		{"interactive_waiting", `[{"kind":"interactive","pid":43,"startedAt":1794960000000,"status":"waiting","waitingFor":"permission prompt","sessionId":"00000000-0000-4000-8000-000000000001","cwd":"/code/side-project"}]`},
		{"unknown_content", `[{"kind":"background","id":"side","state":"CANARY_state","status":"CANARY_status","name":"CANARY_name","actualAuth":"CANARY_auth","accessToken":"CANARY_token","intent":"CANARY_intent","summary":"CANARY_summary","transcript":{"payload":"CANARY_payload"},"extra":"CANARY_\uD83D\uDE00"}]`},
		{"empty", `[]`},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			r := projectOK(t, fixture.input)
			output, _ := json.Marshal(r)
			t.Logf("REPRESENTATIVE %s %s", fixture.name, output)
			if len(r.Rows) == 0 {
				if r.Rows == nil || r.Truncated || r.State != "available" {
					t.Fatal("empty result must remain available and []")
				}
				return
			}
			row := r.Rows[0]
			if strings.HasPrefix(fixture.name, "background_process_") {
				if row.Kind != "background" || row.IdentityKind != "claimed_process" || row.JobID != "" || row.JobState != "" || row.StartedAt != observed || row.ProcessStatus != "idle" {
					t.Fatal("background process was rejected or gained invented job metadata")
				}
				if fixture.name == "background_process_mixed_with_job" && (len(r.Rows) != 2 || r.Rows[1].IdentityKind != "job" || r.Rows[1].JobID != "main" || r.Rows[1].JobState != "working") {
					t.Fatal("background process discarded or changed another valid source row")
				}
			}
			if fixture.name == "done_and_busy" && (row.JobState != "done" || row.ProcessStatus != "busy") {
				t.Fatal("job and process states were collapsed")
			}
			if fixture.name == "interactive_idle_without_job" && (row.IdentityKind != "claimed_process" || row.JobID != "" || row.JobState != "" || row.StartedAt != observed) {
				t.Fatal("interactive row invented a job")
			}
			if strings.HasSuffix(fixture.name, "no_pid") && (row.IdentityKind != "job" || row.ProcessStatus != "unknown") {
				t.Fatal("job state invented a process")
			}
			if fixture.name == "background_blocked_no_pid" && row.StartedAt != observed {
				t.Fatal("a job start was discarded when no process was reported")
			}
		})
	}
}

func TestJobAndProcessStatesStaySeparate(t *testing.T) {
	for stateIndex, state := range []string{"working", "blocked", "done", "failed", "stopped", "CANARY_future", ""} {
		for statusIndex, status := range []string{"busy", "waiting", "idle", "CANARY_future", ""} {
			t.Run(fmt.Sprintf("state_%d_status_%d", stateIndex, statusIndex), func(t *testing.T) {
				input := fmt.Sprintf(`[{"kind":"background","id":"main","state":%q,"pid":42,"startedAt":1794960000000,"status":%q,"waitingFor":"input needed"}]`, state, status)
				row := projectOK(t, input).Rows[0]
				wantState, wantStatus := state, status
				if state == "CANARY_future" || state == "" {
					wantState = "unknown"
				}
				if status == "CANARY_future" || status == "" {
					wantStatus = "unknown"
				}
				if row.JobState != wantState || row.ProcessStatus != wantStatus || row.StartedAt != observed {
					t.Fatal("independent source states were changed")
				}
				if status == "waiting" && row.WaitingFor != "input needed" || status != "waiting" && row.WaitingFor != "" {
					t.Fatal("waiting reason escaped waiting status")
				}
			})
		}
		input := fmt.Sprintf(`[{"kind":"background","id":"side","state":%q}]`, state)
		if row := projectOK(t, input).Rows[0]; !row.StartedAt.IsZero() || row.ProcessStatus != "unknown" {
			t.Fatal("background state implied a live process")
		}
	}
	for _, status := range []string{"busy", "waiting", "idle", "CANARY_future", ""} {
		input := fmt.Sprintf(`[{"kind":"interactive","pid":42,"startedAt":1794960000000,"status":%q,"id":"side","state":"done"}]`, status)
		if row := projectOK(t, input).Rows[0]; row.JobID != "" || row.JobState != "" || row.IdentityKind != "claimed_process" {
			t.Fatal("interactive source metadata invented a job identity")
		}
	}
}

func TestWaitingReasons(t *testing.T) {
	for _, reason := range []string{"permission prompt", "input needed", "sandbox request", "worker request", "dialog open", "CANARY_secret", ""} {
		input := fmt.Sprintf(`[{"kind":"interactive","pid":42,"startedAt":1794960000000,"status":"waiting","waitingFor":%q}]`, reason)
		want := reason
		if reason == "CANARY_secret" || reason == "" {
			want = "unknown"
		}
		if row := projectOK(t, input).Rows[0]; row.WaitingFor != want {
			t.Fatal("waiting reason allowlist changed")
		}
	}
}

func TestIdentityAndMetadata(t *testing.T) {
	input := `[{"kind":"background","id":"main","sessionId":"side"},{"kind":"interactive","pid":42,"startedAt":1794960000000,"sessionId":"side"},{"kind":"interactive","pid":42,"startedAt":1794960000001}]`
	r := projectOK(t, input)
	if len(r.Rows) != 3 || r.Rows[0].JobID != "main" || r.Rows[1].SessionID != "side" || r.Rows[2].StartedAt != observed.Add(time.Millisecond) {
		t.Fatal("session metadata was used as identity or PID reuse lost start time")
	}
	if r.Rows[0].CWDState != "unknown" || r.Rows[0].CWD != "" || r.Rows[0].JobState != "unknown" {
		t.Fatal("missing optional metadata gained a fallback")
	}
	for _, cwd := range []string{"/", "/code/side-project", "/code/日本語", "/" + strings.Repeat("a", 4095)} {
		input := `[{"kind":"background","id":"main","cwd":` + mustJSON(t, cwd) + `}]`
		if row := projectOK(t, input).Rows[0]; row.CWD != cwd || row.CWDState != "provider_reported" {
			t.Fatal("valid CWD was changed or resolved")
		}
	}
	for _, id := range []string{"main", "side._-09", strings.Repeat("a", 128)} {
		projectOK(t, `[{"kind":"background","id":`+mustJSON(t, id)+`,"sessionId":`+mustJSON(t, id)+`}]`)
	}
}

func TestRejectsUnsafeInputWithoutRawDiagnostics(t *testing.T) {
	cases := map[string]string{
		"null_root": `null`, "object_root": `{}`, "string_root": `"CANARY"`, "null_row": `[null]`, "array_row": `[[]]`,
		"malformed": `[{"CANARY":`, "trailing": `[] {"CANARY":1}`, "missing_kind": `[{"id":"main"}]`,
		"invalid_kind": `[{"kind":"CANARY"}]`, "kind_type": `[{"kind":1}]`, "kind_null": `[{"kind":null}]`,
		"missing_identity": `[{"kind":"background"}]`, "missing_pid": `[{"kind":"interactive","startedAt":1}]`,
		"missing_start": `[{"kind":"interactive","pid":42}]`, "background_pid_without_start": `[{"kind":"background","id":"main","pid":42}]`,
		"duplicate_known":                      `[{"kind":"background","id":"main","id":"side"}]`,
		"escaped_duplicate":                    `[{"kind":"background","id":"main","\u0069d":"side"}]`,
		"duplicate_unknown":                    `[{"kind":"background","id":"main","x":{"CANARY":1,"CANARY":2}}]`,
		"duplicate_job":                        `[` + background + `,` + background + `]`,
		"background_process_missing_start":     `[{"kind":"background","pid":42}]`,
		"background_process_missing_pid":       `[{"kind":"background","startedAt":1794960000000}]`,
		"background_process_empty_id":          `[{"kind":"background","id":"","pid":42,"startedAt":1794960000000}]`,
		"background_process_unsafe_id":         `[{"kind":"background","id":"main/side","pid":42,"startedAt":1794960000000}]`,
		"background_process_null_id":           `[{"kind":"background","id":null,"pid":42,"startedAt":1794960000000}]`,
		"duplicate_jobless_background_process": `[` + backgroundProcess + `,` + backgroundProcess + `]`,
		"duplicate_jobless_cross_kind_process": `[` + backgroundProcess + `,` + interactive + `]`,
		"duplicate_process":                    `[` + interactive + `,` + interactive + `]`,
		"timestamp_outside_rfc3339":            `[{"kind":"interactive","pid":42,"startedAt":253402300800000}]`,
		"duplicate_cross_kind_process":         `[` + interactive + `,{"kind":"background","id":"side","pid":42,"startedAt":1794960000000}]`,
		"bad_surrogate":                        `[{"kind":"background","id":"main","name":"CANARY_\uD800"}]`,
		"bad_utf8":                             `[{"kind":"background","id":"main","name":"` + string([]byte{255}) + `"}]`,
	}
	for _, key := range []string{"state", "status", "waitingFor", "sessionId", "cwd", "id"} {
		for index, value := range []string{`null`, `123`, `true`, `[]`, `{}`} {
			input := `[{"kind":"background","id":"main","` + key + `":` + value + `}]`
			if key == "id" {
				input = `[{"kind":"background","id":` + value + `}]`
			}
			cases[fmt.Sprintf("%s_type_%d", key, index)] = input
		}
	}
	for _, key := range []string{"pid", "startedAt"} {
		for index, value := range []string{`null`, `0`, `-1`, `1.2`, `1e3`, `"42"`, `9223372036854775808`, `true`} {
			input := `[{"kind":"interactive","pid":42,"startedAt":1}]`
			if key == "pid" {
				input = strings.Replace(input, `"pid":42`, `"pid":`+value, 1)
			} else {
				input = strings.Replace(input, `"startedAt":1`, `"startedAt":`+value, 1)
			}
			cases[fmt.Sprintf("%s_value_%d", key, index)] = input
		}
	}
	for index, id := range []string{"", "CANARY space", "CANARY/side", "主", strings.Repeat("a", 129)} {
		cases[fmt.Sprintf("unsafe_id_%d", index)] = `[{"kind":"background","id":` + mustJSON(t, id) + `}]`
		cases[fmt.Sprintf("unsafe_session_%d", index)] = `[{"kind":"background","id":"main","sessionId":` + mustJSON(t, id) + `}]`
	}
	for index, cwd := range []string{"", "relative", "/code/../side-project", "/code//side-project", "/code/side-project/", "/code/\nCANARY", "/code/" + string(rune(0x7f)), "/code/\u202Eproject", "/code/\u2028project", "/" + strings.Repeat("a", 4096)} {
		cases[fmt.Sprintf("cwd_%d", index)] = `[{"kind":"background","id":"main","cwd":` + mustJSON(t, cwd) + `}]`
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) { reject(t, []byte(input), observed) })
	}
	reject(t, []byte(`[]`), time.Time{})
}

func TestBoundsAndTruncation(t *testing.T) {
	base := `[{"kind":"background","id":"main","name":""}]`
	limit := strings.Replace(base, `"name":""`, `"name":"`+strings.Repeat("a", MaxInputBytes-len(base))+`"`, 1)
	if len(limit) != MaxInputBytes {
		t.Fatal("bad boundary fixture")
	}
	projectOK(t, limit)
	reject(t, []byte(limit+" "), observed)
	for _, count := range []int{62, 63} {
		input := `[{"kind":"background","id":"main","x":` + strings.Repeat("[", count) + `0` + strings.Repeat("]", count) + `}]`
		if count == 62 {
			projectOK(t, input)
		} else {
			reject(t, []byte(input), observed)
		}
	}
	for _, count := range []int{32, 33} {
		inputs := make([]string, count)
		for i := range inputs {
			inputs[i] = fmt.Sprintf(`{"kind":"background","id":"main-%d"}`, i)
		}
		r := projectOK(t, "["+strings.Join(inputs, ",")+"]")
		if len(r.Rows) != 32 || r.Truncated != (count == 33) || r.Rows[31].JobID != "main-31" {
			t.Fatal("row bound or source order changed")
		}
		if count == 33 && r.State != "partial" || count == 32 && r.State != "available" {
			t.Fatal("truncation lost partial state")
		}
		if count == 33 {
			inputs[32] = inputs[0]
			reject(t, []byte("["+strings.Join(inputs, ",")+"]"), observed)
			inputs[32] = `{"kind":"CANARY"}`
			reject(t, []byte("["+strings.Join(inputs, ",")+"]"), observed)
		}
	}
}

func reject(t *testing.T, input []byte, at time.Time) {
	t.Helper()
	r, err := Project(input, at)
	if err == nil || err.Error() != "invalid Claude session metadata" || !reflect.DeepEqual(r, Report{}) {
		t.Fatal("invalid source data produced output or raw diagnostics")
	}
}

func mustJSON(t *testing.T, value string) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
