package message

import (
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shazow/ssh-chat/set"
)

// Allow a burst after the initial history, but bound a stalled user's backlog.
const (
	backlogThreshold = 2 * HistorySize
	messageTimeout   = 5 * time.Second
	maxPending       = 1024
)
const reHighlight = `\b(%s)\b`
const timestampTimeout = 30 * time.Minute

var ErrUserClosed = errors.New("user closed")

// Join and message times may be identical on coarse system clocks.
var activityOrder atomic.Uint64

// User definition, implemented set Item interface and io.Writer
type User struct {
	Identifier
	OnChange func()
	Ignored  set.Interface
	Focused  set.Interface
	colorIdx int
	joined   time.Time
	activity atomic.Uint64
	screen   io.WriteCloser

	ready   sync.Cond
	pending []Message
	timeout *time.Timer
	closed  bool
	drained chan struct{}

	mu         sync.Mutex
	config     UserConfig
	replyTo    *User     // Set when user gets a /msg, for replying.
	lastMsg    time.Time // When the last message was rendered.
	awayReason string    // Away reason, "" when not away.
	awaySince  time.Time // When away was set, 0 when not away.
}

func NewUser(identity Identifier) *User {
	u := User{
		Identifier: identity,
		config:     DefaultUserConfig,
		joined:     time.Now(),
		Ignored:    set.New(),
		Focused:    set.New(),
	}
	u.ready.L = &u.mu
	u.activity.Store(activityOrder.Add(1))
	u.setColorIdx(rand.Int())

	return &u
}

func NewUserDeterministic(identity Identifier) *User {
	u := NewUser(identity)
	hash := sha1.Sum([]byte(identity.ID()))
	u.setColorIdx(int(binary.BigEndian.Uint32(hash[:4])))
	return u
}

func NewUserScreen(identity Identifier, screen io.WriteCloser) *User {
	u := NewUser(identity)
	u.screen = screen

	return u
}

func (u *User) Joined() time.Time {
	return u.joined
}

func (u *User) LastMsg() time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.lastMsg
}

// SetAway sets the users away reason and state.
func (u *User) SetAway(msg string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.awayReason = msg
	if msg == "" {
		u.awaySince = time.Time{}
	} else {
		// Reset away timer even if already away
		u.awaySince = time.Now()
	}
}

// GetAway returns if the user is away, when they went away, and the reason.
func (u *User) GetAway() (bool, time.Time, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.awayReason != "", u.awaySince, u.awayReason
}

func (u *User) Config() UserConfig {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.config
}

func (u *User) SetConfig(cfg UserConfig) {
	u.mu.Lock()
	u.config = cfg
	u.mu.Unlock()

	if u.OnChange != nil {
		u.OnChange()
	}
}

// Rename the user with a new Identifier.
func (u *User) SetID(id string) {
	u.SetIDSilently(id)
	if u.OnChange != nil {
		u.OnChange()
	}
}

// SetIDSilently lets the room release its lock before updating the terminal.
func (u *User) SetIDSilently(id string) {
	u.mu.Lock()
	u.Identifier.SetID(id)
	u.colorIdx = rand.Int()
	u.mu.Unlock()
}

// ReplyTo returns the last user that messaged this user.
func (u *User) ReplyTo() *User {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.replyTo
}

// SetReplyTo sets the last user to message this user.
func (u *User) SetReplyTo(user *User) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.replyTo = user
}

// setColorIdx will set the colorIdx to a specific value, primarily used for
// testing.
func (u *User) setColorIdx(idx int) {
	u.mu.Lock()
	u.colorIdx = idx
	u.mu.Unlock()
}

// Disconnect user, stop accepting messages.
func (u *User) Close() {
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return
	}
	u.stopLocked()
	u.mu.Unlock()
	u.closeScreen()
}

func (u *User) stopLocked() {
	u.closed = true
	u.pending = nil
	if u.timeout != nil {
		u.timeout.Stop()
	}
	u.ready.Broadcast()
}

func (u *User) closeScreen() {
	if u.screen != nil {
		if err := u.screen.Close(); err != nil {
			logger.Printf("Failed to close user %q screen: %s", u.ID(), err)
		}
	}
}

// Consume writes messages in order until the user disconnects.
func (u *User) Consume() {
	for m := u.ConsumeOne(); m != nil; m = u.ConsumeOne() {
		u.HandleMsg(m)
	}
	u.mu.Lock()
	if u.drained != nil {
		close(u.drained)
	}
	u.mu.Unlock()
}

// Drain stops accepting messages and waits for Consume to finish before logout.
func (u *User) Drain() {
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return
	}
	if u.drained == nil {
		u.drained = make(chan struct{})
		u.ready.Signal()
	}
	done := u.drained
	u.mu.Unlock()
	select {
	case <-done:
	case <-time.After(messageTimeout):
		u.Close()
	}
}

// ConsumeOne waits for the next message, or returns nil on disconnect.
func (u *User) ConsumeOne() Message {
	u.mu.Lock()
	defer u.mu.Unlock()
	for len(u.pending) == 0 && !u.closed && u.drained == nil {
		u.ready.Wait()
	}
	if len(u.pending) == 0 {
		return nil
	}
	m := u.pending[0]
	u.pending[0] = nil
	if len(u.pending) == 1 {
		u.pending = u.pending[:0]
	} else {
		u.pending = u.pending[1:]
	}
	if u.timeout != nil {
		if len(u.pending) < backlogThreshold {
			u.timeout.Stop()
			u.timeout = nil
		} else {
			u.timeout.Reset(messageTimeout)
		}
	}
	return m
}

// Check if there are pending messages, used for testing
func (u *User) HasMessages() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.pending) != 0
}

// SetHighlight sets the highlighting regular expression to match string.
func (u *User) SetHighlight(s string) error {
	re, err := regexp.Compile(fmt.Sprintf(reHighlight, regexp.QuoteMeta(s)))
	if err != nil {
		return err
	}
	u.mu.Lock()
	u.config.Highlight = re
	u.mu.Unlock()
	return nil
}

func (u *User) render(m Message) string {
	cfg := u.Config()
	var out string
	switch m := m.(type) {
	case PublicMsg:
		if u == m.OriginalFrom() {
			u.mu.Lock()
			u.lastMsg = m.Timestamp()
			u.activity.Store(m.order)
			u.mu.Unlock()

			if !cfg.Echo {
				return ""
			}
			if !m.impersonated {
				out += m.RenderSelf(cfg)
			} else {
				out += m.RenderFor(cfg)
			}
		} else {
			out += m.RenderFor(cfg)
		}
	case *PrivateMsg:
		out += m.RenderFor(cfg)
		if cfg.Bell {
			out += Bel
		}
	case *CommandMsg:
		if u == m.OriginalFrom() && !cfg.Echo {
			return ""
		}
		out += m.RenderSelf(cfg)
	case *EmoteMsg:
		if u == m.OriginalFrom() && !cfg.Echo {
			return ""
		}
		out += m.Render(cfg.Theme)
	default:
		out += m.Render(cfg.Theme)
	}
	if cfg.Timeformat != nil {
		ts := m.Timestamp()
		if cfg.Timezone != nil {
			ts = ts.In(cfg.Timezone)
		} else {
			ts = ts.UTC()
		}
		stamp := ts.Format(*cfg.Timeformat)
		if cfg.Theme != nil {
			stamp = cfg.Theme.Timestamp(stamp)
		}
		return stamp + "  " + out + Newline
	}
	return out + Newline
}

// writeMsg renders the message and attempts to write it, will Close the user
// if it fails.
func (u *User) writeMsg(m Message) error {
	r := u.render(m)
	_, err := u.screen.Write([]byte(r))
	if err != nil {
		logger.Printf("Write failed to %s, closing: %s", u.ID(), err)
		u.Close()
	} else if pm, ok := m.(*PrivateMsg); ok {
		u.SetReplyTo(pm.OriginalFrom())
	}
	return err
}

// HandleMsg will render the message to the screen, blocking.
func (u *User) HandleMsg(m Message) error {
	return u.writeMsg(m)
}

// Send queues a message without waiting for terminal I/O.
func (u *User) Send(m Message) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed || u.drained != nil {
		return ErrUserClosed
	}
	if msg, ok := m.(PublicMsg); ok && u != msg.OriginalFrom() &&
		u.Focused.Len() > 0 && !u.Focused.In(msg.From().ID()) {
		return nil
	}
	if len(u.pending) == maxPending {
		u.stopLocked()
		go u.closeScreen()
		return ErrUserClosed
	}
	u.pending = append(u.pending, m)
	if len(u.pending) == backlogThreshold {
		u.timeout = time.AfterFunc(messageTimeout, u.Close)
	}
	u.ready.Signal()
	return nil
}

// Container for per-user configurations.
type UserConfig struct {
	Highlight  *regexp.Regexp
	Bell       bool
	Quiet      bool
	Echo       bool // Echo shows your own messages after sending, disabled for bots
	ApiMode    bool
	Timeformat *string
	Timezone   *time.Location
	Theme      *Theme
}

// Default user configuration to use
var DefaultUserConfig UserConfig

func init() {
	DefaultUserConfig = UserConfig{
		Bell:  true,
		Echo:  true,
		Quiet: false,
	}

	// TODO: Seed random?
}

// RecentActiveUsers sorts users by their last public message or join.
type RecentActiveUsers []*User

func (a RecentActiveUsers) Len() int      { return len(a) }
func (a RecentActiveUsers) Swap(i, j int) { a[i], a[j] = a[j], a[i] }
func (a RecentActiveUsers) Less(i, j int) bool {
	return a[i].activity.Load() > a[j].activity.Load()
}
