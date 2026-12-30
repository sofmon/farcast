//go:build walk

package order

import (
	"context"
	"net/http"
)

// Watch lets the free test at Google see the authority's answers as they come,
// below everything that this package leaves out of its own (ADR 0026, Phases,
// P3). f gets the way to the authority and gives the one to use.
func (c *Client) Watch(f func(http.RoundTripper) http.RoundTripper) { c.guard.next = f(c.guard.next) }

// Forget asks the authority to drop an authorization, by its address (RFC 8555,
// section 7.5.2). The product never does: this is the test's way to have the
// record looked at again.
func (c *Client) Forget(ctx context.Context, authorization string) error {
	return c.told(ctx, c.acme.RevokeAuthorization(ctx, authorization))
}
