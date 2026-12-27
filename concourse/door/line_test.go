package door

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/concourse/entrance"
	"github.com/sofmon/farcast/concourse/internal/memnet"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/sitecert/sitecerttest"
)

// greeting is a real first message of a visitor, filled up to n bytes with the
// padding extension (RFC 7685). The door has to answer it.
func greeting(t *testing.T, n int) []byte {
	t.Helper()
	a, b := memnet.Pipe("", "")
	go func() { _ = tls.Client(a, &tls.Config{ServerName: site, InsecureSkipVerify: true}).Handshake() }()
	raw := make([]byte, 5)
	if _, err := io.ReadFull(b, raw); err != nil {
		t.Fatal(err)
	}
	raw = append(raw, make([]byte, int(raw[3])<<8+int(raw[4]))...)
	if _, err := io.ReadFull(b, raw[5:]); err != nil {
		t.Fatal(err)
	}
	_ = b.Close()

	at := 5 + 4 + 2 + 32                       // the record, the message, the version, a random number
	at += 1 + int(raw[at])                     // the session
	at += 2 + int(raw[at])<<8 + int(raw[at+1]) // the ciphers
	at += 1 + int(raw[at])                     // the compression
	if fill := n - len(raw) - 4; fill > 0 {
		raw = append(raw, 0, 21, byte(fill>>8), byte(fill))
		raw = append(raw, make([]byte, fill)...)
	}
	put := func(at, bytes, v int) {
		for i := range bytes {
			raw[at+i] = byte(v >> (8 * (bytes - 1 - i)))
		}
	}
	put(at, 2, len(raw)-at-2)
	put(6, 3, len(raw)-9)
	put(3, 2, len(raw)-5)
	return raw
}

// TestTheEntranceAndTheDoor: strangers send large greetings, as many as the
// speed of all visitors has room for, and never go on. A door that answers them
// must not cost the honest ones their places or their turn.
func TestTheEntranceAndTheDoor(t *testing.T) {
	const (
		strangers = 30 // addresses
		rate      = 80 // connections a second, of all of them together
		visits    = 20
	)
	page := strings.Repeat("a page ", 300)
	app := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, page) })
	h := build(t, app)
	old := time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC) // when a test's clock begins
	crt, key := h.authority.Issue(t, site, old, old.AddDate(5, 0, 0))
	sitecerttest.Put(t, h.files.certificates, site, crt, key)
	large := greeting(t, 16<<10)

	synctest.Test(t, func(t *testing.T) {
		h.places = newPlaces(connections)
		h.app.transport.DialContext = inMemory(t, app)
		h.app.transport.DisableKeepAlives = true
		door := memnet.NewFront()
		ctx, stop := context.WithCancel(context.Background())
		closed := make(chan error, 1)
		go func() { closed <- h.Serve(ctx, door) }()

		e := entrance.New(entrance.Options{
			Take: func(int) bool { return true }, Cost: lease.Charge,
			Dial: func(ctx context.Context, _ entrance.Destination, _ bool) (net.Conn, error) {
				ours, theirs := memnet.Pipe("10.0.0.1:1", "10.0.0.9:10443")
				select {
				case door.In <- theirs:
					return ours, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			},
		})
		e.SetSpeed(10)
		e.SetTable(entrance.Table{Revision: 1, Hostnames: map[string]entrance.Destination{site: {Namespace: "site", Application: "web"}}})
		e.SetSeen(site, true)
		encrypted, plain := memnet.NewFront(), memnet.NewFront()
		ended := e.Open(encrypted, plain)
		// Whoever comes in the moment in which the entrance closes finds nobody there.
		over := make(chan struct{})
		come := func(from string) *memnet.Side {
			ours, theirs := memnet.Pipe("203.0.113.1:443", from+":5000")
			select {
			case encrypted.In <- ours:
			case <-over:
				_ = ours.Close()
			}
			return theirs
		}

		var all, honest sync.WaitGroup
		all.Go(func() {
			for i := 0; ; i++ {
				select {
				case <-over:
					return
				default:
				}
				all.Go(func() {
					c := come(fmt.Sprintf("198.51.100.%d", 1+i%strangers))
					defer func() { _ = c.Close() }()
					_, _ = c.Write(large)
					_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
					_, _ = io.Copy(io.Discard, c)
				})
				time.Sleep(time.Second / rate)
			}
		})
		time.Sleep(15 * time.Second)
		for i := range visits {
			honest.Go(func() {
				began := time.Now()
				c := tls.Client(come(fmt.Sprintf("203.0.113.%d", 10+i)), &tls.Config{ServerName: site, InsecureSkipVerify: true})
				defer func() { _ = c.Close() }()
				_ = c.SetDeadline(began.Add(time.Minute))
				_, _ = io.WriteString(c, "GET / HTTP/1.1\r\nHost: "+site+"\r\nConnection: close\r\n\r\n")
				got, err := io.ReadAll(c)
				if err != nil || !strings.Contains(string(got), page) || time.Since(began) > 5*time.Second {
					t.Errorf("visitor %d got %d bytes after %v: %v", i, len(got), time.Since(began), err)
				}
			})
			time.Sleep(time.Second)
		}
		honest.Wait()
		close(over)
		e.Shut()
		if err := <-ended; err != nil {
			t.Error(err)
		}
		all.Wait()
		stop()
		if err := <-closed; err != nil {
			t.Error(err)
		}
		h.app.transport.CloseIdleConnections()
	})
}
