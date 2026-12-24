package main

import (
	"fmt"
	"html"
	"net/url"
	"strings"
)

// A frame is what every page of the site shares: the HTML <head>, the bar and
// the foot, with room for a page's own title, its description, its address
// and its body.
//
// The site's builder (website/build) writes whole pages. For the board it
// writes one more, website/frame.html: a page with nothing in it, whose bar
// marks the board as the part a reader is in. The program cuts its frame out
// of that file. A page elsewhere that is not there gets the frame of the
// first page, which stands behind no title of the bar.
type frame struct {
	beforeTitle, beforeDesc, beforeAddress, beforeBody, afterBody string
	origin                                                        string // https://farcast.one
	sheet                                                         string // one more style for the program's own pages, or ""
}

// The places a finished page is cut at. Each must be there exactly once, so a
// change in the builder that moves one fails loudly when the program starts,
// and in the tests before that.
const (
	titleOpen   = "<title>"
	titleClose  = "</title>"
	descOpen    = `<meta name="description" content="`
	addressOpen = `<link rel="canonical" href="`
	valueClose  = "\">\n"
	bodyOpen    = "<main id=\"main\">\n"
	bodyClose   = "\n</main>"
)

func cutFrame(page string) (frame, error) {
	var f frame
	// The title, the description and the address stand in the <head>. A page
	// may hold the same marks further down, in a drawing for one, so they are
	// counted in the <head> alone.
	top, _, ok := strings.Cut(page, "</head>")
	if !ok {
		return frame{}, fmt.Errorf("the frame's page has no </head>")
	}
	rest := page
	// take returns what stands before the mark and moves on behind it. The
	// mark must be there once, in all of within.
	take := func(mark, within string) (string, error) {
		if n := strings.Count(within, mark); n != 1 {
			return "", fmt.Errorf("the frame's page has %q %d times, not once", mark, n)
		}
		before, after, _ := strings.Cut(rest, mark)
		rest = after
		return before, nil
	}
	// value returns what stands before the end of an attribute's value, and
	// moves on behind it.
	value := func() (string, error) {
		before, after, ok := strings.Cut(rest, valueClose)
		if !ok {
			return "", fmt.Errorf("the frame's page has a value that does not end in %q", valueClose)
		}
		rest = after
		return before, nil
	}

	var err error
	if f.beforeTitle, err = take(titleOpen, top); err != nil {
		return frame{}, err
	}
	f.beforeTitle += titleOpen
	if _, err = take(titleClose, top); err != nil {
		return frame{}, err
	}
	if f.beforeDesc, err = take(descOpen, top); err != nil {
		return frame{}, err
	}
	f.beforeDesc = titleClose + f.beforeDesc + descOpen
	if _, err = value(); err != nil {
		return frame{}, err
	}
	if f.beforeAddress, err = take(addressOpen, top); err != nil {
		return frame{}, err
	}
	f.beforeAddress = valueClose + f.beforeAddress
	address, err := value()
	if err != nil {
		return frame{}, err
	}
	u, err := url.Parse(html.UnescapeString(address))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return frame{}, fmt.Errorf("the frame's page gives no https address as its own")
	}
	f.origin = "https://" + u.Host
	if f.beforeBody, err = take(bodyOpen, page); err != nil {
		return frame{}, err
	}
	f.beforeBody += bodyOpen
	if _, err = take(bodyClose, page); err != nil {
		return frame{}, err
	}
	f.afterBody = bodyClose + rest
	return f, nil
}

// page puts a body into the frame. The title and the description are text and
// are written as text. The body is HTML, and whoever made it answers for it.
// A page with no address of its own, such as one that says there is nothing
// here, gets none.
func (f frame) page(title, desc, path, body string) string {
	var b strings.Builder
	b.Grow(len(f.beforeTitle) + len(f.beforeDesc) + len(f.beforeAddress) + len(f.beforeBody) + len(f.afterBody) + len(body) + 512)
	b.WriteString(f.beforeTitle)
	b.WriteString(html.EscapeString(title))
	b.WriteString(f.beforeDesc)
	b.WriteString(html.EscapeString(desc))
	b.WriteString(f.beforeAddress)
	if path != "" {
		b.WriteString(addressOpen)
		b.WriteString(html.EscapeString(f.origin + path))
		b.WriteString(valueClose)
	}
	if f.sheet != "" {
		b.WriteString(`<link rel="stylesheet" href="`)
		b.WriteString(html.EscapeString(f.sheet))
		b.WriteString(valueClose)
	}
	b.WriteString(f.beforeBody)
	b.WriteString(body)
	b.WriteString(f.afterBody)
	return b.String()
}
