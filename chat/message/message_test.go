package message

import "testing"

func TestMessage(t *testing.T) {
	var expected, actual string

	expected = " * foo"
	actual = NewAnnounceMsg("foo").String()
	if actual != expected {
		t.Errorf("Got: `%s`; Expected: `%s`", actual, expected)
	}

	u := NewUser(SimpleID("foo"))
	expected = "foo: hello"
	actual = NewPublicMsg("hello", u, u).String()
	if actual != expected {
		t.Errorf("Got: `%s`; Expected: `%s`", actual, expected)
	}

	expected = "** foo sighs."
	actual = NewEmoteMsg("sighs.", u, u).String()
	if actual != expected {
		t.Errorf("Got: `%s`; Expected: `%s`", actual, expected)
	}

	expected = "-> hello"
	actual = NewSystemMsg("hello", u).String()
	if actual != expected {
		t.Errorf("Got: `%s`; Expected: `%s`", actual, expected)
	}

	expected = "[PM from foo] hello"
	actual = NewPrivateMsg("hello", u, u).String()
	if actual != expected {
		t.Errorf("Got: `%s`; Expected: `%s`", actual, expected)
	}
}

func TestRenderWithoutHighlight(t *testing.T) {
	u := NewUser(SimpleID("alice"))
	m := NewPublicMsg("hello", u, u)
	if got := m.RenderFor(UserConfig{Theme: MonoTheme}); got != "alice: hello" {
		t.Errorf("unexpected plain message: %q", got)
	}
}

func TestLiteralTildes(t *testing.T) {
	for input, want := range map[string]string{
		"\\~~":              "~~",
		"`~~`":              "\x1b[48;5;22m~~\x1b[49m" + Reset,
		"[x](https://a/~~)": "\x1b]8;;https://a/~~\x1b\\x\x1b]8;;\x1b\\",
	} {
		if got := renderMarkdown(input); got != want {
			t.Errorf("renderMarkdown(%q) = %q, want %q", input, got, want)
		}
	}
}
