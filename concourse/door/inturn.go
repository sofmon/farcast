//go:build go1.27

package door

import "net/http"

// inTurn makes all answers on an HTTP/2 connection move forward together. Since
// 1.27, Go sends what the browser calls urgent first. On a slow line the rest
// would then stand still until patience ends it, although the visitor reads all
// the time.
func inTurn(s *http.Server) { s.DisableClientPriority = true }
