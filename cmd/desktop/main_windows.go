package main

import (
	"buffer/internal/delivery"
	"context"
	"crypto/cipher"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"time"

	"github.com/gorilla/websocket"
)

type connectionStatus uintptr

const (
	connecting connectionStatus = iota
	connected
	retrying
	authRejected
)

func (s connectionStatus) String() string {
	switch s {
	case connected:
		return "Connected"
	case retrying:
		return "Disconnected; retrying"
	case authRejected:
		return "Authorization rejected; retrying"
	default:
		return "Connecting"
	}
}

func runClient(ctx context.Context, endpoint, token string, g cipher.AEAD, dialer *websocket.Dialer, status func(connectionStatus), recordPhone func(string) error, confirmPair func(string) bool, event func(string)) {
	var tracedRecordPhone func(string) error
	if recordPhone != nil {
		tracedRecordPhone = func(name string) (err error) {
			finish := traceOperation(event, "phone name update")
			defer func() { finish(err) }()
			return recordPhone(name)
		}
	}
	receiver := delivery.NewReceiver(g, func(text string) (err error) {
		finish := traceOperation(event, "clipboard write")
		defer func() { finish(err) }()
		return writeClipboard(text)
	}, func() (text string, err error) {
		finish := traceOperation(event, "clipboard read")
		defer func() { finish(err) }()
		return readClipboard()
	}, tracedRecordPhone, confirmPair, event)
	h := http.Header{}
	h.Set("Authorization", "Bearer "+token)
	for ctx.Err() == nil {
		next := retrying
		c, response, err := dialer.DialContext(ctx, endpoint, h)
		if err == nil {
			stop := context.AfterFunc(ctx, func() { c.Close() })
			event("relay connected")
			status(connected)
			err = receiver.Receive(c)
			stop()
			var netErr net.Error
			switch {
			case ctx.Err() != nil:
			case errors.As(err, &netErr) && netErr.Timeout():
				event("relay connection timed out")
			default:
				event("relay connection closed")
			}
		} else if response != nil && (response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden) {
			next = authRejected
			event("relay rejected authorization")
		} else if ctx.Err() == nil {
			event("relay connection attempt failed")
		}
		if ctx.Err() != nil {
			return
		}
		status(next)
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

const pairPhoneLabel = "Pair phone…"

const pairingHelp = "To show the pairing QR, right-click the Buffer icon in the notification area (including hidden icons) and choose “" + pairPhoneLabel + "”."

const invalidPairing = "Buffer could not read or validate %APPDATA%\\Buffer\\pair.bin. " +
	"Restore a valid file, or move it aside and start Buffer again to set up a new pairing."

func main() {
	flags := flag.NewFlagSet("buffer.exe", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	showQR := flags.Bool("pair", false, "show the local pairing QR")
	if err := flags.Parse(os.Args[1:]); err != nil || flags.NArg() != 0 {
		if errors.Is(err, flag.ErrHelp) {
			showMessage(0, "Launch buffer.exe to start Buffer. "+pairingHelp, mbInfo)
		} else {
			showMessage(0, "Unknown arguments. Launch buffer.exe or buffer.exe -pair.", mbError)
		}
		return
	}

	name, err := pairingPath()
	if err != nil {
		showMessage(0, "Buffer could not locate your Windows application data folder.", mbError)
		return
	}
	release, err := claimInstance(name)
	if err != nil {
		showMessage(0, err.Error(), mbError)
		return
	}
	defer release()

	p, err := loadPairing(name)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		showMessage(0, invalidPairing, mbError)
		return
	}
	// Pairing dialogs, the tray window, and the message loop share one Windows thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ui, err := newPairingUI()
	if err != nil {
		showMessage(0, "Buffer could not initialize its Windows interface.", mbError)
		return
	}
	if missing {
		var saved bool
		p, saved, err = ui.setup(name)
		if err != nil {
			showMessage(0, err.Error(), mbError)
			return
		}
		if !saved { // First-run setup was canceled before saving.
			return
		}
	}

	endpoint, g, err := p.clientConfig()
	if err != nil {
		showMessage(0, invalidPairing, mbError)
		return
	}
	event, flushDiagnostics := startDiagnostics(name)
	defer flushDiagnostics()
	event("Buffer started")
	phones := openPhoneCache(name, p)
	defer phones.close()
	if err := runTray(ui, p, phones, missing || *showQR, func(ctx context.Context, status func(connectionStatus), confirmPair func(string) bool) {
		runClient(ctx, endpoint, p.Token, g, websocket.DefaultDialer, status, phones.record, confirmPair, event)
	}); err != nil {
		showMessage(0, "Buffer could not display its notification area icon. Make sure the Windows taskbar is running and try again.", mbError)
	}
}
