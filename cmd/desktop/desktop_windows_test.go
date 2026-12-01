package main

import (
	"buffer/internal/delivery"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	qr "github.com/skip2/go-qrcode"
)

func testPairing() pairing {
	return pairing{
		URL:   "https://clip.example.test:8443",
		Token: strings.Repeat("a", 32),
		Key:   base64.StdEncoding.EncodeToString(make([]byte, 32)),
	}
}

func TestTrayIcon(t *testing.T) {
	for _, art := range []struct {
		size int
		png  []byte
	}{{16, trayIcon16}, {32, trayIcon32}} {
		img, err := png.Decode(bytes.NewReader(art.png))
		if err != nil || img.Bounds().Dx() != art.size || img.Bounds().Dy() != art.size {
			t.Fatalf("invalid %d px tray PNG: %v", art.size, err)
		}
		for _, pixel := range []struct {
			x, y int
			want color.NRGBA
		}{
			{0, 0, color.NRGBA{}},
			{8, 0, color.NRGBA{0x8a, 0x8a, 0x8a, 0xff}},
			{8, 1, color.NRGBA{0x14, 0x14, 0x14, 0xff}},
			{8, 5, color.NRGBA{0xff, 0xff, 0xff, 0xff}},
			{8, 10, color.NRGBA{0xff, 0xff, 0xff, 0xff}},
		} {
			x, y := pixel.x*art.size/16, pixel.y*art.size/16
			if got := color.NRGBAModel.Convert(img.At(x, y)); got != pixel.want {
				t.Errorf("%d px tray PNG at (%d, %d): got %v, want %v", art.size, x, y, got, pixel.want)
			}
		}
		size := uintptr(art.size)
		icon, err := newTrayIcon(size, size)
		if err != nil {
			t.Fatalf("create %d px tray icon: %v", size, err)
		}
		if ok, _, err := destroyIcon.Call(icon); ok == 0 {
			t.Fatalf("destroy %d px tray icon: %v", size, err)
		}
	}
}

func TestPhoneMenuLabel(t *testing.T) {
	if got := phoneMenuLabel(""); got != "Phone: Unknown" {
		t.Errorf("unknown phone label: %q", got)
	}
	if got := phoneMenuLabel("Mia & 李's Phone &&"); got != "Phone: Mia && 李's Phone &&&&" {
		t.Errorf("escaped phone label: %q", got)
	}
}

func TestClientConfig(t *testing.T) {
	p := testPairing()
	endpoint, g, err := p.clientConfig()
	if err != nil || endpoint != "wss://clip.example.test:8443/desktop" || g == nil {
		t.Fatal("valid config did not produce a desktop WebSocket endpoint and cipher")
	}
	for _, tc := range []struct {
		name   string
		change func(*pairing)
	}{
		{"insecure URL", func(p *pairing) { p.URL = "http://clip.example.test" }},
		{"URL credentials", func(p *pairing) { p.URL = "https://user:password@clip.example.test" }},
		{"URL path", func(p *pairing) { p.URL += "/clip" }},
		{"URL query", func(p *pairing) { p.URL += "?" }},
		{"invalid port", func(p *pairing) { p.URL = "https://clip.example.test:65536" }},
		{"short token", func(p *pairing) { p.Token = "short" }},
		{"invalid token", func(p *pairing) { p.Token += "\n" }},
		{"invalid key", func(p *pairing) { p.Key = "!" }},
		{"wrong key size", func(p *pairing) { p.Key = base64.StdEncoding.EncodeToString(make([]byte, 16)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := testPairing()
			tc.change(&p)
			if _, _, err := p.clientConfig(); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestNewPairing(t *testing.T) {
	p, err := newPairing("  https://clip.example.test/  ", " "+testPairing().Token+" ")
	if err != nil {
		t.Fatal(err)
	}
	if p.URL != "https://clip.example.test" || p.Token != testPairing().Token {
		t.Fatal("setup did not normalize the input")
	}
	if _, _, err := p.clientConfig(); err != nil {
		t.Fatal("setup did not produce valid desktop credentials")
	}
	for _, text := range []string{"short", p.Token + "\ninvalid"} {
		if _, err := newPairing(p.URL, text); err == nil {
			t.Fatal("setup accepted an invalid token")
		}
	}
}

func TestPairingQR(t *testing.T) {
	for _, tc := range []struct {
		name, hostname, want string
		longToken            bool
	}{
		{name: "normal", hostname: "Desk_01.Home-PC", want: "Desk_01.Home-PC"},
		{name: "63 characters", hostname: strings.Repeat("X", 63), want: strings.Repeat("X", 63)},
		{name: "too long", hostname: strings.Repeat("X", 64)},
		{name: "absent"},
		{name: "space", hostname: "Desk PC"},
		{name: "non-ASCII", hostname: "Désktop"},
		{name: "punctuation", hostname: "Desk/PC"},
		{name: "limited capacity", hostname: strings.Repeat("X", 63), longToken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := testPairing()
			if tc.longToken {
				p.Token = strings.Repeat("a", 2210)
			}
			nonce := "0123456789abcdef0123456789abcdef"
			if tc.longToken {
				nonce = ""
			}
			bitmap, err := encodePairingQR(p, tc.hostname, nonce)
			if err != nil {
				t.Fatal(err)
			}
			stored, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			payload := string(stored)
			if tc.want != "" {
				payload = strings.TrimSuffix(payload, "}") + `,"device_name":"` + tc.want + `"}`
			}
			if nonce != "" {
				payload = strings.TrimSuffix(payload, "}") + `,"pairing_nonce":"` + nonce + `"}`
			}
			code, err := qr.New(payload, qr.Medium)
			if err != nil || !reflect.DeepEqual(bitmap, code.Bitmap()) {
				t.Fatal("QR did not encode the expected payload")
			}
			for y, row := range bitmap {
				for x, set := range row {
					if set && (x < 4 || y < 4 || x >= len(row)-4 || y >= len(bitmap)-4) {
						t.Fatal("QR quiet zone was not blank")
					}
				}
			}
		})
	}
}

func TestPairingStorage(t *testing.T) {
	name := filepath.Join(t.TempDir(), "Buffer", "pair.bin")
	if _, err := loadPairing(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing pairing was not detected")
	}
	p := testPairing()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal("could not encode test pairing")
	}
	if err := savePairing(name, b); err != nil {
		t.Fatalf("could not save DPAPI pairing: %v", err)
	}
	if err := savePairing(name, b); !errors.Is(err, os.ErrExist) {
		t.Fatal("existing pairing was not protected against overwrite")
	}
	if got, err := loadPairing(name); err != nil || got != p {
		t.Fatal("could not round-trip the DPAPI pairing")
	}
	if err := os.WriteFile(name, []byte("invalid DPAPI data"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadPairing(name); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid pairing was not distinguished from missing pairing")
	}
}

func TestClaimInstance(t *testing.T) {
	name := filepath.Join(t.TempDir(), "pair.bin")
	release, err := claimInstance(name)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := claimInstance(strings.ToUpper(name)); err == nil {
		duplicate()
		release()
		t.Fatal("a second instance claimed the same config")
	}
	release()
	release, err = claimInstance(name)
	if err != nil {
		t.Fatal("config could not be claimed again after exit")
	}
	release()
}

func TestClientRejectsPhoneNameWithoutRecorder(t *testing.T) {
	p := testPairing()
	_, g, err := p.clientConfig()
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, g.NonceSize())
	rand.Read(nonce)
	data := g.Seal(nonce, nonce, []byte("Test phone"), []byte("buffer/phone-name/v1"))
	receipts := make(chan delivery.Receipt, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		if err := conn.WriteJSON(map[string]any{"id": "phone-name", "data": data}); err != nil {
			return
		}
		var res delivery.Receipt
		if conn.ReadJSON(&res) == nil {
			receipts <- res
		}
	}))
	defer server.Close()
	dialer := websocket.Dialer{TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig, HandshakeTimeout: 2 * time.Second}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runClient(ctx, "wss"+strings.TrimPrefix(server.URL, "https"), p.Token, g, &dialer, func(connectionStatus) {}, nil, nil, func(string) {})
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case res := <-receipts:
		if res.ID != "phone-name" || res.OK || res.Failure != "" {
			t.Fatalf("receipt = %+v, want rejection without a recorder", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client did not acknowledge unsupported phone-name request")
	}
}

func TestClientReconnect(t *testing.T) {
	p := testPairing()
	var attempts atomic.Int32
	upgrader := websocket.Upgrader{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/desktop" || r.Header.Get("Authorization") != "Bearer "+p.Token {
			t.Error("unexpected desktop path or bearer authorization")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		attempt := attempts.Add(1)
		if attempt == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error("test relay could not upgrade desktop connection")
			return
		}
		defer conn.Close()
		if attempt > 2 {
			conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			conn.ReadMessage() // Keep the reconnected socket open until the client is canceled.
		}
	}))
	defer server.Close()
	p.URL = server.URL
	endpoint, g, err := p.clientConfig()
	if err != nil {
		t.Fatal(err)
	}
	dialer := websocket.Dialer{TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig, HandshakeTimeout: 2 * time.Second}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	statuses := make(chan connectionStatus, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runClient(ctx, endpoint, p.Token, g, &dialer, func(status connectionStatus) { statuses <- status }, func(string) error {
			t.Error("unexpected phone-name callback during reconnect test")
			return nil
		}, nil, func(string) {})
	}()
	for _, want := range []connectionStatus{authRejected, connected, retrying, connected} {
		select {
		case got := <-statuses:
			if got != want {
				t.Fatalf("status: got %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %q", want)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("client did not stop with an active socket")
	}
}
