package main

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func newAutostartTestKey(t *testing.T) string {
	t.Helper()
	path := `Software\BufferAutostartTest-` + rand.Text()
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil && !errors.Is(err, registry.ErrNotExist) {
			t.Errorf("delete test key: %v", err)
		}
	})
	return path
}

func TestAutostartRegistration(t *testing.T) {
	path := newAutostartTestKey(t)
	const oldExe = `C:\Old Location\Buffer.exe`
	const exe = `C:\Program Files\Büffer\Buffer.exe`
	const command = `"C:\Program Files\Büffer\Buffer.exe"`

	check := func(exe string, want bool) {
		t.Helper()
		if got, err := readAutostart(path, exe); err != nil || got != want {
			t.Fatalf("readAutostart(%q) = %v, %v; want %v, nil", exe, got, err, want)
		}
	}
	disable := func() {
		t.Helper()
		if err := removeAutostart(path); err != nil {
			t.Fatal(err)
		}
	}
	check(exe, false)
	disable()
	if key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE); !errors.Is(err, registry.ErrNotExist) {
		if err == nil {
			key.Close()
		}
		t.Fatalf("checking or disabling a missing registration should leave the key absent, got %v", err)
	}

	if err := writeAutostart(path, oldExe); err != nil {
		t.Fatal(err)
	}
	check(oldExe, true)
	check(exe, false)
	if err := writeAutostart(path, exe); err != nil {
		t.Fatal(err)
	}
	check(oldExe, false)
	check(`c:\PROGRAM FILES\BÜFFER\buffer.EXE`, true)

	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	if got, kind, err := key.GetStringValue("Buffer"); err != nil || kind != registry.SZ || got != command {
		t.Fatalf("Buffer registration = %q (%d), %v; want REG_SZ %q", got, kind, err, command)
	}
	if err := key.SetStringValue("Unrelated", "keep me"); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{exe, command + " -pair", ""} {
		if err := key.SetStringValue("Buffer", invalid); err != nil {
			t.Fatal(err)
		}
		check(exe, false)
	}
	if err := key.SetExpandStringValue("Buffer", command); err != nil {
		t.Fatal(err)
	}
	check(exe, false)
	if err := key.SetDWordValue("Buffer", 1); err != nil {
		t.Fatal(err)
	}
	check(exe, false)

	disable()
	disable()
	check(exe, false)
	if _, _, err := key.GetValue("Buffer", nil); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("Buffer value should be absent after disabling, got %v", err)
	}
	if got, _, err := key.GetStringValue("Unrelated"); err != nil || got != "keep me" {
		t.Fatalf("unrelated value = %q, %v; want it unchanged", got, err)
	}
}

func TestAutostartRunCommandLimit(t *testing.T) {
	path := newAutostartTestKey(t)
	// 260 UTF-16 code units with the quotes and a surrogate pair for 😀.
	atLimit := `C:\` + strings.Repeat("a", 100) + `\` + strings.Repeat("b", 148) + "😀.exe"
	if err := writeAutostart(path, atLimit); err != nil {
		t.Fatalf("enable at the Run limit: %v", err)
	}
	if err := writeAutostart(path, atLimit+"x"); err == nil {
		t.Fatal("enable above the Run limit succeeded")
	}
	if got, err := readAutostart(path, atLimit); err != nil || !got {
		t.Fatalf("registration after rejected update = %v, %v; want true, nil", got, err)
	}
}
