package delivery

import (
	"crypto/cipher"
	"crypto/rand"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

const (
	phoneNameAAD   = "buffer/phone-name/v1"
	pairConfirmAAD = "buffer/pair-confirm/v1"
)

func ValidPhoneName(name string) bool {
	return name != "" && len(name) <= 256 && utf8.ValidString(name) &&
		utf8.RuneCountInString(name) <= 64 && strings.TrimSpace(name) == name &&
		strings.IndexFunc(name, func(r rune) bool {
			return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
		}) == -1
}

func receivePush(g cipher.AEAD, data []byte, write, recordPhone func(string) error, confirmPair func(string) bool) bool {
	n := g.NonceSize()
	if len(data) < n+g.Overhead() {
		return false
	}
	nonce, ciphertext := data[:n], data[n:]
	if plain, err := g.Open(nil, nonce, ciphertext, nil); err == nil {
		return write != nil && utf8.Valid(plain) && write(string(plain)) == nil
	}
	// Optional events use distinct AAD, so older clients reject them rather than writing clipboard text.
	if confirmPair != nil && len(ciphertext) == g.Overhead()+32 {
		if plain, err := g.Open(nil, nonce, ciphertext, []byte(pairConfirmAAD)); err == nil {
			return confirmPair(string(plain))
		}
	}
	if recordPhone == nil || len(ciphertext) > g.Overhead()+256 {
		return false
	}

	plain, err := g.Open(nil, nonce, ciphertext, []byte(phoneNameAAD))
	return err == nil && ValidPhoneName(string(plain)) && recordPhone(string(plain)) == nil
}

type request struct {
	Pull bool
	ID   string
	Data []byte
}

type ReceiptFailure string

const (
	FailureBusy    ReceiptFailure = "busy"
	FailureTimeout ReceiptFailure = "timeout"
)

// Receipt acknowledges one request. Older relays use OK and ignore Failure.
type Receipt struct {
	ID      string         `json:"id"`
	OK      bool           `json:"ok"`
	Data    []byte         `json:"data,omitempty"`
	Failure ReceiptFailure `json:"failure,omitempty"`
}

// Receiver serializes desktop operations across reconnects. A timed-out native
// operation may still be running; a new connection must not start another one.
type Receiver struct {
	g         cipher.AEAD
	write     func(string) error
	read      func() (string, error)
	phone     func(string) error
	confirm   func(string) bool
	slot      chan struct{}
	log       func(string)
	opTimeout time.Duration
}

func NewReceiver(g cipher.AEAD, write func(string) error, read func() (string, error), phone func(string) error, confirm func(string) bool, log func(string)) *Receiver {
	return &Receiver{g: g, write: write, read: read, phone: phone, confirm: confirm,
		slot: make(chan struct{}, 1), log: log, opTimeout: 4 * time.Second}
}

func (r *Receiver) event(message string) {
	if r.log != nil {
		r.log(message)
	}
}

func (r *Receiver) handle(m request) Receipt {
	res := Receipt{ID: m.ID}
	if !m.Pull {
		res.OK = receivePush(r.g, m.Data, r.write, r.phone, r.confirm)
		return res
	}
	g := r.g
	if r.read == nil || len(m.Data) != g.NonceSize()+g.Overhead() {
		return res
	}
	if _, err := g.Open(nil, m.Data[:g.NonceSize()], m.Data[g.NonceSize():], []byte("buffer/pull/v1")); err != nil {
		return res
	}
	value, err := r.read()
	if err == nil && len(value) > 0 && len(value) <= 65536 {
		nonce := make([]byte, g.NonceSize())
		rand.Read(nonce)
		res.Data = g.Seal(nonce, nonce, []byte(value), m.Data)
		res.OK = true
	}
	return res
}

// Receive handles one connection. Reuse the same Receiver on reconnect.
func (r *Receiver) Receive(c *websocket.Conn) error {
	done := make(chan struct{})
	defer close(done)
	defer c.Close()
	c.SetReadLimit(96 << 10)
	c.SetReadDeadline(time.Now().Add(70 * time.Second))
	pong := c.PingHandler()
	c.SetPingHandler(func(data string) error {
		if err := c.SetReadDeadline(time.Now().Add(70 * time.Second)); err != nil {
			return err
		}
		return pong(data)
	})
	requests := make(chan request)
	readErr := make(chan error, 1)
	go func() {
		for {
			var m request
			if err := c.ReadJSON(&m); err != nil {
				readErr <- err
				return
			}
			select {
			case requests <- m:
			case <-done:
				return
			}
		}
	}()

	ack := func(res Receipt) error {
		c.SetWriteDeadline(time.Now().Add(3 * time.Second))
		return c.WriteJSON(res)
	}
	var pending <-chan Receipt
	var pendingID string
	var timer *time.Timer
	var deadline <-chan time.Time
	clearPending := func() {
		timer.Stop()
		pending, pendingID, deadline, timer = nil, "", nil, nil
	}
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case err := <-readErr:
			return err
		case <-deadline:
			r.event("operation timed out")
			res := Receipt{ID: pendingID, Failure: FailureTimeout}
			// Discard the eventual result, but let the worker release the slot
			// only after the operation really returns.
			clearPending()
			if err := ack(res); err != nil {
				return err
			}
		case res := <-pending:
			clearPending()
			if err := ack(res); err != nil {
				return err
			}
		case m := <-requests:
			if pending == nil {
				select {
				case r.slot <- struct{}{}:
					result := make(chan Receipt, 1)
					pending, pendingID = result, m.ID
					timer = time.NewTimer(r.opTimeout)
					deadline = timer.C
					go func() {
						res := r.handle(m)
						<-r.slot
						result <- res
					}()
					continue
				default:
				}
			}
			r.event("request rejected; previous operation still running")
			if err := ack(Receipt{ID: m.ID, Failure: FailureBusy}); err != nil {
				return err
			}
		}
	}
}

func Receive(c *websocket.Conn, g cipher.AEAD, write func(string) error, read func() (string, error), phone func(string) error, confirm func(string) bool) error {
	return NewReceiver(g, write, read, phone, confirm, nil).Receive(c)
}
