package chat

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"

	"github.com/shazow/ssh-chat/chat/message"
	"github.com/shazow/ssh-chat/internal/humantime"
	"github.com/shazow/ssh-chat/set"
)

const historyLen = message.HistorySize

// ErrRoomClosed is the error returned when a message is sent to a room that is already
// closed.
var ErrRoomClosed = errors.New("room closed")

// ErrInvalidName is the error returned when a user attempts to join with an invalid name,
// such as empty string.
var ErrInvalidName = errors.New("invalid name")

// Member is a User with per-Room metadata attached to it.
type Member struct {
	*message.User

	mu      sync.Mutex
	isOp    bool // When true, the member is an operator.
	isMuted bool // When true, messages should not be broadcasted.
}

// IsOp returns whether the member is an operator.
func (m *Member) IsOp() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.isOp
}

// SetOp makes the member an operator, or not.
func (m *Member) SetOp(op bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.isOp = op
}

func (m *Member) IsMuted() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.isMuted
}

func (m *Member) SetMute(muted bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.isMuted = muted
}

// Room definition, also a Set of User Items
type Room struct {
	topic     string
	history   *message.History
	commands  Commands
	mu        sync.Mutex
	done      chan struct{}
	closeOnce sync.Once

	Members *set.Set
}

// NewRoom creates a new room.
func NewRoom() *Room {
	return &Room{
		done:     make(chan struct{}),
		history:  message.NewHistory(historyLen),
		commands: *defaultCommands,

		Members: set.New(),
	}
}

// SetCommands sets the room's command handlers.
func (r *Room) SetCommands(commands Commands) {
	r.commands = commands
}

// Close the room and all the users it contains.
func (r *Room) Close() {
	r.closeOnce.Do(func() {
		r.mu.Lock()
		close(r.done)
		members := r.Members.ListPrefix("")
		r.Members.Clear()
		r.mu.Unlock()

		for _, item := range members {
			item.Value().(*Member).Close()
		}
	})
}

// SetLogging sets logging output for the room's history
func (r *Room) SetLogging(out io.Writer) {
	r.history.SetOutput(out)
}

// HandleMsg runs commands inline. Only the terminal writes are asynchronous.
func (r *Room) HandleMsg(m message.Message) {
	cmd, isCommand := m.(*message.CommandMsg)
	if !isCommand {
		// History and all recipients must see the same order, including on join.
		r.mu.Lock()
		defer r.mu.Unlock()
		m = message.Snapshot(m)
	}
	select {
	case <-r.done:
		return
	default:
	}
	var fromID string
	if from, ok := m.(message.MessageFrom); ok {
		fromID = from.From().ID()
		if member, ok := r.MemberByID(fromID); ok && member.IsMuted() {
			if !isCommand {
				member.User.Send(m)
			}
			return
		}
	}
	if isCommand {
		if err := r.commands.Run(r, *cmd); err != nil {
			r.Send(message.NewSystemMsg(fmt.Sprintf("Err: %s", err), cmd.From()))
		}
		return
	}

	if direct, ok := m.(message.MessageTo); ok {
		user := direct.To()
		if !user.Ignored.In(fromID) {
			user.Send(m)
		}
		return
	}

	r.broadcastLocked(m, fromID)
}

// Hold r.mu across the history update and delivery to the same set of members.
func (r *Room) broadcastLocked(m message.Message, fromID string) {
	r.history.Add(m)
	r.Members.Each(func(_ string, item set.Item) error {
		user := item.Value().(*Member).User
		if user.Ignored.In(fromID) {
			return nil
		}
		if _, ok := m.(*message.AnnounceMsg); ok && user.Config().Quiet {
			return nil
		}
		user.Send(m)
		return nil
	})
}

// Send accepts the same input as HandleMsg.
func (r *Room) Send(m message.Message) {
	r.HandleMsg(m)
}

// Serve waits for the room to close.
// Deprecated: delivery no longer requires a separate goroutine.
func (r *Room) Serve() {
	<-r.done
}

// History feeds the room's recent message history to the user's handler.
func (r *Room) History(u *message.User) {
	for _, m := range r.history.Get(historyLen) {
		u.Send(m)
	}
}

// Join the room as a user, will announce.
func (r *Room) Join(u *message.User) (*Member, error) {
	if u.ID() == "" {
		return nil, ErrInvalidName
	}
	member := &Member{User: u}
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-r.done:
		return nil, ErrRoomClosed
	default:
	}
	if err := r.Members.Add(set.Itemize(u.ID(), member)); err != nil {
		return nil, err
	}
	// Queue the entire history before the first live broadcast can see this user.
	r.History(u)

	s := fmt.Sprintf("%s joined. (Connected: %d)", u.Name(), r.Members.Len())
	r.broadcastLocked(message.NewAnnounceMsg(s), "")
	return member, nil
}

// Leave the room as a user, will announce. Mostly used during setup.
func (r *Room) Leave(u *message.User) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.Member(u); !ok {
		return set.ErrMissing
	}
	if err := r.Members.Remove(u.ID()); err != nil {
		return err
	}
	s := fmt.Sprintf("%s left. (After %s)", u.Name(), humantime.Since(u.Joined()))
	r.broadcastLocked(message.NewAnnounceMsg(s), "")
	return nil
}

// Rename changes the name only after the room has accepted it.
func (r *Room) Rename(member *Member, newID string) error {
	if newID == "" {
		return ErrInvalidName
	}
	r.mu.Lock()
	oldID := member.ID()
	if current, ok := r.MemberByID(oldID); !ok || current != member {
		r.mu.Unlock()
		return set.ErrMissing
	}
	if err := r.Members.Replace(oldID, set.Itemize(newID, member)); err != nil {
		r.mu.Unlock()
		return err
	}
	member.SetIDSilently(newID)
	s := fmt.Sprintf("%s is now known as %s.", oldID, newID)
	r.broadcastLocked(message.NewAnnounceMsg(s), "")
	r.mu.Unlock()

	if member.OnChange != nil {
		member.OnChange()
	}
	return nil
}

// Member returns a corresponding Member object to a User if the Member is
// present in this room.
func (r *Room) Member(u *message.User) (*Member, bool) {
	m, ok := r.MemberByID(u.ID())
	if !ok {
		return nil, false
	}
	// Check that it's the same user
	if m.User != u {
		return nil, false
	}
	return m, true
}

// MemberByID Gets a member by an id / name
func (r *Room) MemberByID(id string) (*Member, bool) {
	m, err := r.Members.Get(id)
	if err != nil {
		return nil, false
	}
	return m.Value().(*Member), true
}

// IsOp returns whether a user is an operator in this room.
func (r *Room) IsOp(u *message.User) bool {
	m, ok := r.Member(u)
	if !ok {
		return false
	}
	return m.IsOp()
}

// Topic of the room.
func (r *Room) Topic() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.topic
}

// SetTopic will set the topic of the room.
func (r *Room) SetTopic(s string) {
	r.mu.Lock()
	r.topic = s
	r.mu.Unlock()
}

// NamesPrefix lists all members' names with a given prefix, used to query
// for autocompletion purposes. Sorted by which user was last active.
func (r *Room) NamesPrefix(prefix string) []string {
	items := r.Members.ListPrefix(prefix)

	// Sort results by recently active
	users := make([]*message.User, 0, len(items))
	for _, item := range items {
		users = append(users, item.Value().(*Member).User)
	}
	sort.Sort(message.RecentActiveUsers(users))

	// Pull out names
	names := make([]string, 0, len(items))
	for _, user := range users {
		names = append(names, user.ID())
	}
	return names
}
