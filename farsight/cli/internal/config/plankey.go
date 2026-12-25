package config

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
)

// PlanKey is a pending install's plan key: 32 random bytes in lowercase hex,
// drawn once, with the entry's IDs (NewPlanKey), and "" on an entry begun
// without one.
//
// 'farcast install --plan' states the line its setup was verified with by
// PlanLineHMAC under this key (docs/design/install-wizard-design.md §5.6), so
// a plan's digest changes with the project's number and the plan never holds
// it. A plain hash would not do: a project's number is short enough for
// whoever reads the plan to try them all.
//
// It is kept in pending.yaml and nowhere else. It protects that one number
// and opens nothing. A record has no field for it, so a hand-off drops it
// with the entry. No error of this package quotes a pending.yaml
// (pendingParseError). A PlanKey, alone or in a Pending, prints as "plan key
// (not printed)" with fmt and slog, and encoding/json leaves it out of a
// Pending. fmt consults no method of a value under %p, or in an unexported
// field of a struct it prints, so neither is a way to print one: hold a
// Pending there by its pointer, which prints as an address.
type PlanKey string

// planKeyBytes is how many random bytes a plan key is.
const planKeyBytes = 32

// planKeyShape is a plan key's shape, and shapePlanKey is what a refusal
// calls it.
var planKeyShape = regexp.MustCompile(`^[0-9a-f]{64}$`)

const shapePlanKey = "64 of 0-9 and a-f"

// planKeyText is what a plan key prints as.
const planKeyText = "plan key (not printed)"

// String is planKeyText, never the key.
func (k PlanKey) String() string { return planKeyText }

// Format writes planKeyText for every verb fmt hands it.
func (k PlanKey) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, planKeyText) }

// LogValue is planKeyText for slog.
func (k PlanKey) LogValue() slog.Value { return slog.StringValue(planKeyText) }

// NewPlanKey draws a plan key from rnd, crypto/rand's Reader outside the
// tests.
func NewPlanKey(rnd io.Reader) (PlanKey, error) {
	if rnd == nil {
		return "", errors.New("draw a plan key: it needs a random source")
	}
	b := make([]byte, planKeyBytes)
	if _, err := io.ReadFull(rnd, b); err != nil {
		return "", fmt.Errorf("draw a plan key: %w", err)
	}
	return PlanKey(hex.EncodeToString(b)), nil
}

// PlanLineHMAC is line's HMAC-SHA-256 under key's 32 bytes, in lowercase hex:
// how a plan states the setup line, which is setupblock's SetupLine.Line,
// with no newline. It refuses a key that is not in its shape, none included:
// under a key anybody knows, the number in the line could be tried out. The
// refusal quotes neither the key nor the line.
func PlanLineHMAC(key PlanKey, line string) (string, error) {
	raw, err := hex.DecodeString(string(key))
	if err != nil || !planKeyShape.MatchString(string(key)) {
		return "", errors.New("a plan key is not " + shapePlanKey)
	}
	mac := hmac.New(sha256.New, raw)
	mac.Write([]byte(line))
	return hex.EncodeToString(mac.Sum(nil)), nil
}
