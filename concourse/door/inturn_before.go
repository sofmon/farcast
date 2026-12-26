//go:build !go1.27

package door

import "net/http"

// inTurn cannot do it: the switch is new in Go 1.27, which is what builds the
// door (check.sh).
func inTurn(*http.Server) {}
