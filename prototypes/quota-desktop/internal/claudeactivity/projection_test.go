package claudeactivity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

const (
	sessionMain = "f1c71000-0000-4000-8000-000000000001"
	sessionSide = "f1c71000-0000-4000-8000-000000000002"
	cwdMain     = "/fictional/side-project"
	marker      = "SYNTHETIC_PRIVATE_TEXT"
)

var observedAt = time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)

func TestProjectSavedWork(t *testing.T) {
	t.Parallel()
	input := strings.Join([]string{
		fixtureRecord("user", sessionMain, "", fmt.Sprintf(`%q`, marker)),
		fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_private_read", "Read", `{"file_path":"/fictional/side-project/docs/guide.md"}`)),
		fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_private_command", "Bash", `{"command":"SYNTHETIC_PRIVATE_TEXT","description":"SYNTHETIC_PRIVATE_TEXT"}`)),
		fixtureRecord("user", sessionSide, "", fixtureResult("toolu_private_command", `,"is_error":true`)),
		fixtureRecord("user", sessionMain, `,"isSidechain":true`, fixtureResult("toolu_private_command", `,"is_error":true`)),
		fixtureRecord("user", sessionMain, fmt.Sprintf(`,"session_id":%q`, sessionMain), fixtureResult("toolu_private_command", "")),
		fixtureRecord("user", sessionMain, "", fixtureResult("toolu_private_read", `,"is_error":true`)),
		fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_private_edit", "Edit", `{"file_path":"internal/main.go","new_string":"SYNTHETIC_PRIVATE_TEXT"}`)),
		fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_private_search", "Grep", `{"pattern":"SYNTHETIC_PRIVATE_TEXT","path":"/fictional/side-project-copy/private"}`)),
		fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_private_agent", "Agent", `{"prompt":"SYNTHETIC_PRIVATE_TEXT"}`)),
		fixtureRecord("user", sessionMain, `,"toolUseResult":{"status":"error"}`, fixtureResult("toolu_private_agent", "")),
		fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_private_mcp", "mcp__SYNTHETIC_PRIVATE_TEXT", `{}`)),
		fixtureRecord("user", sessionMain, "", fixtureResult("toolu_private_mcp", `,"is_error":true`)),
		fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_private_ask", "AskUserQuestion", `{"questions":[{"question":"SYNTHETIC_PRIVATE_TEXT"}]}`)),
	}, "")
	batch, projection := projectFixture(t, input, cwdMain)
	if batch.Session.Ref != (activity.SessionRef{Source: "claude_saved", Kind: "session", ID: sessionMain}) ||
		batch.Session.Tool != "claude" || !batch.ObservedAt.Equal(observedAt) || batch.Availability != activity.Partial {
		t.Fatalf("unexpected batch metadata: %+v", batch.Session)
	}
	rows := projection.Rows
	if len(rows) != 10 {
		t.Fatalf("wanted 10 projected rows, got %+v", rows)
	}
	if read := rows[0]; read.Operation != activity.Read || read.Phase != activity.Finished ||
		read.Result == nil || !read.Result.ToolError || read.Result.ExitCode != nil || read.Label != "docs/guide.md" ||
		read.OccurredAt == nil || !read.OccurredAt.Equal(time.Date(2026, 11, 18, 8, 59, 0, 0, time.UTC)) {
		t.Fatalf("unexpected read row: %+v", read)
	}
	if command := rows[1]; command.Operation != activity.Command || command.Phase != activity.Finished || command.Result != nil || command.Label != "" {
		t.Fatalf("unexpected command row: %+v", command)
	}
	if edit := rows[2]; edit.Operation != activity.Edit || edit.Phase != activity.Started || edit.Result != nil || edit.Label != "internal/main.go" {
		t.Fatalf("unexpected edit row: %+v", edit)
	}
	if search := rows[3]; search.Operation != activity.Search || search.Phase != activity.Started || search.Label != "" {
		t.Fatalf("unexpected search row: %+v", search)
	}
	if rows[4].Kind != activity.ToolRequest || rows[5].Kind != activity.ToolResponse ||
		rows[4].Label != "coordination" || rows[5].Label != "coordination" || rows[5].Result == nil || !rows[5].Result.ToolError ||
		rows[6].Kind != activity.ToolRequest || rows[6].Label != "other" ||
		rows[7].Kind != activity.ToolResponse || rows[7].Label != "other" || rows[7].Result == nil || !rows[7].Result.ToolError ||
		rows[8].Kind != activity.InputRequest || rows[8].Label != "claude_input_requested" ||
		rows[9].Kind != activity.Gap || rows[9].Label != "partial_coverage" {
		t.Fatalf("unexpected coordination, unknown tool or coverage: %+v", rows[4:])
	}
	var order []string
	for _, event := range batch.Events {
		order = append(order, event.ID)
	}
	wantOrder := []string{"claude-2-0", "claude-3-0", "claude-6-0", "claude-7-0", "claude-8-0", "claude-9-0", "claude-10-0", "claude-11-0", "claude-12-0", "claude-13-0", "claude-14-0"}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("source order = %v", order)
	}
	encoded, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	for _, sensitive := range []string{marker, "toolu_private", cwdMain, sessionSide, "returnCodeInterpretation"} {
		if strings.Contains(string(encoded), sensitive) {
			t.Fatalf("unexpected projected field %q", sensitive)
		}
	}
}

func TestProjectResultEvidence(t *testing.T) {
	t.Parallel()
	use := fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_main", "Bash", `{"command":"SYNTHETIC_PRIVATE_TEXT"}`))
	ok := fixtureRecord("user", sessionMain, "", fixtureResult("toolu_main", ""))
	failed := fixtureRecord("user", sessionMain, "", fixtureResult("toolu_main", `,"is_error":true`))
	backgroundRequest := fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_main", "Bash", `{"command":"SYNTHETIC_PRIVATE_TEXT","run_in_background":true}`))
	duplicateID := fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_main", "Bash", `{"command":"OTHER_PRIVATE_TEXT"}`))
	cases := []struct {
		name  string
		input string
		phase activity.Phase
		error bool
	}{
		{"normal response does not supply exit code", use + ok, activity.Finished, false},
		{"explicit failure", use + failed, activity.Finished, true},
		{"interrupted", use + fixtureRecord("user", sessionMain, `,"toolUseResult":{"interrupted":true}`, fixtureResult("toolu_main", "")), activity.Finished, true},
		{"interruption survives malformed status", use + fixtureRecord("user", sessionMain, `,"toolUseResult":{"interrupted":true,"status":null}`, fixtureResult("toolu_main", "")), activity.Finished, true},
		{"timed out", use + fixtureRecord("user", sessionMain, `,"toolUseResult":{"timedOutAfterMs":100}`, fixtureResult("toolu_main", "")), activity.Finished, true},
		{"background acknowledgement", use + fixtureRecord("user", sessionMain, `,"toolUseResult":{"backgroundTaskId":"SYNTHETIC_PRIVATE_TEXT"}`, fixtureResult("toolu_main", "")), activity.Updated, false},
		{"background requested and result shape unsure", backgroundRequest + ok, activity.Updated, false},
		{"background requested and explicit failure", backgroundRequest + failed, activity.Finished, true},
		{"stderr and apparent exit code are insufficient", use + fixtureRecord("user", sessionMain, `,"toolUseResult":{"stderr":"SYNTHETIC_PRIVATE_TEXT","code":42}`, fixtureResult("toolu_main", "")), activity.Finished, false},
		{"unknown result status", use + fixtureRecord("user", sessionMain, `,"toolUseResult":{"status":"running"}`, fixtureResult("toolu_main", "")), activity.Updated, false},
		{"explicit null result status", use + fixtureRecord("user", sessionMain, `,"toolUseResult":{"status":null}`, fixtureResult("toolu_main", "")), activity.Updated, false},
		{"explicit empty result status", use + fixtureRecord("user", sessionMain, `,"toolUseResult":{"status":""}`, fixtureResult("toolu_main", "")), activity.Updated, false},
		{"malformed result envelope", use + fixtureRecord("user", sessionMain, `,"toolUseResult":42`, fixtureResult("toolu_main", "")), activity.Updated, false},
		{"explicit null result envelope", use + fixtureRecord("user", sessionMain, `,"toolUseResult":null`, fixtureResult("toolu_main", "")), activity.Updated, false},
		{"malformed error flag keeps lifecycle uncertain", use + fixtureRecord("user", sessionMain, "", fixtureResult("toolu_main", `,"is_error":"true"`)), activity.Updated, false},
		{"duplicate keys cannot supply failure", use + fixtureRecord("user", sessionMain, "", fixtureResult("toolu_main", `,"is_error":true,"is_error":false`)), activity.Started, false},
		{"exact record replays", use + use + ok + ok, activity.Finished, false},
		{"conflicting uses", use + ok + duplicateID, activity.Started, false},
		{"conflicting results", use + ok + failed, activity.Started, false},
		{"earlier orphan result", ok + use, activity.Started, false},
		{"unmatched result", use + fixtureRecord("user", sessionMain, "", fixtureResult("toolu_other", "")), activity.Started, false},
		{"valid but unterminated JSON", use + strings.TrimSuffix(ok, "\n"), activity.Started, false},
		{"truncated JSON", use + `{"type":"user"`, activity.Started, false},
		{"malformed line before a later result", use + "{bad}\n" + failed, activity.Finished, true},
		{"oversized line before a later result", use + strings.Repeat("x", MaxLineBytes+1) + "\n" + failed, activity.Finished, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, projection := projectFixture(t, tc.input, "")
			if len(projection.Rows) != 2 || projection.Rows[1].Kind != activity.Gap {
				t.Fatalf("one action and coverage required: %+v", projection.Rows)
			}
			row := projection.Rows[0]
			if row.Phase != tc.phase || (row.Result != nil && row.Result.ToolError) != tc.error ||
				row.Result != nil && row.Result.ExitCode != nil {
				t.Fatalf("phase/result = %q/%+v, want %q and tool error %t", row.Phase, row.Result, tc.phase, tc.error)
			}
		})
	}
}

func TestProjectSeparatesMultiBlockResults(t *testing.T) {
	t.Parallel()
	starts := "[" + strings.Trim(fixtureUse("toolu_first", "Read", `{"file_path":"docs/guide.md"}`), "[]") + "," +
		strings.Trim(fixtureUse("toolu_second", "Bash", "{}"), "[]") + "]"
	results := "[" + strings.Trim(fixtureResult("toolu_second", `,"is_error":true`), "[]") + "," +
		strings.Trim(fixtureResult("toolu_first", ""), "[]") + "]"
	_, projection := projectFixture(t, fixtureRecord("assistant", sessionMain, "", starts)+
		fixtureRecord("user", sessionMain, `,"toolUseResult":{"interrupted":true}`, results), cwdMain)
	if len(projection.Rows) != 3 || projection.Rows[0].Phase != activity.Updated || projection.Rows[0].Result != nil ||
		projection.Rows[1].Result == nil || !projection.Rows[1].Result.ToolError {
		t.Fatalf("result envelope must not be applied to each block: %+v", projection.Rows)
	}
	singleResultAndText := strings.TrimSuffix(fixtureResult("toolu_second", ""), "]") + `,{"type":"text","text":"SYNTHETIC_PRIVATE_TEXT"}]`
	_, projection = projectFixture(t, fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_second", "Bash", "{}"))+
		fixtureRecord("user", sessionMain, `,"toolUseResult":{"interrupted":true}`, singleResultAndText), cwdMain)
	if len(projection.Rows) != 2 || projection.Rows[0].Phase != activity.Finished ||
		projection.Rows[0].Result == nil || !projection.Rows[0].Result.ToolError {
		t.Fatalf("result envelope should apply to one tool result beside text: %+v", projection.Rows)
	}
}

func TestProjectRecognizesRecordedDelegationLaunch(t *testing.T) {
	t.Parallel()
	const launch = `,"toolUseResult":{"status":"async_launched","agentId":"a123fixture"}`
	request := func(tool string) string {
		return fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_child", tool, `{"prompt":"SYNTHETIC_PRIVATE_TEXT"}`))
	}
	response := func(envelope, fields string) string {
		return fixtureRecord("user", sessionMain, envelope, fixtureResult("toolu_child", fields))
	}
	cases := []struct {
		name  string
		input string
		want  bool
	}{
		{"agent launch", request("Agent") + response(launch, ""), true},
		{"legacy task launch", request("Task") + response(launch, ""), true},
		{"failed launch", request("Agent") + response(launch, `,"is_error":true`), false},
		{"no child identifier", request("Agent") + response(`,"toolUseResult":{"status":"async_launched"}`, ""), false},
		{"unknown child identifier form", request("Agent") + response(`,"toolUseResult":{"status":"async_launched","agentId":"../../child"}`, ""), false},
		{"child ID without launch status", request("Agent") + response(`,"toolUseResult":{"status":"completed","agentId":"a123fixture"}`, ""), false},
		{"conflicting results", request("Agent") + response(launch, "") + response("", ""), false},
		{"malformed duplicate request", request("Agent") + response(launch, "") +
			fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_child", "Agent", "null")), false},
		{"unrelated tool", request("Bash") + response(launch, ""), false},
		{"multiple result blocks", request("Agent") + fixtureRecord("user", sessionMain, launch,
			strings.TrimSuffix(fixtureResult("toolu_child", ""), "]")+","+strings.TrimPrefix(fixtureResult("toolu_other", ""), "[")), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			batch, projection := projectFixture(t, tc.input, cwdMain)
			launched := slices.ContainsFunc(projection.Rows, func(row activity.Row) bool {
				return row.Result != nil && row.Result.DelegationRequestID != ""
			})
			if launched != tc.want {
				t.Fatalf("launch = %t, want %t", launched, tc.want)
			}
			wire, err := json.Marshal(batch)
			if err != nil || strings.Contains(string(wire), "a123fixture") || strings.Contains(string(wire), marker) {
				t.Fatal("a source child ID or raw prompt escaped the projection")
			}
		})
	}
}

func TestProjectSelectedChecksDelegationReplaysAfterDisplayBudget(t *testing.T) {
	t.Parallel()
	request := fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_child", "Agent", "{}"))
	launch := fixtureRecord("user", sessionMain, `,"toolUseResult":{"status":"async_launched","agentId":"a123fixture"}`, fixtureResult("toolu_child", ""))
	var prefix strings.Builder
	prefix.WriteString(request + launch)
	for i := 0; i < activity.MaxEvents-3; i++ {
		prefix.WriteString(fixtureRecord("assistant", sessionMain, "", fixtureUse(fmt.Sprintf("toolu_filler_%d", i), "Read", "{}")))
	}
	for _, tc := range []struct {
		name  string
		extra string
		want  bool
	}{
		{"exact replay", launch, true},
		{"contradictory result", fixtureRecord("user", sessionMain, "", fixtureResult("toolu_child", `,"is_error":true`)), false},
		{"malformed request", fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_child", "Agent", "null")), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := strings.ReplaceAll(prefix.String()+tc.extra, `"message":`, `"cwd":"`+cwdMain+`","message":`)
			for _, project := range []struct {
				name string
				run  func() (activity.Batch, error)
			}{
				{"selected", func() (activity.Batch, error) { return ProjectSelected(input, sessionMain, cwdMain, observedAt) }},
				{"supplied", func() (activity.Batch, error) {
					return Project(strings.NewReader(input), sessionMain, cwdMain, observedAt)
				}},
			} {
				t.Run(project.name, func(t *testing.T) {
					batch, err := project.run()
					launched := slices.ContainsFunc(batch.Events, func(event activity.Event) bool {
						return event.Result != nil && event.Result.DelegationRequestID != ""
					})
					if err != nil || launched != tc.want || len(batch.Events) >= activity.MaxEvents {
						t.Fatalf("launch = %t, want %t; events = %d; err = %v", launched, tc.want, len(batch.Events), err)
					}
				})
			}
		})
	}
}

func TestProjectUsesOpaqueTurnIdentity(t *testing.T) {
	t.Parallel()
	first := fixtureRecord("assistant", sessionMain, `,"requestId":"SYNTHETIC_PRIVATE_TEXT"`, fixtureUse("toolu_a", "Read", "{}"))
	second := fixtureRecord("assistant", sessionMain, `,"requestId":"SYNTHETIC_PRIVATE_TEXT"`, fixtureUse("toolu_b", "Read", "{}"))
	fallback := fixtureRecord("assistant", sessionMain, "", fixtureUse("toolu_c", "Read", "{}"))
	fallback = strings.Replace(fallback, `"message":{`, `"message":{"id":"SYNTHETIC_PRIVATE_TEXT",`, 1)
	end := fixtureRecord("user", sessionMain, `,"requestId":"another-turn"`, fixtureResult("toolu_b", ""))
	batch, projection := projectFixture(t, first+second+fallback+end, cwdMain)
	if len(projection.Rows) != 4 || batch.Events[0].TurnID == "" || batch.Events[0].TurnID != batch.Events[1].TurnID ||
		batch.Events[1].TurnID != batch.Events[3].TurnID || batch.Events[2].TurnID == "" || batch.Events[2].TurnID == batch.Events[0].TurnID {
		t.Fatalf("turn continuity or identity namespace was lost: %+v", batch.Events)
	}
	for _, event := range batch.Events {
		if strings.Contains(event.TurnID, marker) {
			t.Fatal("raw turn identity was projected")
		}
	}
}

func TestProjectSelectionAndBounds(t *testing.T) {
	t.Parallel()
	plain := fixtureRecord("user", sessionMain, "", `"SYNTHETIC_PRIVATE_TEXT"`)
	foreign := fixtureRecord("assistant", sessionSide, "", fixtureUse("toolu_side", "Read", "{}"))
	wrongCase := strings.Replace(plain, `"sessionId"`, `"SessionId"`, 1)
	conflictingIdentity := fixtureRecord("assistant", sessionMain, fmt.Sprintf(`,"session_id":%q`, sessionSide), fixtureUse("toolu_side", "Read", "{}"))
	_, unavailable := projectFixture(t, foreign+wrongCase+conflictingIdentity, "")
	if unavailable.Availability != activity.Unavailable || len(unavailable.Rows) != 0 {
		t.Fatalf("foreign or invalid identity supplied evidence: %+v", unavailable)
	}
	for _, tc := range []struct {
		name   string
		reader io.Reader
		id     string
		want   error
	}{
		{"invalid selection", strings.NewReader(plain), marker, errSelection},
		{"read error", io.MultiReader(strings.NewReader(plain), brokenReader{}), sessionMain, errRead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if result, err := Project(tc.reader, tc.id, "", observedAt); err != tc.want || result.Session.Ref.ID != "" || strings.Contains(err.Error(), marker) {
				t.Fatalf("failed input should return a fixed error and no evidence: %v %+v", err, result)
			}
		})
	}
	_, cappedLines := projectFixture(t, strings.Repeat("\n", MaxLines)+plain, "")
	if cappedLines.Availability != activity.Unavailable {
		t.Fatal("project read past its line bound")
	}
	data := strings.NewReader(strings.Repeat("x", MaxBytes) + "\n" + plain)
	start := data.Len()
	cappedBytes, err := Project(data, sessionMain, "", observedAt)
	if err != nil || cappedBytes.Availability != activity.Unavailable || start-data.Len() != MaxBytes {
		t.Fatalf("byte bound = %d bytes, %s, %v", start-data.Len(), cappedBytes.Availability, err)
	}
	var many strings.Builder
	for n := range activity.MaxEvents + 1 {
		many.WriteString(fixtureRecord("assistant", sessionMain, "", fixtureUse(fmt.Sprintf("toolu_%d", n), "Read", "{}")))
	}
	cappedEvents, cappedRows := projectFixture(t, many.String(), "")
	if len(cappedEvents.Events) != activity.MaxEvents-1 || len(cappedRows.Rows) != activity.MaxEvents || cappedRows.Rows[activity.MaxEvents-1].Kind != activity.Gap {
		t.Fatalf("event cap or coverage missing: %d events", len(cappedEvents.Events))
	}
}

func TestProjectSelectedBindsFullSessionAndLaunchDirectory(t *testing.T) {
	t.Parallel()
	const cwdSide = "/fictional/main-app"
	atLaunch := fmt.Sprintf(`,"cwd":%q`, cwdMain)
	use := fixtureUse("toolu_main", "Read", `{"file_path":"/fictional/side-project/docs/guide.md"}`)
	matching := fixtureRecord("assistant", sessionMain, atLaunch, use)
	result := fixtureRecord("user", sessionMain, "", fixtureResult("toolu_main", ""))
	foreign := fixtureRecord("assistant", sessionSide, atLaunch, use)
	var capped strings.Builder
	for n := range activity.MaxEvents {
		capped.WriteString(fixtureRecord("assistant", sessionMain, atLaunch, fixtureUse(fmt.Sprintf("toolu_%d", n), "Read", `{}`)))
	}
	for _, tc := range []struct {
		name  string
		input string
	}{
		{"missing launch directory", fixtureRecord("assistant", sessionMain, "", use) + result},
		{"different launch directory", matching + fixtureRecord("assistant", sessionMain, fmt.Sprintf(`,"cwd":%q`, cwdSide), use)},
		{"foreign session in the same directory", foreign},
		{"conflicting session in the same directory", matching + result + foreign},
		{"conflicting identity copy", matching + fixtureRecord("assistant", sessionMain, fmt.Sprintf(`,"session_id":%q`, sessionSide), use)},
		{"only sidechain supplies launch directory", fixtureRecord("assistant", sessionMain, atLaunch+`,"isSidechain":true`, use) + result},
		{"only malformed message supplies launch directory", fixtureRecord("assistant", sessionMain, atLaunch, `null`) + result},
		{"conflict after projected event limit", capped.String() + foreign},
		{"malformed record after matching activity", matching + "{bad}\n"},
		{"incomplete record after matching activity", matching + strings.TrimSuffix(result, "\n")},
		{"transcript over byte limit", matching + strings.Repeat("x", MaxBytes) + "\n"},
		{"transcript over line byte limit", matching + strings.Repeat("x", MaxLineBytes+1) + "\n"},
		{"transcript over line count limit", strings.Repeat(matching, MaxLines+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			batch, err := ProjectSelected(tc.input, sessionMain, cwdMain, observedAt)
			if err != nil || batch.Session.Ref.ID != sessionMain || batch.Availability != activity.Unavailable || len(batch.Events) != 0 {
				t.Fatalf("unbound history must keep the selection and emit no activity: %+v, %v", batch, err)
			}
		})
	}
	batch, err := ProjectSelected(matching+result, sessionMain, cwdMain, observedAt)
	if err != nil {
		t.Fatal(err)
	}
	projection, err := activity.Project(batch.Session.Ref, batch)
	if err != nil || projection.Session.Ref.ID != sessionMain || projection.Availability != activity.Partial || len(projection.Rows) != 2 ||
		projection.Rows[0].Phase != activity.Finished || projection.Rows[0].Label != "docs/guide.md" {
		t.Fatalf("bound activity does not match the selected session: %+v, %v", projection, err)
	}
	for _, tc := range []struct{ id, cwd string }{
		{"job-side", cwdMain},
		{strings.ToUpper(sessionMain), cwdMain},
		{sessionMain, "side-project"},
		{sessionMain, cwdMain + "/../side-project"},
	} {
		if _, err := ProjectSelected(matching, tc.id, tc.cwd, observedAt); err != errSelection {
			t.Fatalf("invalid selection was accepted: %v", err)
		}
	}
}

func TestRelativeTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ target, cwd, want string }{
		{"docs/guide.md", "", "docs/guide.md"},
		{"/fictional/side-project/docs/guide.md", cwdMain, "docs/guide.md"},
		{"/fictional/side-project", cwdMain, ""},
		{"/fictional/side-project-side/guide.md", cwdMain, ""},
		{"/fictional/side-project/docs/guide.md", "", ""},
		{"/fictional/side-project/docs/guide.md", "/", ""},
		{"../private.txt", cwdMain, ""},
		{"/fictional/side-project/docs/../guide.md", cwdMain, ""},
		{`C:\temp\file.txt`, cwdMain, ""},
		{"docs/unsafe\x1b.md", cwdMain, ""},
		{"docs/unsafe\u202e.md", cwdMain, ""},
		{strings.Repeat("x", 193), cwdMain, ""},
	} {
		if got := relativeTarget(tc.target, tc.cwd); got != tc.want {
			t.Errorf("relativeTarget(%q, %q) = %q, want %q", tc.target, tc.cwd, got, tc.want)
		}
	}
}

func projectFixture(t *testing.T, input, cwd string) (activity.Batch, activity.Projection) {
	t.Helper()
	batch, err := Project(strings.NewReader(input), strings.ToUpper(sessionMain), cwd, observedAt)
	if err != nil {
		t.Fatal(err)
	}
	projection, err := activity.Project(batch.Session.Ref, batch)
	if err != nil {
		t.Fatal(err)
	}
	return batch, projection
}

func fixtureRecord(kind, session, extra, content string) string {
	return fmt.Sprintf(`{"type":%q,"sessionId":%q,"timestamp":"2026-11-18T08:59:00Z","message":{"role":%q,"content":%s}%s}`+"\n", kind, session, kind, content, extra)
}

func fixtureUse(id, name, input string) string {
	return fmt.Sprintf(`[{"type":"tool_use","id":%q,"name":%q,"input":%s}]`, id, name, input)
}

func fixtureResult(id, attributes string) string {
	return fmt.Sprintf(`[{"type":"tool_result","tool_use_id":%q,"content":%q%s}]`, id, marker, attributes)
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) {
	return 0, errors.New(marker)
}
