package quiet

import (
	"bytes"
	stdlog "log"
	"log/slog"
	"strings"
	"testing"
)

func TestLibraries(t *testing.T) {
	before := stdlog.Writer()
	t.Cleanup(func() { stdlog.SetOutput(before) })
	var out bytes.Buffer
	Libraries(slog.New(slog.NewTextHandler(&out, nil)))
	for range 1000 {
		stdlog.Printf("Unsolicited response starting with %q", "TEXT-FROM-OUTSIDE\n")
	}
	got := out.String()
	if n := strings.Count(got, "\n"); n != 10 || !strings.Contains(got, "times=512") || strings.Contains(got, "OUTSIDE") {
		t.Errorf("it is\n%s", got)
	}
}
