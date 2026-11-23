package claudeactivity

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

// Bulk fixture validation substitutes a wider deadline to remain deterministic
// under instrumentation. The cases still exercise the production byte cap and
// deterministic deadline expiry. The startup route exercises the real timeout.
const fixtureProofDeadline = 15 * time.Second

func TestReadSelectedParentPilotLongProof(t *testing.T) {
	const launchID = "toolu_long_fixture"
	paddingRecord := `{"type":"system","padding":"` + strings.Repeat("x", 48<<10) + "\"}\n"
	padding := strings.Repeat(paddingRecord, MaxBytes/len(paddingRecord)+2)
	launch := parentLaunchFixture(launchID, childFixtureID)
	firstNewline := strings.IndexByte(launch, '\n') + 1
	request, result := launch[:firstNewline], launch[firstNewline:]
	other := parentLaunchFixture("toolu_competes", childFixtureID)
	first := transcriptRecord(sessionMain, cwdMain)
	hiddenIdentityConflict := transcriptRecord(sessionSide, cwdMain)
	hiddenToolConflict := strings.ReplaceAll(request, `"Agent"`, `"Read"`)
	hiddenUnboundClaim := strings.ReplaceAll(other, `"cwd":"/fictional/side-project"`, `"fixture":true`)
	hiddenDuplicateField := `{"type":"system","nested":{"id":"fixture","id":"side"}}` + "\n"
	hugeLine := `{"type":"system","padding":"` + strings.Repeat("x", maxParentProofLineBytes) + "\"}\n"
	unfinished := `{"type":"system"`
	parentTail := first + launch
	nearCap := strings.Repeat(paddingRecord, (maxParentProofBytes-len(parentTail))/len(paddingRecord))
	spaces := strings.Repeat(" ", maxParentProofBytes-len(nearCap)-len(parentTail))
	atCap := nearCap + spaces + parentTail
	wideValidLine := `{"type":"system","padding":"` + strings.Repeat("s", 256<<10) + "\"}\n"
	var manyCalls strings.Builder
	for i := range 4200 {
		manyCalls.WriteString(fixtureRecord("assistant", sessionMain, fmt.Sprintf(`,"cwd":%q`, cwdMain),
			fixtureUse("toolu_padding_"+strconv.Itoa(i), "Read", `{"padding":"`+strings.Repeat("x", 400)+`"}`)))
	}
	manyCalls.WriteString(parentTail)
	if manyCalls.Len() <= MaxBytes {
		t.Fatal("many-call fixture did not exceed the baseline byte cap")
	}

	tests := []struct {
		name, input string
		adjust      func(*proofLimits, int64)
		cancel      bool
		wantChild   bool
	}{
		{name: "unique tail launch", input: padding + parentTail, wantChild: true},
		{name: "many unrelated calls and more than 2000 lines", input: manyCalls.String(), wantChild: true},
		{name: "valid 256 KiB line before suffix", input: wideValidLine + padding + parentTail, wantChild: true},
		{name: "request before suffix", input: request + padding + first + result, wantChild: true},
		{name: "exact replay before suffix", input: launch + padding + parentTail, wantChild: true},
		{name: "competing child claim before suffix", input: other + padding + parentTail},
		{name: "unbound competing child claim before suffix", input: hiddenUnboundClaim + padding + parentTail},
		{name: "conflicting request before suffix", input: hiddenToolConflict + padding + parentTail},
		{name: "conflicting parent UUID before suffix", input: hiddenIdentityConflict + padding + parentTail},
		{name: "nested duplicate key before suffix", input: hiddenDuplicateField + padding + parentTail},
		{name: "oversized line before suffix", input: hugeLine + padding + parentTail},
		{name: "unfinished final record", input: padding + parentTail + unfinished},
		{name: "at approved 8 MiB cap", input: atCap, wantChild: true},
		{name: "above approved 8 MiB cap", input: atCap + " "},
		{name: "at injected byte cap", input: padding + parentTail, adjust: func(limits *proofLimits, size int64) { limits.bytes = size }, wantChild: true},
		{name: "above byte cap", input: padding + parentTail, adjust: func(limits *proofLimits, size int64) { limits.bytes = size - 1 }},
		{name: "line cap reached", input: padding + parentTail, adjust: func(limits *proofLimits, _ int64) { limits.lines = MaxBytes/len(paddingRecord) + 2 }},
		{name: "canceled before scan", input: padding + parentTail, cancel: true},
		{name: "deadline elapsed", input: padding + parentTail, adjust: func(limits *proofLimits, _ int64) { limits.window = 0 }},
		{
			name: "retained candidates exceed cap", input: padding + parentTail + parentLaunchFixture("toolu_child_other", "a456fixture"),
			adjust: func(limits *proofLimits, _ int64) { limits.ids = 1 },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			selection, path := transcriptFixture(t)
			writeTranscriptFixture(t, path, tc.input)
			ordinary, err := ReadSelectedFileWithRecent(t.Context(), selection, observedAt)
			if err != nil || ordinary.Availability != activity.Partial || len(ordinary.Events) == 0 {
				t.Fatal("baseline must show ordinary recent rows without disclosing a child", err)
			}
			size := int64(len(tc.input))
			limits := approvedParentProofLimits()
			limits.window = fixtureProofDeadline
			if tc.adjust != nil {
				tc.adjust(&limits, size)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			start := time.Now()
			var children *DirectChildSelection
			request := parentProofRequest{ctx: ctx, limits: limits}
			batch, err := readSelectedFile(t.Context(), selection, observedAt, parentRecent, &children, &request)
			if want := !tc.cancel && size > limits.bytes; request.sizeLimited != want {
				t.Fatalf("proof limit marker = %t, want %t", request.sizeLimited, want)
			}
			elapsed := time.Since(start)
			if err != nil || !reflect.DeepEqual(batch, ordinary) {
				t.Fatal("candidate changed the ordinary parent rows", err)
			}
			t.Logf("size=%d sha256=%x parent_events=%d proof_wall=%s",
				size, sha256.Sum256([]byte(tc.input)), len(ordinary.Events), elapsed)
			wantLaunches := 0
			if tc.wantChild {
				wantLaunches = 1
			}
			if got := len(children.LaunchTimes()); got != wantLaunches {
				t.Fatalf("child disclosures = %d, want %d", got, wantLaunches)
			}
			if tc.wantChild {
				// A published grant precedes the presence of any child file.
				writeTranscriptFixture(t, directChildFixturePath(t, path, childFixtureID), actorFixture(childFixtureID))
				child, err := children.Read(t.Context(), 0)
				if err != nil || child.Session.Parent == nil || *child.Session.Parent != batch.Session.Ref ||
					child.Availability != activity.Partial || len(child.Events) != 2 || child.Events[1].Phase != activity.Finished {
					t.Fatal("expected a reduced direct child batch after one explicit selection", err)
				}
				if again, err := children.Read(t.Context(), 0); err != nil || len(again.Events) != 0 {
					t.Fatal("reused one-shot selection", err)
				}
			}
		})
	}
}

type parentProofReadAt struct {
	source io.ReaderAt
	size   int64
	next   int64
	suffix int64
	calls  int
	cancel context.CancelFunc
	t      *testing.T
}

func (r *parentProofReadAt) ReadAt(p []byte, off int64) (int, error) {
	r.t.Helper()
	boundary := r.size - MaxBytes
	inSuffix := r.suffix < MaxBytes
	if inSuffix {
		if off != boundary+r.suffix || off+int64(len(p)) > r.size {
			r.t.Fatal("suffix read overlapped or left the display range", off, len(p))
		}
	} else {
		if off != r.next || off+int64(len(p)) > boundary {
			r.t.Fatal("prefix read overlapped the suffix or another prefix read", off, len(p))
		}
		if r.cancel != nil {
			r.cancel()
		}
	}
	count, err := r.source.ReadAt(p, off)
	if inSuffix {
		r.suffix += int64(count)
	} else {
		r.next += int64(count)
	}
	r.calls++
	return count, err
}

func TestInspectLongParentReadsDisjointRanges(t *testing.T) {
	paddingRecord := `{"type":"system","padding":"` + strings.Repeat("x", 64<<10) + "\"}\n"
	paddingBytes := MaxBytes + 20*len(paddingRecord)
	padding := strings.Repeat(paddingRecord, paddingBytes/len(paddingRecord))
	ordinaryRecord := transcriptRecord(sessionMain, cwdMain)
	launch := parentLaunchFixture("toolu_long_fixture", childFixtureID)
	for _, tc := range []struct {
		name, entry string
		cancel      bool
		wantFull    bool
	}{
		{name: "full exact parent", entry: launch, wantFull: true},
		{name: "no candidate", entry: ""},
		{name: "canceled during prefix", entry: launch, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := padding + ordinaryRecord + tc.entry
			size := int64(len(input))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reads := &parentProofReadAt{source: strings.NewReader(input), size: size, t: t}
			if tc.cancel {
				reads.cancel = cancel
			}
			selection := FileSelection{SessionID: sessionMain, LaunchCWD: cwdMain}
			base, err := ProjectSelected("", sessionMain, cwdMain, observedAt)
			if err != nil {
				t.Fatal(err)
			}
			want, err := ProjectRecent(strings.NewReader(input), size, sessionMain, cwdMain, observedAt)
			if err != nil || len(want.Events) == 0 {
				t.Fatal("fixture needs ordinary rows", err)
			}
			limits := approvedParentProofLimits()
			limits.window = fixtureProofDeadline
			published := 0
			request := parentProofRequest{ctx: ctx, limits: limits, publishRecent: func(batch activity.Batch) bool {
				published++
				if reads.suffix != MaxBytes || reads.next != 0 || !reflect.DeepEqual(batch, want) {
					t.Fatal("recent projection did not precede prefix proof")
				}
				return true
			}}
			got, err := inspectLongParent(t.Context(), reads, size, selection, base, request)
			if err != nil || !reflect.DeepEqual(got.batch, want) || (got.calls != nil) != tc.wantFull {
				t.Fatal("proof changed parent rows or granted incomplete evidence", err)
			}
			if published != 1 {
				t.Fatalf("recent publications = %d, want one", published)
			}
			if tc.wantFull && reads.next != size-MaxBytes || tc.cancel && (reads.next == 0 || reads.next >= size-MaxBytes) ||
				tc.entry == "" && reads.next != 0 {
				t.Fatalf("unexpected prefix bytes or reader invocations: %d bytes, %d calls", reads.next, reads.calls)
			}
			t.Logf("physical_prefix=%d physical_suffix=%d calls=%d", reads.next, MaxBytes, reads.calls)
		})
	}
}
