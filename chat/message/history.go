package message

import (
	"fmt"
	"io"
	"sync"
)

// HistorySize is the number of messages replayed on join.
const HistorySize = 20
const timestampFmt = "2006-01-02 15:04:05"

// History contains the history entries
type History struct {
	sync.RWMutex
	entries []Message
	head    int
	size    int
	out     io.Writer
}

// NewHistory constructs a new history of the given size
func NewHistory(size int) *History {
	return &History{
		entries: make([]Message, size),
	}
}

type historyID struct {
	SimpleID
	name string
}

func (id historyID) Name() string { return id.name }

// Preserve the displayed name and color without retaining a live session.
func historySender(u *User) *User {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return &User{Identifier: historyID{SimpleID(u.ID()), u.Name()}, colorIdx: u.colorIdx}
}

// Snapshot fixes the displayed sender before delivery can be delayed by a queue.
func Snapshot(entry Message) Message {
	switch m := entry.(type) {
	case PublicMsg:
		m.from = historySender(m.from)
		return m
	case *CommandMsg:
		saved := *m
		saved.from = historySender(m.from)
		return &saved
	case *PrivateMsg:
		saved := *m
		saved.from = historySender(m.from)
		return &saved
	case *EmoteMsg:
		saved := *m
		saved.from = historySender(m.from)
		return &saved
	}
	return entry
}

// Add records a snapshot without retaining the SSH session used for live echo.
func (h *History) Add(entry Message) {
	switch m := entry.(type) {
	case PublicMsg:
		m.originalFrom = nil
		entry = m
	case *EmoteMsg:
		saved := *m
		saved.originalFrom = nil
		entry = &saved
	}

	h.Lock()
	defer h.Unlock()

	max := cap(h.entries)
	h.head = (h.head + 1) % max
	h.entries[h.head] = entry
	if h.size < max {
		h.size++
	}

	if h.out != nil {
		fmt.Fprintf(h.out, "[%s] %s\n", entry.Timestamp().UTC().Format(timestampFmt), entry.String())
	}
}

// Len returns the number of entries in the history
func (h *History) Len() int {
	h.RLock()
	defer h.RUnlock()
	return h.size
}

// Get the entry with the given number
func (h *History) Get(num int) []Message {
	h.RLock()
	defer h.RUnlock()

	max := cap(h.entries)
	if num > h.size {
		num = h.size
	}

	r := make([]Message, num)
	for i := 0; i < num; i++ {
		idx := (h.head - i) % max
		if idx < 0 {
			idx += max
		}
		r[num-i-1] = h.entries[idx]
	}

	return r
}

// SetOutput sets the output for logging added messages
func (h *History) SetOutput(w io.Writer) {
	h.Lock()
	h.out = w
	h.Unlock()
}
