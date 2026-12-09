package terminal

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestShellScriptUsesLF(t *testing.T) {
	path := filepath.Join("..", "..", "shell", "shell-integration.bash")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte{'\r'}) {
		t.Fatal("shell-integration.bash must use LF line endings")
	}
	if !bytes.Contains(b, []byte(`7633;C`)) || !bytes.Contains(b, []byte(`7633;D;`)) || !bytes.Contains(b, []byte(`7633;T;`)) {
		t.Fatal("shell script is missing audit markers")
	}
}
