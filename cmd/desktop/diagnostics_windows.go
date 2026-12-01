package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const diagnosticLimit = 64 << 10

// Diagnostic events are fixed labels and durations, never raw transport errors or user data.
func startDiagnostics(pairPath string) (event func(string), flush func()) {
	path := filepath.Join(filepath.Dir(pairPath), "diagnostics.log")
	queue := make(chan string, 64)
	done := make(chan struct{})
	var mu sync.Mutex
	stopped := false
	go func() {
		defer close(done)
		writeDiagnostics(path, queue)
	}()
	event = func(message string) {
		line := time.Now().Format(time.RFC3339) + " " + message + "\n"
		mu.Lock()
		defer mu.Unlock()
		if stopped {
			return
		}
		select {
		case queue <- line:
		default:
		}
	}
	flush = func() {
		mu.Lock()
		if !stopped {
			stopped = true
			close(queue)
		}
		mu.Unlock()
		// Diagnostic I/O must not prevent the app from closing.
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}
	return event, flush
}

func writeDiagnostics(path string, queue <-chan string) {
	// O_APPEND on Windows does not grant the access needed to truncate the file.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return
	}
	for line := range queue {
		if size+int64(len(line)) > diagnosticLimit {
			if f.Truncate(0) != nil {
				return
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return
			}
			size = 0
		}
		n, err := f.WriteString(line)
		if err != nil {
			return
		}
		size += int64(n)
	}
}

func traceOperation(event func(string), name string) func(error) {
	start := time.Now()
	event(name + " started")
	return func(err error) {
		result := "ok"
		if err != nil {
			result = "failed"
		}
		event(fmt.Sprintf("%s %s (%s)", name, result, time.Since(start).Round(time.Millisecond)))
	}
}
