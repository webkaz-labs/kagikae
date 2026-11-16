package runner

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCommandBoundaries(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name    string
		wantErr bool
	}{{"small", false}, {"large", true}, {"failure", true}} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			out, err := Command(ctx, exe, "-test.run=^TestRunnerProcess$", "--", "quota-runner", scenario.name)
			if scenario.wantErr {
				if err != ErrRead || out != nil {
					t.Fatalf("unsafe error output length=%d error=%v", len(out), err)
				}
			} else if err != nil || string(out) != "safe output" {
				t.Fatalf("unexpected result %q %v", out, err)
			}
		})
	}
}

func TestRunnerProcess(t *testing.T) {
	args := os.Args
	if len(args) < 3 || args[len(args)-2] != "quota-runner" {
		return
	}
	switch args[len(args)-1] {
	case "small":
		fmt.Fprint(os.Stdout, "safe output")
	case "large":
		fmt.Fprint(os.Stdout, strings.Repeat("x", (1<<20)+1))
	case "failure":
		fmt.Fprint(os.Stderr, "secret diagnostic")
		os.Exit(1)
	}
	os.Exit(0)
}
