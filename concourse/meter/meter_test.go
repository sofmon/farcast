package meter

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/concourse/lease"
)

// table is one from a Linux machine, with other numbers.
const table = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 7000001      10    0    0    0     0          0         0  7000002      10    0    0    0     0       0          0
  eth0: 1000000    2000    0    0    0     0          0         0  3000000    4000    0    0    0     0       0          0
  eth1:5  1    0    0    0     0          0         0  42       1    0    0    0     0       0          0
`

func TestSent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "dev")
	c := Counter{Path: file}
	if n, err := c.Sent(); n != 0 || !errors.Is(err, ErrCount) {
		t.Errorf("without a file: %d, %v", n, err)
	}
	if err := os.WriteFile(file, []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Sent(); n != 3000042 || err != nil {
		t.Errorf("%d, %v", n, err)
	}
	// Each question reads the file again.
	if err := os.WriteFile(file, []byte(strings.Replace(table, "3000000", "3000001", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Sent(); n != 3000043 || err != nil {
		t.Errorf("%d, %v", n, err)
	}
	// It is what the server on the meter's port asks.
	var _ lease.PodMeter = c
}

func TestWhatIsNotUnderstoodIsNoZero(t *testing.T) {
	head := strings.Join(strings.SplitAfter(table, "\n")[:2], "")
	eth := func(sent string) string {
		return "  eth0: 1 2 3 4 5 6 7 8 " + sent + " 10 11 12 13 14 15 16\n"
	}
	if n, err := read(head + eth("9")); n != 9 || err != nil {
		t.Fatalf("%d, %v", n, err)
	}
	if n, err := read(head + strings.TrimSuffix(eth("9"), "\n")); n != 9 || err != nil {
		t.Errorf("without the last line's end: %d, %v", n, err)
	}
	for what, text := range map[string]string{
		"nothing":                       "",
		"only the head":                 head,
		"only lo":                       head + strings.Replace(eth("9"), "eth0", "lo", 1),
		"no head":                       eth("9") + eth("9") + eth("9"),
		"another order of the columns":  strings.Replace(head, "|bytes    packets errs drop fifo frame", "|packets  bytes   errs drop fifo frame", 1) + eth("9"),
		"another number of the columns": strings.Replace(head, "compressed multicast|bytes", "compressed|bytes", 1) + eth("9"),
		"a number too few":              head + "  eth0: 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15\n",
		"a number too many":             head + strings.Replace(eth("9"), " 16", " 16 17", 1),
		"no colon":                      head + strings.Replace(eth("9"), ":", " ", 1),
		"text for a number":             head + eth("x"),
		"a number below zero":           head + eth("-9"),
		"a number too large":            head + eth("18446744073709551616"),
		"a sum too large":               head + eth("18446744073709551615") + strings.Replace(eth("1"), "eth0", "eth1", 1),
		"an empty line in the middle":   head + "\n" + eth("9"),
		"a damaged line of lo":          head + "    lo: 1 2\n" + eth("9"),
	} {
		if n, err := read(text); n != 0 || !errors.Is(err, ErrCount) {
			t.Errorf("%s: %d, %v", what, n, err)
		}
	}
	if n, err := read(head + eth("18446744073709551615")); n != 18446744073709551615 || err != nil {
		t.Errorf("the largest number: %d, %v", n, err)
	}
}
