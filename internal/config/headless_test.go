package config

import "testing"

func TestLoadHeadlessGrants(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	cfg, warnings, err := Load(writeConfig(t, `[tools.codex]
headless_resume = "explicit"
headless_pairs = ["main>side"]
headless_thread = "`+id+`"
[tools.claude]
headless_resume = "allowed"
headless_pairs = ["side>main"]
`))
	if err != nil || len(warnings) != 0 {
		t.Fatalf("loading grants: %v %v", warnings, err)
	}
	if !cfg.Tools["codex"].AllowsHeadless("main", "side", id) || cfg.Tools["claude"].AllowsHeadless("main", "side", id) || !cfg.Tools["claude"].AllowsHeadless("side", "main", id) {
		t.Fatal("grant crossed tool or direction")
	}
	if _, _, err := Load(writeConfig(t, `[tools.codex]
headless_resume = "allowed"
headless_pairs = ["main>*"]
`)); err == nil {
		t.Fatal("wildcard allowed")
	}
}

func TestHeadlessPolicy(t *testing.T) {
	for _, tc := range []struct {
		mode, thread string
		pairs        []string
		valid, cross bool
	}{
		{"", "", nil, true, false},
		{"same", "", []string{"main>side"}, true, false},
		{"explicit", "thread", []string{"main>side"}, true, true},
		{"explicit", "other", []string{"main>side"}, true, false},
		{"explicit", "", []string{"main>side"}, false, false},
		{"allowed", "", []string{"main>side"}, true, true},
		{"allowed", "", []string{"main>*"}, false, false},
		{"allowed", "thread", []string{"main>side"}, false, false},
		{"auto", "", nil, false, false},
	} {
		s := Tool{HeadlessResume: tc.mode, HeadlessThread: tc.thread, HeadlessPairs: tc.pairs}
		if s.validHeadless("codex") != tc.valid || s.AllowsHeadless("main", "side", "thread") != tc.cross || s.AllowsHeadless("side", "main", "thread") || s.AllowsHeadless("", "main", "thread") || !s.AllowsHeadless("main", "main", "thread") {
			t.Errorf("policy %+v", s)
		}
	}
}
