package sshd

import (
	"bytes"
	"io"
	"testing"
)

type fakeChannel struct {
	io.Reader
	io.Writer
}

func TestInputFilter(t *testing.T) {
	in := bytes.NewBufferString("a\x03b\nc\r\n\x03\nd\r")
	term := newLineEditor(fakeChannel{in, io.Discard})

	for _, want := range []string{"abc", "d"} {
		line, err := term.ReadLine()
		if err != nil {
			t.Fatalf("ReadLine() error: %v", err)
		}
		if line != want {
			t.Errorf("ReadLine() = %q, want %q", line, want)
		}
	}
	if _, err := term.ReadLine(); err != io.EOF {
		t.Errorf("ReadLine() error = %v, want io.EOF", err)
	}
}

func TestPasteLineFeed(t *testing.T) {
	in := bytes.NewBufferString("a\nb\x1b[200~c\nd\r\ne\x1b[201~\nf\r")
	term := newLineEditor(fakeChannel{in, io.Discard})
	term.SetBracketedPasteMode(true)
	if line, err := term.ReadLine(); err != nil || line != "abc d ef" {
		t.Fatalf("got %q, %v, want one editable line", line, err)
	}
}
