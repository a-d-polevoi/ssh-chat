package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadTruncatedKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "allowlist")
	data := "# comment\n\nssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPUiNw0nQku4pcUCbZcJlIEAIf5bXJYTy/DKI1vh5b+P\nssh-ed25519"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	keys, err := loaderFromFile(path, nil)()
	if keys != nil || err == nil || !strings.Contains(err.Error(), path+":4:") {
		t.Fatalf("expected a parse error on line 4 and no partial result, got %v, %v", keys, err)
	}
}
