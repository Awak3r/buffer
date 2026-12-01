package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiagnosticLogAppendAndRollover(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostics.log")
	write := func(lines ...string) {
		q := make(chan string, len(lines))
		for _, line := range lines {
			q <- line
		}
		close(q)
		writeDiagnostics(path, q)
	}
	check := func(want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("log contains %d bytes, want %d; read error: %v", len(got), len(want), err)
		}
	}
	old := strings.Repeat("x", diagnosticLimit-1)
	write(old)
	write("\n")
	check(old + "\n")
	write("after rollover\n", "next line\n")
	check("after rollover\nnext line\n")
}

func TestDiagnosticLogFlushesOnShutdown(t *testing.T) {
	dir := t.TempDir()
	event, flush := startDiagnostics(filepath.Join(dir, "pair.bin"))
	event("operation timed out")
	flush()
	event("late operation finished")
	flush()
	b, err := os.ReadFile(filepath.Join(dir, "diagnostics.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(b), " operation timed out\n") || strings.Count(string(b), "\n") != 1 {
		t.Fatalf("unexpected diagnostics after shutdown: %q", b)
	}
}
