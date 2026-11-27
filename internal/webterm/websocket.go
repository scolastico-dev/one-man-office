package webterm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// replayEndFrame follows the replayed history on every attach, also when
// there was nothing to replay.
const replayEndFrame = `{"type":"replay-end"}`

// ConnectionLimit bounds concurrent websocket connections.
type ConnectionLimit struct{ slots chan struct{} }

// NewConnectionLimit allows at most n concurrent connections.
func NewConnectionLimit(n int) *ConnectionLimit {
	return &ConnectionLimit{slots: make(chan struct{}, n)}
}

// heldFrame tells a client that another location holds the terminal: it gets
// no output and its input and size are ignored until it takes over.
const heldFrame = `{"type":"held"}`

// controlFrame tells a client that it holds the terminal now; the whole
// history follows, as on a new attach.
const controlFrame = `{"type":"control"}`

var errHeldElsewhere = errors.New("this terminal is open in another place; take over control there first")

// ServeOption changes how ServeWebSocket treats several locations.
type ServeOption func(*serveConfig)

type serveConfig struct{ multiple func() bool }

// WithLocationRule says whether a terminal may be open in several locations
// at once (asked on every connection). Without this option, or when it
// answers false, a connection that names its location (the query `location`)
// holds the terminal alone: another location is attached as held and takes
// control with a `{"type":"takeover"}` frame. A connection without a location
// is never restricted.
func WithLocationRule(multiple func() bool) ServeOption {
	return func(c *serveConfig) { c.multiple = multiple }
}

// validLocation returns the location a client named, or "" for none or an
// unusable one.
func validLocation(s string) string {
	if s == "" || len(s) > 64 {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return ""
		}
	}
	return s
}

// attachment is a connection that holds, or waits to take, a terminal.
type attachment struct {
	location string
	cancel   context.CancelFunc
	change   chan struct{} // signalled when active changes
	active   bool          // guarded by Terminal.holderMu
}

func (a *attachment) signal() {
	select {
	case a.change <- struct{}{}:
	default:
	}
}

// attach makes a the holder when nobody else holds the terminal or the holder
// is the same location (its older connection is closed); otherwise a waits.
func (i *Terminal) attach(a *attachment) {
	i.holderMu.Lock()
	defer i.holderMu.Unlock()
	cur := i.holder
	if cur == nil || cur.location == a.location {
		if cur != nil {
			cur.cancel()
		}
		i.holder = a
		a.active = true
		return
	}
	a.active = false
}

// take gives control to a; the holder before it waits.
func (i *Terminal) take(a *attachment) {
	i.holderMu.Lock()
	defer i.holderMu.Unlock()
	if i.holder == a {
		return
	}
	old := i.holder
	i.holder = a
	a.active = true
	a.signal()
	if old != nil {
		old.active = false
		old.signal()
	}
}

// release removes a; the terminal has no holder if a was it.
func (i *Terminal) release(a *attachment) {
	i.holderMu.Lock()
	defer i.holderMu.Unlock()
	if i.holder == a {
		i.holder = nil
	}
}

func (i *Terminal) isHolder(a *attachment) bool {
	i.holderMu.Lock()
	defer i.holderMu.Unlock()
	return a.active
}

// ServeWebSocket attaches the request's websocket to the terminal until either
// side ends. A full limit is answered with 429.
func (i *Terminal) ServeWebSocket(parent context.Context, w http.ResponseWriter, r *http.Request, limit *ConnectionLimit, options ...ServeOption) {
	cfg := serveConfig{multiple: func() bool { return false }}
	for _, o := range options {
		o(&cfg)
	}
	if limit != nil {
		select {
		case limit.slots <- struct{}{}:
			defer func() { <-limit.slots }()
		default:
			http.Error(w, "too many terminal connections", http.StatusTooManyRequests)
			return
		}
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"omo"}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	// A message frame carries up to terminalInputLimit bytes of text as JSON.
	c.SetReadLimit(4 * terminalInputLimit)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	// A connection that names its location holds the terminal alone, unless
	// the rule is off or the process ended (its history shows to anyone).
	var att *attachment
	if loc := validLocation(r.URL.Query().Get("location")); loc != "" && i.Info().State != "exited" && !cfg.multiple() {
		att = &attachment{location: loc, cancel: cancel, change: make(chan struct{}, 1)}
		i.attach(att)
		defer i.release(att)
	}
	holding := func() bool { return att == nil || i.isHolder(att) }
	var change <-chan struct{}
	if att != nil {
		change = att.change
	}
	var repaintOnResize atomic.Bool
	var stream <-chan []byte
	var detach func()
	defer func() {
		if detach != nil {
			detach()
		}
	}()
	// What the writer reports: the write of a binary frame (id 0) or of a message.
	type result struct {
		err     error
		message int64
	}
	written := make(chan result, 8)
	acknowledge := func(err error) {
		select {
		case written <- result{err: err}:
		case <-ctx.Done():
		}
	}
	acknowledgeMessage := func(id int64) func(error) {
		return func(err error) {
			select {
			case written <- result{err: err, message: id}:
			case <-ctx.Done():
			}
		}
	}
	// A message that cannot be written is answered, and the connection stays.
	refuseMessage := func(id int64, err error) {
		select {
		case written <- result{err: err, message: id}:
		case <-ctx.Done():
		}
	}
	write := func(kind websocket.MessageType, data []byte) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return c.Write(ctx, kind, data)
	}
	// activate subscribes and sends the history; announce tells the client first
	// that it holds the terminal now (it was held before).
	activate := func(announce bool) error {
		var initial terminalInitial
		initial, stream, detach = i.subscribe()
		repaintOnResize.Store(initial.repaintOnResize)
		if announce {
			if err := write(websocket.MessageText, []byte(controlFrame)); err != nil {
				return err
			}
		}
		if len(initial.prefix) > 0 {
			if err := write(websocket.MessageBinary, initial.prefix); err != nil {
				return err
			}
		}
		if len(initial.replay) > 0 {
			if err := write(websocket.MessageBinary, initial.replay); err != nil {
				return err
			}
		}
		// The browser's emulator answers queries in the replayed history (device
		// attributes, cursor position) as if they were new; the marker lets it
		// drop what it generates until here instead of typing it into the process.
		return write(websocket.MessageText, []byte(replayEndFrame))
	}
	if holding() {
		if err := activate(false); err != nil {
			return
		}
	} else if err := write(websocket.MessageText, []byte(heldFrame)); err != nil {
		return
	}
	go func() {
		defer cancel()
		for {
			kind, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			switch kind {
			case websocket.MessageBinary:
				if !holding() {
					continue
				}
				if err := i.queueInput(data, acknowledge); err != nil {
					return
				}
			case websocket.MessageText:
				var size struct {
					Type  string   `json:"type"`
					ID    int64    `json:"id"`
					Text  string   `json:"text"`
					Parts []string `json:"parts"`
					Keys  string   `json:"keys"`
					Rows  uint16   `json:"rows"`
					Cols  uint16   `json:"cols"`
				}
				if json.Unmarshal(data, &size) != nil {
					return
				}
				if size.Type == "takeover" {
					if att != nil {
						i.take(att)
					}
					continue
				}
				if size.Type == "message" {
					if size.ID <= 0 {
						continue // nobody could be answered; the message is dropped
					}
					if !holding() {
						refuseMessage(size.ID, errHeldElsewhere)
						continue
					}
					parts := size.Parts
					if parts == nil {
						parts = []string{size.Text}
					}
					if err := i.queueMessageParts(parts, size.Keys, acknowledgeMessage(size.ID)); err != nil {
						refuseMessage(size.ID, err)
					}
					continue
				}
				if !validTerminalSize(size.Rows, size.Cols) {
					return
				}
				if !holding() {
					continue
				}
				if repaintOnResize.CompareAndSwap(true, false) {
					if err := i.repaint(size.Rows, size.Cols); err != nil {
						return
					}
				} else if err := i.resize(size.Rows, size.Cols); err != nil {
					return
				}
			}
		}
	}()
	writerDone := i.writerDone
	for {
		// A held connection follows the process's end: its history shows then.
		var ended <-chan struct{}
		if att != nil && stream == nil {
			ended = i.done
		}
		select {
		case <-ctx.Done():
			return
		case <-ended:
			i.release(att)
			i.holderMu.Lock()
			att.active = true
			i.holderMu.Unlock()
			if err := activate(true); err != nil {
				return
			}
		case <-change:
			switch now := holding(); {
			case now && stream == nil:
				if err := activate(true); err != nil {
					return
				}
			case !now && stream != nil:
				detach()
				detach, stream = nil, nil
				if err := write(websocket.MessageText, []byte(heldFrame)); err != nil {
					return
				}
			}
		case <-writerDone:
			select {
			case <-i.stopInput:
				// Normal exit still needs to drain final PTY output.
				writerDone = nil
			default:
				return
			}
		case res := <-written:
			if res.message != 0 {
				ack := struct {
					Type  string `json:"type"`
					ID    int64  `json:"id"`
					Error string `json:"error,omitempty"`
				}{Type: "message-ack", ID: res.message}
				if res.err != nil {
					ack.Error = res.err.Error()
				}
				frame, _ := json.Marshal(ack)
				if err := write(websocket.MessageText, frame); err != nil {
					return
				}
				continue
			}
			if res.err != nil {
				return
			}
			if err := write(websocket.MessageText, []byte(`{"type":"input-ack"}`)); err != nil {
				return
			}
		case data, ok := <-stream:
			if !ok {
				_ = c.Close(websocket.StatusNormalClosure, "terminal stream ended")
				return
			}
			if err := write(websocket.MessageBinary, data); err != nil {
				return
			}
		}
	}
}
