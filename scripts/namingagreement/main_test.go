package main

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestProductionWriteObservation(t *testing.T) {
	values := map[string]string{"USER": "main"}
	env := adapter.Env{GOOS: "darwin", Home: t.TempDir(), Getenv: func(k string) string { return values[k] }, LookupEnv: func(k string) (string, bool) { v, ok := values[k]; return v, ok }}
	got, err := observe(env)
	want := []string{"add-generic-password", "-U", "-s", "Claude Code-credentials", "-a", "main", "-w", "<redacted>"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("observation = %v, %v; want %v", got, err, want)
	}
	values["CLAUDE_SECURESTORAGE_CONFIG_DIR"] = ""
	if _, err := observe(env); err == nil {
		t.Fatal("empty secure-storage value must retain adapter refusal")
	}
}

func TestObserverRefusesUnmodeledSubprocesses(t *testing.T) {
	o := &observer{}
	for _, command := range []struct{ name, operation string }{{"/usr/bin/security", "find-generic-password"}, {"security", "delete-generic-password"}, {"other", "read"}} {
		if res := o.Run(context.Background(), runner.ProcCommand(runner.SystemDir, command.name, command.operation)); res.Code == 0 {
			t.Fatal("unexpected subprocess accepted")
		}
	}
	stdin := runner.ProcCommand(runner.SystemDir, "security", "add-generic-password")
	stdin.Stdin = strings.NewReader("")
	if res := o.Run(context.Background(), stdin); res.Code == 0 {
		t.Fatal("stdin subprocess accepted")
	}
}
