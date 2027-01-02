package sshd

import "testing"

func TestWindowChange(t *testing.T) {
	size := []byte{0, 0, 0, 100, 0, 0, 0, 24}
	if w, h, ok := parseWinchRequest(size); !ok || w != 100 || h != 24 {
		t.Fatalf("got %dx%d (ok=%v), want 100x24", w, h, ok)
	}
	if _, _, ok := parseWinchRequest(size[:4]); ok {
		t.Error("accepted a window change without a height")
	}
}
