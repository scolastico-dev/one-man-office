package webterm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// serveLocations exposes the terminal's websocket at /terminal with the
// location rule; multiple says whether the rule is off.
func serveLocations(t *testing.T, term *Terminal, multiple func() bool) *httptest.Server {
	t.Helper()
	limit := NewConnectionLimit(16)
	mux := http.NewServeMux()
	mux.HandleFunc("/terminal", func(w http.ResponseWriter, r *http.Request) {
		term.ServeWebSocket(r.Context(), w, r, limit, WithLocationRule(multiple))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func dialLocation(t *testing.T, ctx context.Context, server *httptest.Server, location string) *websocket.Conn {
	t.Helper()
	url := strings.Replace(server.URL, "http://", "ws://", 1) + "/terminal"
	if location != "" {
		url += "?location=" + location
	}
	c, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{Subprotocols: []string{"omo"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func expectFrame(t *testing.T, ctx context.Context, c *websocket.Conn, kind websocket.MessageType, want string) {
	t.Helper()
	got, data, err := c.Read(ctx)
	if err != nil || got != kind || string(data) != want {
		t.Fatalf("frame = %v %q %v, want %v %q", got, data, err, kind, want)
	}
}

func off() bool { return false }

func TestSecondLocationIsHeldAndGetsNoOutput(t *testing.T) {
	term := Own("held", terminalFixture(t), nil)
	server := serveLocations(t, term, off)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := dialLocation(t, ctx, server, "tab-a")
	expectReplayEnd(t, ctx, first)
	second := dialLocation(t, ctx, server, "tab-b")
	expectFrame(t, ctx, second, websocket.MessageText, heldFrame)

	term.publish([]byte("live"))
	expectFrame(t, ctx, first, websocket.MessageBinary, "live")
	// Nothing of "live" reached the held location: the takeover answers with
	// the control frame first, then the whole history.
	if err := second.Write(ctx, websocket.MessageText, []byte(`{"type":"takeover"}`)); err != nil {
		t.Fatal(err)
	}
	expectFrame(t, ctx, second, websocket.MessageText, controlFrame)
	expectFrame(t, ctx, second, websocket.MessageBinary, "live")
	expectReplayEnd(t, ctx, second)
	expectFrame(t, ctx, first, websocket.MessageText, heldFrame)
}

func TestTakeoverMovesResizeToTheNewLocationAndCanBeTakenBack(t *testing.T) {
	p := terminalFixture(t)
	term := Own("resize", p, nil)
	server := serveLocations(t, term, off)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := dialLocation(t, ctx, server, "tab-a")
	expectReplayEnd(t, ctx, a)
	b := dialLocation(t, ctx, server, "tab-b")
	expectFrame(t, ctx, b, websocket.MessageText, heldFrame)

	// The held location's size is not the terminal's size.
	if err := b.Write(ctx, websocket.MessageText, []byte(`{"rows":50,"cols":150}`)); err != nil {
		t.Fatal(err)
	}
	if err := b.Write(ctx, websocket.MessageText, []byte(`{"type":"takeover"}`)); err != nil {
		t.Fatal(err)
	}
	expectFrame(t, ctx, b, websocket.MessageText, controlFrame)
	expectReplayEnd(t, ctx, b)
	expectFrame(t, ctx, a, websocket.MessageText, heldFrame)
	// The old location's size is ignored now; its take-back comes after it.
	if err := a.Write(ctx, websocket.MessageText, []byte(`{"rows":41,"cols":121}`)); err != nil {
		t.Fatal(err)
	}
	if err := a.Write(ctx, websocket.MessageText, []byte(`{"type":"takeover"}`)); err != nil {
		t.Fatal(err)
	}
	expectFrame(t, ctx, a, websocket.MessageText, controlFrame)
	expectReplayEnd(t, ctx, a)
	expectFrame(t, ctx, b, websocket.MessageText, heldFrame)
	if err := a.Write(ctx, websocket.MessageText, []byte(`{"rows":40,"cols":120}`)); err != nil {
		t.Fatal(err)
	}
	got := waitForResizeCalls(p, 1)
	if len(got) != 1 || got[0] != [2]uint16{40, 120} {
		t.Fatalf("resize calls = %v, want only the holder's 40x120", got)
	}
}

func TestAReconnectOfTheHoldingLocationReplacesItsOldConnection(t *testing.T) {
	term := Own("again", terminalFixture(t), nil)
	server := serveLocations(t, term, off)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	old := dialLocation(t, ctx, server, "tab-a")
	expectReplayEnd(t, ctx, old)
	again := dialLocation(t, ctx, server, "tab-a")
	expectReplayEnd(t, ctx, again)
	if _, _, err := old.Read(ctx); err == nil {
		t.Fatal("the old connection of the same location is still open")
	}
	term.publish([]byte("x"))
	expectFrame(t, ctx, again, websocket.MessageBinary, "x")
}

func TestSeveralLocationsAreLiveWhenTheRuleIsOff(t *testing.T) {
	term := Own("many", terminalFixture(t), nil)
	server := serveLocations(t, term, func() bool { return true })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := dialLocation(t, ctx, server, "tab-a")
	expectReplayEnd(t, ctx, a)
	b := dialLocation(t, ctx, server, "tab-b")
	expectReplayEnd(t, ctx, b)
	term.publish([]byte("x"))
	expectFrame(t, ctx, a, websocket.MessageBinary, "x")
	expectFrame(t, ctx, b, websocket.MessageBinary, "x")
}

func TestAConnectionWithoutLocationIsNotRestricted(t *testing.T) {
	term := Own("anon", terminalFixture(t), nil)
	server := serveLocations(t, term, off)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := dialLocation(t, ctx, server, "tab-a")
	expectReplayEnd(t, ctx, a)
	b := dialLocation(t, ctx, server, "")
	expectReplayEnd(t, ctx, b)
}
