package cmd

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestQuotaRefreshInputCoalescesBurstAndDrainsBeforeEOF(t *testing.T) {
	stdin, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	defer writer.Close()
	if _, err := writer.WriteString("ignored" + strings.Repeat("\n", 128)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	refresh, stopRefresh, err := startQuotaRefreshInput(stdin)
	if err != nil {
		t.Fatal(err)
	}
	defer stopRefresh()
	count := 0
	for range refresh.ready {
		count++
	}
	if count != 1 {
		t.Fatalf("refresh requests from one burst before EOF = %d, want 1", count)
	}
}

func TestQuotaRefreshInputCanStopWhileWriterIsOpen(t *testing.T) {
	stdin, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	defer writer.Close()
	refresh, stopRefresh, err := startQuotaRefreshInput(stdin)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(stopRefresh)
	// A delivered request proves the worker is running before it is stopped.
	if _, err := writer.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case _, open := <-refresh.ready:
		if !open {
			t.Fatal("refresh input closed while its writer was open")
		}
	case <-timer.C:
		t.Fatal("refresh input did not read a newline")
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		stopRefresh()
	}()
	timer.Reset(3 * time.Second)
	select {
	case <-stopped:
	case <-timer.C:
		t.Fatal("refresh input waited for the writer to close")
	}
}
