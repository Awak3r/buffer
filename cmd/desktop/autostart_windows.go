package main

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	autostartRunKey     = `Software\Microsoft\Windows\CurrentVersion\Run`
	autostartValueName  = "Buffer"
	autostartCommandMax = 260
)

var compareAutostartOrdinal = windows.NewLazySystemDLL("kernel32.dll").NewProc("CompareStringOrdinal")

// autostartEnabled reports our Run registration, not Windows startup policy.
func autostartEnabled() (bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return false, fmt.Errorf("locate Buffer executable: %w", err)
	}
	return readAutostart(autostartRunKey, exe)
}

func setAutostart(enabled bool) error {
	if !enabled {
		return removeAutostart(autostartRunKey)
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate Buffer executable: %w", err)
	}
	return writeAutostart(autostartRunKey, exe)
}

func autostartCommand(exe string) string {
	return `"` + exe + `"`
}

func readAutostart(keyPath, exe string) (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, keyPath, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open Buffer autostart key: %w", err)
	}
	defer key.Close()

	value, kind, err := key.GetStringValue(autostartValueName)
	if errors.Is(err, registry.ErrNotExist) || errors.Is(err, registry.ErrUnexpectedType) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read Buffer autostart value: %w", err)
	}
	if kind != registry.SZ {
		return false, nil
	}
	return sameAutostartCommand(value, autostartCommand(exe))
}

func sameAutostartCommand(value, want string) (bool, error) {
	actual, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return false, fmt.Errorf("encode registered autostart command: %w", err)
	}
	expected, err := windows.UTF16PtrFromString(want)
	if err != nil {
		return false, fmt.Errorf("encode expected autostart command: %w", err)
	}
	// Pass -1 for both lengths (NUL-terminated), and TRUE to ignore case.
	result, _, err := compareAutostartOrdinal.Call(uintptr(unsafe.Pointer(actual)), ^uintptr(0), uintptr(unsafe.Pointer(expected)), ^uintptr(0), 1)
	if result == 0 {
		return false, fmt.Errorf("compare Buffer autostart command: %w", err)
	}
	return result == 2, nil // CSTR_EQUAL
}

func writeAutostart(keyPath, exe string) error {
	command := autostartCommand(exe)
	encoded, err := windows.UTF16FromString(command)
	if err != nil {
		return fmt.Errorf("encode Buffer autostart command: %w", err)
	}
	// Run limits the whole command line, including quotes but not the terminator.
	if len(encoded)-1 > autostartCommandMax {
		return fmt.Errorf("Buffer autostart command exceeds the Windows Run limit of %d characters", autostartCommandMax)
	}

	key, _, err := registry.CreateKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open or create Buffer autostart key: %w", err)
	}
	defer key.Close()
	if err := key.SetStringValue(autostartValueName, command); err != nil {
		return fmt.Errorf("write Buffer autostart value: %w", err)
	}
	return nil
}

func removeAutostart(keyPath string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open Buffer autostart key: %w", err)
	}
	defer key.Close()
	if err := key.DeleteValue(autostartValueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("remove Buffer autostart value: %w", err)
	}
	return nil
}
