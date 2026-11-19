package runner

import (
	"fmt"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv("KAE_INERT_WATCH_HELPER"); mode != "" {
		args := []string{"quota", "watch", "--json"}
		if mode == "overview" {
			args = []string{"quota", "watch", "--include-local-usage", "--json"}
		}
		if mode == "local" {
			args = []string{"quota", "watch", "--local-only", "--json"}
		}
		if !reflect.DeepEqual(os.Args[1:], args) {
			os.Exit(3)
		}
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt)
		switch mode {
		case "oversize":
			fmt.Println(strings.Repeat("x", WatchLineLimit+1))
		case "warning":
			fmt.Fprintln(os.Stderr, "CANARY")
			fmt.Println(`{"ok":false}`)
			os.Exit(1)
		default:
			fmt.Println(`{"synthetic":true}`)
		}
		<-signals
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestOwnedWatchFixedArgsSignalWaitAndCaps(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"normal", "overview", "local", "warning", "oversize"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("KAE_INERT_WATCH_HELPER", mode)
			start := StartWatch
			switch mode {
			case "overview":
				start = StartOverviewWatch
			case "local":
				start = StartLocalOverviewWatch
			}
			normal := mode == "normal" || mode == "overview" || mode == "local"
			p, err := start(binary)
			if err != nil {
				t.Fatal(err)
			}
			got := make(chan [][]byte, 1)
			go func() {
				var lines [][]byte
				for line := range p.Lines() {
					lines = append(lines, line)
					if normal {
						p.RequestStop()
					}
				}
				got <- lines
			}()
			select {
			case lines := <-got:
				result := p.Wait()
				if normal && (len(lines) != 1 || result.Failed) {
					t.Fatalf("normal: %#v %#v", lines, result)
				}
				if mode == "warning" && (!result.Warning || !result.Failed) {
					t.Fatalf("warning: %#v", result)
				}
				if mode == "oversize" && (len(lines) != 0 || !result.Failed) {
					t.Fatalf("oversize: %#v %#v", lines, result)
				}
			case <-time.After(8 * time.Second):
				p.RequestStop()
				t.Fatal("owned child did not stop")
			}
		})
	}
}
