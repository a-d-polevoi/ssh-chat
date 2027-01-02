package sanitize

import "testing"

func TestName(t *testing.T) {
	for input, want := range map[string]string{
		"12345678901234567": "1234567890123456",
		"Alice_1.+-":        "Alice_1.+-",
		"@ Андрей!":         "",
		"123456789012345ЯZ": "123456789012345Z",
		"\r\n\x1b []":       "",
	} {
		if got := Name(input); got != want {
			t.Errorf("Name(%q) = %q, want %q", input, got, want)
		}
	}
}
