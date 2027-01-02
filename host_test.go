package sshchat

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/shazow/ssh-chat/chat"
	"github.com/shazow/ssh-chat/chat/message"
	"github.com/shazow/ssh-chat/sshd"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sync/errgroup"
)

func stripPrompt(s string) string {
	// FIXME: Is there a better way to do this?
	if endPos := strings.Index(s, "\x1b[K "); endPos > 0 {
		return s[endPos+3:]
	}
	if endPos := strings.Index(s, "\x1b[2K "); endPos > 0 {
		return s[endPos+4:]
	}
	if endPos := strings.Index(s, "\x1b[K-> "); endPos > 0 {
		return s[endPos+6:]
	}
	if endPos := strings.Index(s, "] "); endPos > 0 {
		return s[endPos+2:]
	}
	if strings.HasPrefix(s, "-> ") {
		return s[3:]
	}
	return s
}

func TestStripPrompt(t *testing.T) {
	tests := []struct {
		Input string
		Want  string
	}{
		{
			Input: "\x1b[A\x1b[2K[quux] hello",
			Want:  "hello",
		},
		{
			Input: "[foo] \x1b[D\x1b[D\x1b[D\x1b[D\x1b[D\x1b[D\x1b[K * Guest1 joined. (Connected: 2)\r",
			Want:  " * Guest1 joined. (Connected: 2)\r",
		},
		{
			Input: "[foo] \x1b[6D\x1b[K-> From your friendly system.\r",
			Want:  "From your friendly system.\r",
		},
		{
			Input: "-> Err: must be op.\r",
			Want:  "Err: must be op.\r",
		},
	}

	for i, tc := range tests {
		if got, want := stripPrompt(tc.Input), tc.Want; got != want {
			t.Errorf("case #%d:\n got: %q\nwant: %q", i, got, want)
		}
	}
}

func TestHostGetPrompt(t *testing.T) {
	var expected, actual string

	u := message.NewUser(&Identity{id: "foo"})

	actual = GetPrompt(u)
	expected = "[foo] "
	if actual != expected {
		t.Errorf("Invalid host prompt:\n Got: %q;\nWant: %q", actual, expected)
	}

	u.SetConfig(message.UserConfig{
		Theme: &message.Themes[0],
	})
	actual = GetPrompt(u)
	// The name color is picked at random, so check the shape of the prompt
	// instead of one specific palette index.
	if !regexp.MustCompile(`^\[\x1b\[38;05;\d+mfoo\x1b\[0m\] $`).MatchString(actual) {
		t.Errorf("Invalid host prompt: got %q, want a colored \"foo\" in brackets", actual)
	}
}

func getHost(t *testing.T, auth *Auth) (*sshd.SSHListener, *Host) {
	key, err := sshd.NewRandomSigner(1024)
	if err != nil {
		t.Fatal(err)
	}
	var config *ssh.ServerConfig
	if auth == nil {
		config = sshd.MakeNoAuth()
	} else {
		config = sshd.MakeAuth(auth)
	}
	config.AddHostKey(key)

	s, err := sshd.ListenSSH("localhost:0", config)
	if err != nil {
		t.Fatal(err)
	}
	return s, NewHost(s, auth)
}

func TestHostNameCollision(t *testing.T) {
	testHostNameCollision(t, "foo", "Guest1")
	testHostNameCollision(t, "Guest1", "Guest2")
}

func testHostNameCollision(t *testing.T, requested, fallback string) {
	t.Helper()
	s, host := getHost(t, nil)
	defer s.Close()
	go host.Serve()

	checkJoin := func(r *bufio.Reader, name string, count int) {
		t.Helper()
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		line = strings.TrimPrefix(line, "\x1b[?2004h")
		got := stripPrompt(strings.TrimRight(line, "\r\n"))
		if want := fmt.Sprintf(" * %s joined. (Connected: %d)", name, count); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	checkPrompt := func(r *bufio.Reader, name string) {
		t.Helper()
		want := "[" + name + "] "
		got := make([]byte, len(want))
		if _, err := io.ReadFull(r, got); err != nil || string(got) != want {
			t.Fatalf("got prompt %q (%v), want %q", got, err, want)
		}
	}

	addr := s.Addr().String()
	err := sshd.ConnectShell(addr, requested, func(r io.Reader, w io.WriteCloser) error {
		first := bufio.NewReader(r)
		checkJoin(first, requested, 1)
		checkPrompt(first, requested)
		return sshd.ConnectShell(addr, requested, func(r io.Reader, w io.WriteCloser) error {
			second := bufio.NewReader(r)
			checkJoin(first, fallback, 2)
			checkJoin(second, requested, 1)
			checkJoin(second, fallback, 2)
			checkPrompt(second, fallback)
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestHostAllowlist(t *testing.T) {
	auth := NewAuth()
	s, host := getHost(t, auth)
	defer s.Close()
	go host.Serve()

	target := s.Addr().String()

	clientPrivateKey, err := sshd.NewRandomSigner(2048)
	if err != nil {
		t.Fatal(err)
	}
	clientKey := clientPrivateKey.PublicKey()
	loadCount := -1
	loader := func() ([]ssh.PublicKey, error) {
		loadCount++
		return [][]ssh.PublicKey{
			{},
			{clientKey},
		}[loadCount], nil
	}
	auth.LoadAllowlist(loader)

	err = sshd.ConnectShell(target, "foo", func(r io.Reader, w io.WriteCloser) error { return nil })
	if err != nil {
		t.Error(err)
	}

	auth.SetAllowlistMode(true)
	err = sshd.ConnectShell(target, "foo", func(r io.Reader, w io.WriteCloser) error { return nil })
	if err == nil {
		t.Error(err)
	}
	err = sshd.ConnectShellWithKey(target, "foo", clientPrivateKey, func(r io.Reader, w io.WriteCloser) error { return nil })
	if err == nil {
		t.Error(err)
	}

	auth.ReloadAllowlist()
	err = sshd.ConnectShell(target, "foo", func(r io.Reader, w io.WriteCloser) error { return nil })
	if err == nil {
		t.Error("Failed to block unallowlisted connection.")
	}
	if err := sshd.ConnectShellWithKey(target, "foo", clientPrivateKey, func(r io.Reader, w io.WriteCloser) error { return nil }); err != nil {
		t.Errorf("allowlisted client rejected after reload: %v", err)
	}
}

func TestHostAllowlistCommand(t *testing.T) {
	s, host := getHost(t, NewAuth())
	defer s.Close()
	joined := make(chan struct{}, 2)
	host.OnUserJoined = func(*message.User) {
		joined <- struct{}{}
	}
	go host.Serve()

	clientReady := make(chan struct{})
	disconnected := make(chan error, 1)
	clientKey, err := sshd.NewRandomSigner(1024)
	if err != nil {
		t.Fatal(err)
	}
	clientKeyFP := sshd.Fingerprint(clientKey.PublicKey())
	go func() {
		disconnected <- sshd.ConnectShellWithKey(s.Addr().String(), "ssh-ed25519", clientKey, func(r io.Reader, w io.WriteCloser) error {
			close(clientReady)
			if _, err := io.Copy(io.Discard, r); err != nil {
				return err
			}
			if n, err := w.Write([]byte("alive and well")); n != 0 || err == nil {
				return errors.New("could write after being kicked")
			}
			return nil
		})
	}()

	// The server can report a join before the client finishes opening its shell.
	select {
	case <-clientReady:
	case err := <-disconnected:
		t.Fatalf("client disconnected before reverify: %v", err)
	}

	err = sshd.ConnectShell(s.Addr().String(), "foo", func(r io.Reader, w io.WriteCloser) error {
		<-joined
		<-joined
		m, ok := host.MemberByID("foo")
		if !ok {
			t.Fatal("can't get member foo")
		}

		scanner := bufio.NewScanner(r)
		scanner.Scan() // Joined
		scanner.Scan()

		nextLine := func() string {
			t.Helper()
			if !scanner.Scan() {
				t.Fatalf("expected a line from the server, got EOF or error: %v", scanner.Err())
			}
			return stripPrompt(scanner.Text())
		}
		assertLineEq := func(want string) {
			t.Helper()
			if got := nextLine(); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		}
		sendCmd := func(cmd string, formatting ...interface{}) {
			host.HandleMsg(message.ParseInput(fmt.Sprintf(cmd, formatting...), m.User, m.User))
		}

		sendCmd("/allowlist")
		assertLineEq("Err: must be op")
		m.SetOp(true)
		sendCmd("/allowlist")
		for _, expected := range [...]string{"Usage", "help", "on, off", "add, remove", "import", "reload", "reverify", "status"} {
			if actual := nextLine(); !strings.HasPrefix(actual, expected) {
				t.Errorf("Unexpected help message order: have %q, want prefix %q", actual, expected)
			}
		}

		sendCmd("/allowlist on")
		if !host.auth.AllowlistMode() {
			t.Error("allowlist not enabled after /allowlist on")
		}
		sendCmd("/allowlist off")
		if host.auth.AllowlistMode() {
			t.Error("allowlist not disabled after /allowlist off")
		}

		testKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPUiNw0nQku4pcUCbZcJlIEAIf5bXJYTy/DKI1vh5b+P"
		testKeyFP := "SHA256:GJNSl9NUcOS2pZYALn0C5Qgfh5deT+R+FfqNIUvpM9s="

		if host.auth.allowlist.Len() != 0 {
			t.Error("allowlist not empty before adding anyone")
		}
		sendCmd("/allowlist add ssh-ed25519 nobody")
		assertLineEq("invalid users: [nobody]")
		if !host.auth.allowlist.In(clientKeyFP) {
			t.Error("missing user consumed the preceding nickname")
		}
		sendCmd("/allowlist remove ssh-ed25519")
		if host.auth.allowlist.In(clientKeyFP) {
			t.Error("failed to remove user named after a key type")
		}
		sendCmd("/allowlist add ssh-invalid ssh-ed25519 foo ssh-rsa invalid/base64! invalid %s", testKey)
		assertLineEq("users without a public key: [foo]")
		assertLineEq("invalid users: [ssh-invalid invalid]")
		assertLineEq("invalid keys: [ssh-rsa invalid/base64!]")
		if !host.auth.allowlist.In(testKeyFP) || !host.auth.allowlist.In(clientKeyFP) {
			t.Error("failed to add keys to allowlist")
		}
		sendCmd("/allowlist remove ssh-ed25519 %s", testKey)
		if host.auth.allowlist.Len() != 0 {
			t.Error("failed to remove user and explicit key")
		}

		sendCmd("/allowlist add ssh-invalid blah ssh-rsa wrongAsWell invalid foo ssh-ed25519 %s", testKey)
		assertLineEq("users without a public key: [foo]")
		assertLineEq("invalid users: [invalid]")
		assertLineEq("invalid keys: [ssh-invalid blah ssh-rsa wrongAsWell]")
		if !host.auth.allowlist.In(testKeyFP) || !host.auth.allowlist.In(clientKeyFP) {
			t.Error("failed to add valid keys alongside malformed keys")
		}
		sendCmd("/allowlist remove")
		assertLineEq("must specify a user or public key")
		sendCmd("/allowlist add ssh-rsa")
		assertLineEq("invalid keys: [ssh-rsa]")
		sendCmd("/allowlist remove invalid ssh-ed25519")
		assertLineEq("invalid users: [invalid]")
		if host.auth.allowlist.In(clientKeyFP) {
			t.Error("failed to remove key from allowlist")
		}
		if !host.auth.allowlist.In(testKeyFP) {
			t.Error("removed wrong key")
		}

		sendCmd("/allowlist import -5m")
		assertLineEq("Err: duration cannot be negative")
		sendCmd("/allowlist import 5h")
		if host.auth.allowlist.In(clientKeyFP) {
			t.Error("imported key not seen long enough")
		}
		sendCmd("/allowlist import")
		assertLineEq("users without a public key: [foo]")
		if !host.auth.allowlist.In(clientKeyFP) {
			t.Error("failed to import key")
		}

		sendCmd("/allowlist reload keep")
		if !host.auth.allowlist.In(testKeyFP) {
			t.Error("cleared allowlist to be kept")
		}
		sendCmd("/allowlist reload flush")
		if host.auth.allowlist.In(testKeyFP) {
			t.Error("kept allowlist to be cleared")
		}
		sendCmd("/allowlist reload thisIsWrong")
		assertLineEq("Err: must specify whether to keep or flush current entries")
		sendCmd("/allowlist reload")
		assertLineEq("Err: must specify whether to keep or flush current entries")

		sendCmd("/allowlist reverify")
		assertLineEq("allowlist is disabled, so nobody will be kicked")
		sendCmd("/allowlist on")
		sendCmd("/allowlist reverify")
		// The client's disconnect can race with the operator announcement.
		kick, left := nextLine(), nextLine()
		if strings.HasPrefix(kick, " * ssh-ed25519 left.") {
			kick, left = left, kick
		}
		if kick != " * Kicked during pubkey reverification: ssh-ed25519" || !strings.HasPrefix(left, " * ssh-ed25519 left. (After ") {
			t.Errorf("expected a kick and a disconnect, got %q and %q", kick, left)
		}
		if err := <-disconnected; err != nil {
			t.Fatal(err)
		}

		sendCmd("/allowlist add %s", testKey)
		sendCmd("/allowlist status")
		assertLineEq("allowlist enabled")
		assertLineEq(fmt.Sprintf("Keys on the allowlist without connected user: %s", testKeyFP))

		sendCmd("/allowlist invalidSubcommand")
		assertLineEq("Err: invalid subcommand: invalidSubcommand")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestHostKick(t *testing.T) {
	s, host := getHost(t, NewAuth())
	defer s.Close()
	addr := s.Addr().String()
	defer host.Close()
	go host.Serve()

	g := errgroup.Group{}
	renamed := make(chan struct{})
	connected := make(chan struct{})

	g.Go(func() error {
		// First client
		return sshd.ConnectShell(addr, "foo", func(r io.Reader, w io.WriteCloser) error {
			scanner := bufio.NewScanner(r)

			// Consume the initial buffer
			scanner.Scan() // Joined

			// Make op
			member, _ := host.Room.MemberByID("foo")
			if member == nil {
				return errors.New("failed to load MemberByID")
			}
			member.SetOp(true)

			// Change nicks, make sure op sticks
			w.Write([]byte("/nick quux\r\n"))
			scanner.Scan() // Prompt
			scanner.Scan() // Nick change response

			close(renamed)
			scanner.Scan() // Second client joined
			<-connected

			w.Write([]byte("/kick bar\r\n"))
			scanner.Scan() // Prompt

			scanner.Scan() // Kick result
			if actual, expected := stripPrompt(scanner.Text()), " * bar was kicked by quux."; actual != expected {
				t.Errorf("Failed to detect kick:\n Got: %q;\nWant: %q", actual, expected)
			}

			return nil
		})
	})

	g.Go(func() error {
		<-renamed
		return sshd.ConnectShell(addr, "bar", func(r io.Reader, w io.WriteCloser) error {
			close(connected)
			// The announcement can arrive before the channel has closed.
			if _, err := io.Copy(io.Discard, r); err != nil {
				return err
			}
			if _, err := w.Write([]byte("am I still here?\r\n")); err != io.EOF {
				return fmt.Errorf("write after kick: got %v, want EOF", err)
			}
			return nil
		})
	})

	if err := g.Wait(); err != nil {
		t.Error(err)
	}
}

func TestTimestampEnvConfig(t *testing.T) {
	cases := []struct {
		input      string
		timeformat *string
	}{
		{"", nil},
		{"1", strptr("15:04")},
		{"0", nil},
		{"time +8h", strptr("15:04")},
		{"datetime +8h", strptr("2006-01-02 15:04:05")},
	}
	for _, tc := range cases {
		u := connectUserWithConfig(t, "dingus", map[string]string{
			"SSHCHAT_TIMESTAMP": tc.input,
		})
		got := u.Config().Timeformat
		if (got == nil) != (tc.timeformat == nil) {
			t.Fatalf("SSHCHAT_TIMESTAMP=%q: enabled = %t, want %t", tc.input, got != nil, tc.timeformat != nil)
		}
		if got != nil && *got != *tc.timeformat {
			t.Fatalf("SSHCHAT_TIMESTAMP=%q: got %q, want %q", tc.input, *got, *tc.timeformat)
		}
	}
}

func strptr(s string) *string {
	return &s
}

func connectUserWithConfig(t *testing.T, name string, envConfig map[string]string) *message.User {
	s, host := getHost(t, nil)
	defer s.Close()

	newUsers := make(chan *message.User)
	host.OnUserJoined = func(u *message.User) {
		newUsers <- u
	}
	go host.Serve()

	clientConfig := sshd.NewClientConfig(name)
	conn, err := ssh.Dial("tcp", s.Addr().String(), clientConfig)
	if err != nil {
		t.Fatal("unable to connect to test ssh-chat server:", err)
	}
	defer conn.Close()

	session, err := conn.NewSession()
	if err != nil {
		t.Fatal("unable to open session:", err)
	}
	defer session.Close()

	for key, value := range envConfig {
		if err := session.Setenv(key, value); err != nil {
			t.Fatal(err)
		}
	}

	err = session.Shell()
	if err != nil {
		t.Fatal("unable to open shell:", err)
	}

	for u := range newUsers {
		if u.Name() == name {
			return u
		}
	}
	t.Fatalf("user %s not found in the host", name)
	return nil
}

func commandHost(t *testing.T) (*Host, *chat.Member, *chat.Member) {
	t.Helper()
	h := &Host{Room: chat.NewRoom(), commands: chat.Commands{}, auth: NewAuth()}
	chat.InitCommands(&h.commands)
	h.InitCommands(&h.commands)
	t.Cleanup(h.Close)

	join := func(name string) *chat.Member {
		m, err := h.Join(message.NewUser(&Identity{id: name}))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	return h, join("alice"), join("bob")
}

func runCommand(h *Host, from *chat.Member, line string) error {
	cmd, ok := message.NewPublicMsg(line, from.User, from.User).ParseCommand()
	if !ok {
		return fmt.Errorf("not a command: %q", line)
	}
	return h.commands.Run(h.Room, *cmd)
}

func TestReplyAfterNameReuse(t *testing.T) {
	h, alice, bob := commandHost(t)
	if err := h.Leave(bob.User); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Join(message.NewUser(&Identity{id: "bob"})); err != nil {
		t.Fatal(err)
	}

	alice.SetReplyTo(bob.User)
	if err := runCommand(h, alice, "/reply hello"); err == nil || alice.ReplyTo() != nil {
		t.Error("reply accepted a disconnected user")
	}
	alice.SetReplyTo(bob.User)
	line, _, _ := h.AutoCompleteFunction(alice.User)("/reply", 6, '\t')
	if strings.Contains(line, "bob") || alice.ReplyTo() != nil {
		t.Errorf("stale reply completion: %q", line)
	}
}

func TestNameAndCommandCompletion(t *testing.T) {
	h, alice, _ := commandHost(t)
	alice.Identifier.(*Identity).SetSymbol("+")
	complete := h.AutoCompleteFunction(alice.User)
	if got, _, ok := complete("bo", 0, '\t'); ok {
		t.Errorf("completed an empty prefix to %q", got)
	}
	for _, line := range []string{"bo ", "bo\u00a0", "/unknown", "ali"} {
		if got, _, ok := complete(line, len(line), '\t'); ok {
			t.Errorf("unexpected completion of %q to %q", line, got)
		}
	}
	if got, _, ok := complete("/ban", 4, '\t'); !ok || got != "/ban " {
		t.Errorf("changed an exact command to %q", got)
	}
	if got, _, ok := complete("bo", 2, '\t'); !ok || got != "bob: " {
		t.Errorf("unexpected nickname completion: %q", got)
	}
}

func TestExitRestoresPasteMode(t *testing.T) {
	s, host := getHost(t, nil)
	defer s.Close()
	defer host.Close()
	go host.Serve()
	for _, cmd := range []string{"/exit", "/quit"} {
		err := sshd.ConnectShell(s.Addr().String(), "alice", func(r io.Reader, w io.WriteCloser) error {
			if _, err := io.WriteString(w, "/names\r"+cmd+"\r"); err != nil {
				return err
			}
			out, err := io.ReadAll(r)
			if !strings.Contains(string(out), "connected:") {
				t.Errorf("%s lost the preceding /names response", cmd)
			}
			if err == nil && !strings.Contains(string(out), "\x1b[?2004l") {
				t.Errorf("%s did not disable bracketed paste", cmd)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestPastedCommand(t *testing.T) {
	s, host := getHost(t, nil)
	defer s.Close()
	defer host.Close()
	go host.Serve()
	addr := s.Addr().String()
	err := sshd.ConnectShell(addr, "alice", func(r io.Reader, w io.WriteCloser) error {
		scanner := bufio.NewScanner(r)
		if !scanner.Scan() || !strings.Contains(scanner.Text(), "\x1b[?2004h") {
			return errors.New("bracketed paste was not enabled")
		}
		// Clear the pasted text before submitting a different command.
		if _, err := io.WriteString(w, "\x1b[200~/msg bob private\r\nmore\x1b[201~\x15/names\r"); err != nil {
			return err
		}
		for scanner.Scan() {
			line := stripPrompt(scanner.Text())
			if strings.Contains(line, "connected:") {
				return nil
			}
			if strings.Contains(line, "Err:") || strings.Contains(line, "Pasted command ignored") {
				return fmt.Errorf("paste submitted before Enter: %q", line)
			}
		}
		return errors.New("missing /names response after paste")
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInvalidModerationDuration(t *testing.T) {
	h, alice, bob := commandHost(t)
	alice.SetOp(true)
	for _, cmd := range []string{"/op bob typo", "/ban bob typo", "/op bob -5m", "/ban bob -5m", "/ban client=foo -5m"} {
		if err := runCommand(h, alice, cmd); err == nil || bob.IsOp() {
			t.Fatalf("%q should fail without changing permissions", cmd)
		}
	}
}

func TestRenameCollision(t *testing.T) {
	h, alice, bob := commandHost(t)
	alice.SetOp(true)
	if err := runCommand(h, alice, "/rename bob ALICE +"); err == nil {
		t.Fatal("accepted a name already in use")
	}
	if bob.Name() != "bob" {
		t.Fatalf("failed rename changed display name to %q", bob.Name())
	}
	if err := runCommand(h, alice, "/rename bob Rob +"); err != nil {
		t.Fatal(err)
	}
	if current, _ := h.MemberByID("rob"); current != bob || bob.Name() != "+ Rob" {
		t.Fatal("new name and symbol not applied to the same member")
	}
}

func TestRenameDoesNotBlockBroadcast(t *testing.T) {
	h, alice, bob := commandHost(t)
	for alice.HasMessages() {
		alice.ConsumeOne()
	}
	waiting := make(chan struct{})
	resume := make(chan struct{})
	bob.OnChange = func() {
		close(waiting)
		<-resume
	}
	done := make(chan error, 1)
	go func() { done <- h.Rename(bob, "rob") }()
	<-waiting
	sent := make(chan struct{})
	go func() {
		h.HandleMsg(message.NewAnnounceMsg("hello"))
		close(sent)
	}()
	select {
	case <-sent:
	case <-time.After(time.Second):
		t.Error("broadcast blocked by prompt update")
	}
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{" * bob is now known as rob.", " * hello"} {
		if !alice.HasMessages() {
			t.Fatalf("missing %q", want)
		}
		if got := alice.ConsumeOne().String(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestConcurrentRenameAndLeave(t *testing.T) {
	h, alice, bob := commandHost(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.Rename(bob, "rob")
		bob.SetOp(true)
	}()
	h.NamesPrefix("")
	message.DefaultTheme.ColorName(bob.User)
	bob.IsOp()
	if err := h.Leave(bob.User); err != nil {
		t.Fatal(err)
	}
	<-done
	if names := h.NamesPrefix(""); len(names) != 1 || names[0] != alice.ID() {
		t.Errorf("members after disconnect: %v", names)
	}
}

func TestHistoryAfterRename(t *testing.T) {
	h, alice, bob := commandHost(t)
	id := alice.Identifier.(*Identity)
	id.SetSymbol("+")
	h.HandleMsg(message.NewPublicMsg("hi", alice.User, alice.User))
	h.HandleMsg(message.NewEmoteMsg("waves", alice.User, alice.User))
	if err := h.Rename(alice, "rob"); err != nil {
		t.Fatal(err)
	}
	id.SetSymbol("-")
	check := func(user *chat.Member) {
		t.Helper()
		user.ConsumeOne() // Alice joined
		user.ConsumeOne() // Bob joined
		for _, want := range []string{"+ alice: hi", "** + alice waves"} {
			if got := user.ConsumeOne().String(); got != want {
				t.Errorf("%s received %q, want %q", user.ID(), got, want)
			}
		}
	}
	check(alice)
	check(bob)
	late, err := h.Join(message.NewUser(&Identity{id: "late"}))
	if err != nil {
		t.Fatal(err)
	}
	check(late)
}

func TestIgnoredMessageDoesNotChangeReply(t *testing.T) {
	h, alice, bob := commandHost(t)
	if err := runCommand(h, bob, "/ignore ALICE"); err != nil {
		t.Fatal(err)
	}
	if err := runCommand(h, alice, "/msg bob hello"); err != nil {
		t.Fatal(err)
	}
	if err := h.Rename(alice, "alex"); err != nil {
		t.Fatal(err)
	}
	for bob.HasMessages() {
		m := bob.ConsumeOne()
		if _, ok := m.(*message.PrivateMsg); ok {
			t.Fatal("ignored message reached the recipient")
		}
	}
	if bob.ReplyTo() != nil {
		t.Error("ignored message set the reply target")
	}
}
