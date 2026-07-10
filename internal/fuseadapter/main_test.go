package fuseadapter_test

// TestMain runs once for the whole package's test binary.
// It silences the gofs loggers before any test runs —
// set-once global state belongs here.

import (
	"io"
	"log"
	"os"
	"testing"

	"gofs/internal/logging"
)

func TestMain(m *testing.M) {
	logging.Info = log.New(io.Discard, "INFO: ", 0)
	logging.Debug = log.New(io.Discard, "DEBUG: ", 0)
	logging.Error = log.New(io.Discard, "ERROR: ", 0)
	os.Exit(m.Run())
}
