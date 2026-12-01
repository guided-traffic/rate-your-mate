package services

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gorillaws "github.com/gorilla/websocket"
	"github.com/guided-traffic/rate-your-mate/backend/database"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

// TestMain pins the time zone to UTC (see repository_test.go) and makes the
// default transport refuse every non-loopback host, so a client without an
// explicit stub fails instead of reaching Steam.
func TestMain(m *testing.M) {
	time.Local = time.UTC
	log.SetOutput(io.Discard)
	http.DefaultTransport = loopbackOnly{base: http.DefaultTransport}
	os.Exit(m.Run())
}

type loopbackOnly struct{ base http.RoundTripper }

func (l loopbackOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return l.base.RoundTrip(req)
	}
	return nil, fmt.Errorf("network access is disabled in tests: %s", req.URL.Host)
}

// redirectTransport sends every request, whatever its host, to srv. It lets
// code that builds URLs from constants (api.steampowered.com, the Steam CDN)
// talk to a stub. The original host is kept in X-Original-Host.
type redirectTransport struct{ target *url.URL }

func (rt redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set("X-Original-Host", req.URL.Host)
	r.URL.Scheme = rt.target.Scheme
	r.URL.Host = rt.target.Host
	r.Host = rt.target.Host
	return http.DefaultTransport.RoundTrip(r)
}

// stubClient returns an HTTP client whose requests all end up at handler.
func stubClient(t *testing.T, handler http.Handler) *http.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{
		Transport: redirectTransport{target: u},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func initDB(t *testing.T) {
	t.Helper()
	if err := database.Init(database.Config{
		Type:       database.DBTypeSQLite,
		SQLitePath: filepath.Join(t.TempDir(), "test.db"),
	}); err != nil {
		t.Fatalf("database.Init: %v", err)
	}
	t.Cleanup(func() { database.Close() })
}

// watcher is a WebSocket client connected to a running hub.
type watcher struct {
	t    *testing.T
	conn *gorillaws.Conn
}

// runningHub starts a hub and connects one WebSocket client to it.
func runningHub(t *testing.T) (*websocket.Hub, *watcher) {
	t.Helper()
	hub := websocket.NewHub()
	go hub.Run()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		websocket.ServeWs(hub, w, r, 1, "76561198000000001", "watcher")
	}))
	t.Cleanup(srv.Close)

	conn, _, err := gorillaws.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for hub.GetConnectedUserCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("client not registered")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return hub, &watcher{t: t, conn: conn}
}

// next returns the next message of the given type, skipping others.
func (w *watcher) next(msgType string) []byte {
	w.t.Helper()
	if err := w.conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		w.t.Fatal(err)
	}
	for {
		_, data, err := w.conn.ReadMessage()
		if err != nil {
			w.t.Fatalf("waiting for %s: %v", msgType, err)
		}
		if strings.Contains(string(data), `"type":"`+msgType+`"`) {
			return data
		}
	}
}

// expectSilence fails if any message arrives within d. A read timeout breaks
// the connection, so this must be the last read on the watcher.
func (w *watcher) expectSilence(d time.Duration) {
	w.t.Helper()
	if err := w.conn.SetReadDeadline(time.Now().Add(d)); err != nil {
		w.t.Fatal(err)
	}
	if _, data, err := w.conn.ReadMessage(); err == nil {
		w.t.Fatalf("unexpected message %s", data)
	}
}
