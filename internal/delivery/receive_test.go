package delivery

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSlowOperationKeepsReadingAndDoesNotOverlapReconnect(t *testing.T) {
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var writes atomic.Int32
	r := NewReceiver(g, func(string) error {
		if writes.Add(1) == 1 {
			close(started)
			<-release
		}
		return nil
	}, nil, nil, nil, nil)
	r.opTimeout = time.Second

	open := func() (*websocket.Conn, <-chan error) {
		t.Helper()
		accept := make(chan *websocket.Conn, 1)
		upgrader := websocket.Upgrader{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if c, err := upgrader.Upgrade(w, req, nil); err == nil {
				accept <- c
			}
		}))
		t.Cleanup(server.Close)
		client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { client.Close() })
		var peer *websocket.Conn
		select {
		case peer = <-accept:
		case <-time.After(3 * time.Second):
			t.Fatal("upgrade did not deliver a peer")
		}
		t.Cleanup(func() { peer.Close() })
		done := make(chan error, 1)
		go func() { done <- r.Receive(client) }()
		return peer, done
	}
	push := func(c *websocket.Conn, id string) {
		t.Helper()
		nonce := make([]byte, g.NonceSize())
		rand.Read(nonce)
		if err := c.WriteJSON(request{ID: id, Data: g.Seal(nonce, nonce, []byte("test"), nil)}); err != nil {
			t.Fatal(err)
		}
	}

	first, disconnected := open()
	push(first, "slow")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("clipboard callback did not start")
	}
	pong := make(chan string, 1)
	type reply struct {
		receipt Receipt
		err     error
	}
	read := make(chan reply, 1)
	first.SetPongHandler(func(payload string) error { pong <- payload; return nil })
	go func() {
		var res Receipt
		err := first.ReadJSON(&res)
		read <- reply{res, err}
	}()
	if err := first.WriteControl(websocket.PingMessage, []byte("probe"), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-pong:
		if got != "probe" {
			t.Fatal("unexpected pong")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("blocked clipboard operation prevented heartbeat")
	}
	select {
	case got := <-read:
		if got.err != nil || got.receipt.ID != "slow" || got.receipt.OK || got.receipt.Failure != FailureTimeout {
			t.Fatalf("slow operation receipt = %+v, %v; want timeout", got.receipt, got.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("peer did not receive a timeout receipt")
	}
	first.Close()
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("receiver did not notice the connection close")
	}

	second, _ := open()
	readAck := func(id string, ok bool, failure ReceiptFailure) {
		t.Helper()
		var res Receipt
		second.SetReadDeadline(time.Now().Add(3 * time.Second))
		if err := second.ReadJSON(&res); err != nil || res.ID != id || res.OK != ok || res.Failure != failure {
			t.Fatalf("receipt = %+v, %v; want id=%s ok=%t failure=%s", res, err, id, ok, failure)
		}
	}
	push(second, "while-blocked")
	readAck("while-blocked", false, FailureBusy)
	if writes.Load() != 1 {
		t.Fatal("a second operation ran while the original callback was blocked")
	}
	unblock()
	for deadline := time.Now().Add(3 * time.Second); len(r.slot) != 0; {
		if time.Now().After(deadline) {
			t.Fatal("the original callback did not release its slot")
		}
		time.Sleep(time.Millisecond)
	}
	push(second, "after-reconnect")
	readAck("after-reconnect", true, "")
	if writes.Load() != 2 {
		t.Fatal("fresh transfer did not reach the clipboard callback")
	}
}
