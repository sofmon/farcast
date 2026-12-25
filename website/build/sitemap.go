package main

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

var (
	markup  = regexp.MustCompile(`<[^>]*>`)
	opening = regexp.MustCompile(`(?s)<open [^>]*title="([^"]+)"[^>]*>(.*?)</open>`)
	closed  = regexp.MustCompile(`<ask q="([^"]+)"`)
	para    = regexp.MustCompile(`(?s)<p[^>]*>(.*?)</p>`)
)

func plain(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(markup.ReplaceAllString(s, ""))), " ")
}

// sitemap writes the plan of the site from its pages, so the two cannot differ.
func sitemap(all []source) string {
	var b strings.Builder
	fmt.Fprintf(&b, `# The sitemap of farcast.one

Written by `+"`go run ./website/build`"+` from the pages themselves. Do not edit it here.

%d pages. Each answers one question, opens with the whole answer, and keeps the detail one step further away.

## The bar at the top

| Title | First page | In this part | See also |
|---|---|---|---|
`, len(all))
	names := func(ps []string) string {
		var t []string
		for _, p := range ps {
			t = append(t, byPath[p].title)
		}
		return strings.Join(t, ", ")
	}
	for _, f := range bar {
		if f.alone() {
			fmt.Fprintf(&b, "| **%s** | `%s` | a link, with no sheet | |\n", f.name, f.first)
			continue
		}
		fmt.Fprintf(&b, "| **%s** | %s | %s | %s |\n", f.name, byPath[f.first].title, names(f.pages), names(f.also))
	}
	fmt.Fprintf(&b, "\nThe foot of every page lists all of them.\n\n**%s**, `%s`, is not one of the %d. The program that will serve the site writes it, from what people post. It answers: *%s*\n", board.title, board.path, len(all), board.question)
	for _, s := range all {
		fmt.Fprintf(&b, "\n## %s `%s`\n\n**%s**\n", s.title, s.path, s.question)
		var sections []string
		for i, m := range opening.FindAllStringSubmatch(s.body, -1) {
			if i == 0 && s.path != "/" {
				if p := para.FindStringSubmatch(m[2]); p != nil {
					fmt.Fprintf(&b, "\n> %s\n", plain(p[1]))
				}
				continue
			}
			sections = append(sections, plain(m[1]))
		}
		b.WriteString("\n")
		if len(sections) > 0 {
			fmt.Fprintf(&b, "- **On the page:** %s\n", strings.Join(sections, "; "))
		}
		var asks []string
		for _, m := range closed.FindAllStringSubmatch(s.body, -1) {
			asks = append(asks, plain(m[1]))
		}
		if len(asks) > 0 {
			fmt.Fprintf(&b, "- **Only if they want more:** %s\n", strings.Join(asks, " "))
		}
		fmt.Fprintf(&b, "- **Rests on:** %s\n", s.rests)
	}
	return b.String()
}
