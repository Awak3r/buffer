package main

import (
	"buffer/internal/delivery"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestOperationTimeoutAndBusy(t *testing.T) {
	r := &relay{token: "test"}
	s := httptest.NewServer(r)
	defer s.Close()
	client := s.Client()
	client.Timeout = 10 * time.Second
	b, _ := aes.NewCipher(make([]byte, 32))
	g, _ := cipher.NewGCM(b)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var reads, writes atomic.Int32
	desk := delivery.NewReceiver(g, func(string) error {
		writes.Add(1)
		return nil
	}, func() (string, error) {
		reads.Add(1)
		<-release
		return "clipboard text", nil
	}, nil, nil, nil)

	connect := func() (*websocket.Conn, *peer) {
		t.Helper()
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(s.URL, "http")+"/desktop", http.Header{"Authorization": {"Bearer test"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		for deadline := time.Now().Add(3 * time.Second); ; {
			r.mu.Lock()
			p := r.pc
			r.mu.Unlock()
			if p != nil {
				go desk.Receive(c)
				return c, p
			}
			if time.Now().After(deadline) {
				t.Fatal("desktop peer did not register")
			}
			time.Sleep(time.Millisecond)
		}
	}
	post := func(path, plaintext, aad string) (int, string) {
		t.Helper()
		nonce := make([]byte, g.NonceSize())
		rand.Read(nonce)
		body := g.Seal(nonce, nonce, []byte(plaintext), []byte(aad))
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer test")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, strings.TrimSpace(string(data))
	}
	check := func(path, text, aad string, want int) {
		t.Helper()
		if code, body := post(path, text, aad); code != want {
			t.Errorf("POST %s: HTTP %d (%s), want %d", path, code, body, want)
		}
	}

	first, p := connect()
	check("/pull", "", "buffer/pull/v1", http.StatusGatewayTimeout)
	if reads.Load() != 1 {
		t.Fatal("the timed-out pull never started")
	}
	check("/clip", "blocked before reconnect", "", http.StatusConflict)
	first.Close()
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("relay did not unregister disconnected peer")
	}
	connect()
	check("/clip", "blocked push", "", http.StatusConflict)
	check("/pull", "", "buffer/pull/v1", http.StatusConflict)
	if writes.Load() != 0 || reads.Load() != 1 {
		t.Fatal("a new operation ran before the old one finished")
	}
	unblock()
	for deadline := time.Now().Add(3 * time.Second); ; {
		code, body := post("/clip", "after release", "")
		if code == http.StatusNoContent {
			break
		}
		if code != http.StatusConflict || time.Now().After(deadline) {
			t.Fatalf("delivery did not recover: HTTP %d (%s)", code, body)
		}
		time.Sleep(time.Millisecond)
	}
	if writes.Load() != 1 {
		t.Fatalf("successful write count = %d, want 1", writes.Load())
	}
}
