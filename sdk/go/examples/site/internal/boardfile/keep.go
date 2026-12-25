package boardfile

import "time"

// How long the board keeps what nobody may read any more. The site's program
// deletes from storage by these, and the owner's helper deletes by them from
// the copy in its folder. So they stand here, and in neither of the two.
const (
	// KeepUnread is how long a post waits to be read before it runs out, and
	// how long the note of a post that was never shown is kept.
	KeepUnread = 30 * 24 * time.Hour

	// KeepUnnamed is how long the fingerprint of a password is kept after
	// nothing names its mark any more. It is longer than a day, because the
	// board counts the people who began today by these fingerprints.
	KeepUnnamed = 48 * time.Hour
)

// RanOut reports whether something of a day was kept for as long as the
// board keeps what nobody read: KeepUnread, counted from the end of that day,
// because a day does not say the hour.
func RanOut(since, now time.Time) bool { return now.Sub(since) >= KeepUnread+24*time.Hour }
