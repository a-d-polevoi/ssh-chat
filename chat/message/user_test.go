package message

import (
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestBroadcastEcho(t *testing.T) {
	u := NewUser(SimpleID("bridge"))
	other := NewUser(SimpleID("Alice Smith"))
	own := Snapshot(NewPublicMsg("hello", u, u))
	relayed := Snapshot(NewPublicMsg("hello", other, u))
	if got := u.render(own); got != "[bridge] hello"+Newline {
		t.Errorf("own echo: %q", got)
	}
	if got := u.render(relayed); got != "Alice Smith: hello"+Newline {
		t.Errorf("relayed echo: %q", got)
	}
	cfg := u.Config()
	cfg.Echo = false
	u.SetConfig(cfg)
	if u.render(own) != "" || u.render(relayed) != "" {
		t.Error("disabled echo returned a message")
	}
}

func TestMessageBacklog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := NewUser(SimpleID("slow"))
		m := NewAnnounceMsg("hello")
		for i := 0; i <= backlogThreshold; i++ {
			if err := u.Send(m); err != nil {
				t.Fatal(err)
			}
		}
		// Reading one message leaves the backlog at the threshold.
		time.Sleep(messageTimeout * 3 / 4)
		if u.ConsumeOne() != m {
			t.Fatal("lost first message")
		}
		time.Sleep(messageTimeout / 2)
		for i := 0; i < backlogThreshold; i++ {
			if u.ConsumeOne() != m {
				t.Fatal("lost message during short pause")
			}
		}
		time.Sleep(messageTimeout)
		for i := 0; i < backlogThreshold; i++ {
			if err := u.Send(m); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(messageTimeout)
		synctest.Wait()
		if u.Send(m) != ErrUserClosed {
			t.Fatal("stalled user still connected")
		}
	})
}

func TestMakeUser(t *testing.T) {
	var actual, expected []byte

	s := &MockScreen{}
	u := NewUserScreen(SimpleID("foo"), s)

	cfg := u.Config()
	cfg.Theme = MonoTheme // Mono
	u.SetConfig(cfg)

	m := NewAnnounceMsg("hello")

	defer u.Close()
	u.Send(m)
	u.HandleMsg(u.ConsumeOne())

	s.Read(&actual)
	expected = []byte(m.String() + Newline)
	if !reflect.DeepEqual(actual, expected) {
		t.Errorf("Got: `%s`; Expected: `%s`", actual, expected)
	}
}

func TestRenderTimestamp(t *testing.T) {
	var actual, expected []byte

	s := &MockScreen{}
	u := NewUserScreen(SimpleID("foo"), s)
	u.setColorIdx(82) // Color 88 in the default palette.

	cfg := u.Config()
	timefmt := "AA:BB"
	cfg.Theme = DefaultTheme
	cfg.Timeformat = &timefmt
	u.SetConfig(cfg)

	if got, want := cfg.Theme.Timestamp("foo"), `[38;05;245mfoo`+Reset; got != want {
		t.Errorf("Wrong timestamp formatting:\n got: %q\nwant: %q", got, want)
	}

	m := NewPublicMsg("hello", u, u)

	defer u.Close()
	u.Send(m)
	u.HandleMsg(u.ConsumeOne())

	s.Read(&actual)
	expected = []byte(`[38;05;245mAA:BB` + Reset + `  [[38;05;88mfoo[0m] hello` + Newline)
	if !reflect.DeepEqual(actual, expected) {
		t.Errorf("Wrong screen output:\n Got: `%q`;\nWant: `%q`", actual, expected)
	}

	cfg.Theme = nil
	u.SetConfig(cfg)
	if got := u.render(m); got != "AA:BB  [foo] hello"+Newline {
		t.Errorf("plain timestamp: %q", got)
	}
}

func TestPrivateReplyTarget(t *testing.T) {
	alice := NewUser(SimpleID("alice"))
	bob := NewUserScreen(SimpleID("bob"), &MockScreen{})
	m := NewPrivateMsg("hello", alice, bob)
	bob.render(&m)
	if bob.ReplyTo() != nil {
		t.Fatal("rendering alone changed the reply target")
	}
	if err := bob.HandleMsg(Snapshot(&m)); err != nil {
		t.Fatal(err)
	}
	if bob.ReplyTo() != alice {
		t.Error("delivered PM did not set the reply target")
	}
}
