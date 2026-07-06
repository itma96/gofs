package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoggers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.log")
	if err := InitLoggers(path); err != nil {
		t.Fatalf("InitLoggers(%q): %v", path, err)
	}

	Info.Print("mounted")
	Debug.Print("lookup")
	Error.Print("failed")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log file %q: %v", path, err)
	}

	got := string(data)
	for _, want := range []string{
		"INFO: ",
		"mounted",
		"DEBUG: ",
		"lookup",
		"ERROR: ",
		"failed",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("log output %q does not contain %q", got, want)
		}
	}
}
