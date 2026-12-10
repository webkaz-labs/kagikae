package sessionadoption

import (
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// The two tables carry over every case of the design prototype verbatim and add
// the reason each Unknown row must give. Login is an opaque digest in the
// product, so the prototype's {AccountID, UserID} pairs become strings and its
// empty Login{} becomes "".
var (
	t0     = time.Unix(1_800_000_000, 0)
	mainL  = Login("ws-main/user-main")
	sideL  = Login("ws-main/user-side")
	sideWS = Login("ws-side/user-side")
)

func probe(gen string, offset int64, l Login) *Probe {
	return &Probe{Generation: gen, At: t0.Add(time.Duration(offset) * time.Second), Login: l}
}

func turn(start, end int64, status string) Turn {
	return Turn{StartedAt: t0.Unix() + start, CompletedAt: t0.Unix() + end, Status: status}
}

func TestCodexThread(t *testing.T) {
	cases := []struct {
		name          string
		target        Login
		before, after *Probe
		turns         []Turn
		want          State
		reason        Reason
	}{
		{"restarted daemon, completed turn between target probes", sideL, probe("g2", 2, sideL), probe("g2", 20, sideL), []Turn{turn(5, 9, "completed")}, Adopted, ""},
		{"different workspace adopts the same way", sideWS, probe("g2", 2, sideWS), probe("g2", 20, sideWS), []Turn{turn(5, 9, "completed")}, Adopted, ""},
		{"no turn yet", sideL, probe("g2", 2, sideL), probe("g2", 20, sideL), nil, Pending, ""},
		{"turn still running", sideL, probe("g2", 2, sideL), probe("g2", 20, sideL), []Turn{{StartedAt: t0.Unix() + 5, Status: "inProgress"}}, Pending, ""},
		{"failed turn is not adoption", sideL, probe("g2", 2, sideL), probe("g2", 20, sideL), []Turn{turn(5, 9, "failed")}, Pending, ""},
		{"turn from before the switch replayed in thread/read", sideL, probe("g2", 2, sideL), probe("g2", 20, sideL), []Turn{turn(-30, -10, "completed")}, Pending, ""},
		{"turn in the same second as the first probe", sideL, probe("g2", 5, sideL), probe("g2", 20, sideL), []Turn{turn(5, 9, "completed")}, Pending, ""},
		{"turn completes in the same second as the second probe", sideL, probe("g2", 2, sideL), probe("g2", 9, sideL), []Turn{turn(5, 9, "completed")}, Pending, ""},
		{"daemon replaced between probes", sideL, probe("g2", 2, sideL), probe("g3", 20, sideL), []Turn{turn(5, 9, "completed")}, Unknown, ReasonServerReplaced},
		{"login moved between probes", sideL, probe("g2", 2, sideL), probe("g2", 20, mainL), []Turn{turn(5, 9, "completed")}, Unknown, ReasonLoginMoved},
		{"daemon not restarted keeps outgoing login", sideL, probe("g1", 2, mainL), probe("g1", 20, mainL), []Turn{turn(5, 9, "completed")}, NotAdopted, ""},
		{"daemon not restarted and idle", sideL, probe("g1", 2, mainL), probe("g1", 20, mainL), nil, Pending, ""},
		{"unreadable probe", sideL, nil, probe("g2", 20, sideL), []Turn{turn(5, 9, "completed")}, Unknown, ReasonProbeFailed},
		{"server without an account", sideL, probe("g2", 2, ""), probe("g2", 20, ""), []Turn{turn(5, 9, "completed")}, Unknown, ReasonProbeFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := CodexThread(t0, c.target, c.before, c.after, c.turns)
			if got.State != c.want || got.Reason != c.reason {
				t.Fatalf("got %s/%s, want %s/%s", got.State, got.Reason, c.want, c.reason)
			}
			settled := c.want == Adopted || c.want == NotAdopted
			if settled != !got.EvidenceAt.IsZero() {
				t.Fatalf("evidence_at %v for %s", got.EvidenceAt, got.State)
			}
		})
	}
}

func TestCodexThreadEdges(t *testing.T) {
	for _, c := range []struct {
		name          string
		target        Login
		before, after *Probe
		observed      string
		turnsRead     bool
		want          State
		reason        Reason
		evidence      int64
	}{
		{"second probe without an answer", sideL, probe("g2", 2, sideL), nil, "g2", true, Unknown, ReasonProbeFailed, 0},
		{"no target digest", "", probe("g2", 2, sideL), probe("g2", 20, sideL), "g2", true, Unknown, ReasonProbeFailed, 0},
		{"observation reached another generation", sideL, probe("g2", 2, sideL), probe("g2", 20, sideL), "g3", true, Unknown, ReasonServerReplaced, 0},
		{"observation generation unreadable", sideL, probe("g2", 2, sideL), probe("g2", 20, sideL), "", true, Unknown, ReasonServerReplaced, 0},
		{"turns unreadable", sideL, probe("g2", 2, sideL), probe("g2", 20, sideL), "g2", false, Unknown, ReasonProbeFailed, 0},
		{"adopted with evidence time", sideL, probe("g2", 2, sideL), probe("g2", 20, sideL), "g2", true, Adopted, "", 9},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := CodexRow(t0, c.target, c.before, c.after, c.observed, c.turnsRead, []Turn{turn(5, 9, "completed")})
			if got.State != c.want || got.Reason != c.reason {
				t.Fatalf("got %s/%s, want %s/%s", got.State, got.Reason, c.want, c.reason)
			}
			if c.evidence != 0 && !got.EvidenceAt.Equal(t0.Add(time.Duration(c.evidence)*time.Second)) {
				t.Fatalf("evidence_at %v", got.EvidenceAt)
			}
		})
	}
}

func fp(five, week int64) Fingerprint {
	f := Fingerprint{}
	if five != 0 {
		f.FiveHour = &Window{ResetsAt: five}
	}
	if week != 0 {
		f.SevenDay = &Window{ResetsAt: week}
	}
	return f
}

func cb(id string, offset int64, f Fingerprint) Callback {
	return Callback{SessionID: id, At: t0.Add(time.Duration(offset) * time.Second), Windows: f}
}

func TestClaudeSession(t *testing.T) {
	out := fp(1_800_010_000, 1_800_300_000)
	tgt := fp(1_800_015_000, 1_800_400_000)
	cases := []struct {
		name      string
		outgoing  Fingerprint
		target    Fingerprint
		callbacks []Callback
		want      State
		reason    Reason
	}{
		{"target windows after the switch", out, tgt, []Callback{cb("s1", -5, out), cb("s1", 3, out), cb("s1", 40, tgt)}, Adopted, ""},
		{"only repeats of the outgoing windows", out, tgt, []Callback{cb("s1", 3, out), cb("s1", 40, out)}, Pending, ""},
		{"repeat after adoption does not undo it", out, tgt, []Callback{cb("s1", 40, tgt), cb("s1", 41, out)}, Adopted, ""},
		{"target windows before the switch do not count", out, tgt, []Callback{cb("s1", -1, tgt)}, Pending, ""},
		{"another session's callback does not count", out, tgt, []Callback{cb("s2", 40, tgt)}, Pending, ""},
		{"one window seen, matching the target", out, tgt, []Callback{cb("s1", 40, fp(1_800_015_001, 0))}, Adopted, ""},
		{"indistinguishable accounts", out, fp(1_800_010_001, 1_800_300_001), []Callback{cb("s1", 40, tgt)}, Unknown, ReasonIndistinguishable},
		{"no reading for the target", out, Fingerprint{}, []Callback{cb("s1", 40, tgt)}, Unknown, ReasonNoWindow},
		{"callback without windows", out, tgt, []Callback{cb("s1", 40, Fingerprint{})}, Pending, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ClaudeSession("s1", t0, c.outgoing, c.target, c.callbacks, 2)
			if got.State != c.want || got.Reason != c.reason {
				t.Fatalf("got %s/%s, want %s/%s", got.State, got.Reason, c.want, c.reason)
			}
			if (c.want == Adopted) != !got.EvidenceAt.IsZero() {
				t.Fatalf("evidence_at %v for %s", got.EvidenceAt, got.State)
			}
		})
	}
}

func TestClaudeSessionEvidenceIsTheFirstAdoptingValue(t *testing.T) {
	out := fp(1_800_010_000, 1_800_300_000)
	tgt := fp(1_800_015_000, 1_800_400_000)
	got := ClaudeSession("s1", t0, out, tgt, []Callback{cb("s1", 40, tgt), cb("s1", 50, tgt)}, ClaudeTolerance)
	if got.State != Adopted || !got.EvidenceAt.Equal(t0.Add(40*time.Second)) {
		t.Fatalf("got %+v", got)
	}
}

func TestFingerprintOpenDropsWindowsResetAtTheSwitch(t *testing.T) {
	f := fp(t0.Unix(), t0.Unix()+1).Open(t0)
	if f.FiveHour != nil || f.SevenDay == nil {
		t.Fatalf("got %+v", f)
	}
}

func TestReport(t *testing.T) {
	for _, c := range []struct {
		name string
		rows []State
		want string
	}{
		{"no covered rows", nil, constants.SwitchSessionAdoptionUnverified},
		{"all adopted", []State{Adopted, Adopted}, constants.AdoptionAdopted},
		{"unknown over adopted", []State{Adopted, Unknown}, constants.AdoptionUnknown},
		{"pending over unknown", []State{Unknown, Pending, Adopted}, constants.AdoptionPending},
		{"not adopted over everything", []State{Pending, Unknown, NotAdopted, Adopted}, constants.AdoptionNotAdopted},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Report(c.rows); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}
