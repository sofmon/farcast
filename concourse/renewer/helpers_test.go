package renewer

import (
	"net/http"
	"strings"

	"github.com/sofmon/farcast/concourse/order/ordertest"
)

// refusing makes the authority refuse everything at a path, and counts.
func refusing(path string, asked *int) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, path) {
			return false
		}
		*asked++
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"type":"urn:ietf:params:acme:error:unauthorized","detail":"` + ordertest.Marker + `"}`))
		return true
	}
}
