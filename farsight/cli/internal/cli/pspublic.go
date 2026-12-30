package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/routes"
)

// What ps says of the public side (docs/design/concourse-p310-design.md).

// psPublic is that part of the listing. All of it is absent on an instance that
// never published.
type psPublic struct {
	State publicAnswer `json:"public_state,omitempty"`
	// Elsewhere are the public applications that have no row.
	Elsewhere []psElsewhere `json:"public_not_listed,omitempty"`
	// stopped says for the visitors' entrance and the certificate renewer why
	// they have no copy, where they have a row that says 0.
	stopped []string
}

// psElsewhere is a public application without a row, and why it has none.
type psElsewhere struct {
	Namespace string   `json:"namespace"`
	Name      string   `json:"name"`
	PublicAt  []string `json:"public_at"`
	Why       string   `json:"why"` // one of the three below
}

const (
	elsewhereUnknown = "namespace_not_listed" // this machine does not look there
	elsewhereUnread  = "namespace_not_read"
	elsewhereGone    = "not_there"
)

// addPublic puts what the look found into the listing. listed are the namespaces
// that it covers, only is the one that --namespace names, and unread are those
// that could not be listed. With --namespace a site in another one is no news.
func (r *psResult) addPublic(k *publicLook, listed []string, only string, unread []string) {
	r.State = k.shown().State
	if k.opened() {
		at := map[appAt][]string{}
		for _, p := range openPaths(k.record, "") {
			at[p.at()] = append(at[p.at()], "https://"+p.hostname)
		}
		for i, a := range r.Apps {
			here := appAt{a.Namespace, a.Name}
			r.Apps[i].PublicAt = at[here]
			delete(at, here)
		}
		for here, addresses := range at {
			if only != "" && here.namespace != only {
				continue
			}
			why := elsewhereGone
			switch {
			case slices.Contains(unread, here.namespace):
				why = elsewhereUnread
			case !slices.Contains(listed, here.namespace):
				why = elsewhereUnknown
			}
			r.Elsewhere = append(r.Elsewhere, psElsewhere{Namespace: here.namespace, Name: here.app, PublicAt: addresses, Why: why})
		}
		slices.SortFunc(r.Elsewhere, func(a, b psElsewhere) int {
			return strings.Compare(a.Namespace+"/"+a.Name, b.Namespace+"/"+b.Name)
		})
	}
	for i, a := range r.Apps {
		r.Apps[i].DoorAlone = a.door && len(a.PublicAt) == 0 && (r.State == publicOpen || r.State == publicNothingOpen)
		if a.Desired == 0 && servesVisitors(a) {
			r.stopped = append(r.stopped, k.whyStopped(a.Name))
		}
	}
}

// servesVisitors reports whether a row is the visitors' entrance or the
// certificate renewer. TechnoCore stops the entrance for other reasons than an
// application, and the renewer never. A farcast command starts both again.
func servesVisitors(a psApp) bool {
	return a.Namespace == routes.Namespace && (a.Name == deploy.Entrance || a.Name == deploy.Renewer)
}

// whyStopped is why a part that serves visitors has no copy.
func (k *publicLook) whyStopped(deployment string) string {
	name := "The visitors' entrance"
	if deployment == deploy.Renewer {
		name = "The certificate renewer"
	}
	switch k.stands() {
	case publicNever, publicNothingOpen:
		return name + " is at 0 replicas, because nothing is public now."
	case publicLost, publicNotRead:
		return name + " is at 0 replicas."
	}
	why := "it has no copy"
	for _, l := range k.partLines() {
		if deployment == deploy.Entrance && l.What == "visitors_entrance" || deployment == deploy.Renewer && l.What == "certificate_renewer" {
			why = l.Says
		}
	}
	return name + " is at 0 replicas: " + why + "."
}

func (r psResult) writePublic(w io.Writer) {
	for _, line := range r.stopped {
		fprintf(w, "\n%s\n", terminalText(line))
	}
	if len(r.Elsewhere) > 0 {
		fprintf(w, "\nPublic, and not in this list:\n")
		for _, e := range r.Elsewhere {
			fprintf(w, "  %-22s public at %s: %s\n", terminalText(e.Namespace+"/"+e.Name), strings.Join(e.PublicAt, ", "), e.says(r.Instance))
		}
	}
	for _, a := range r.Apps {
		if a.DoorAlone {
			fprintf(w, "\n%s.\n", fmt.Sprintf(msgDoorNowhere+msgDoorNext, terminalText(a.Namespace+"/"+a.Name)))
		}
	}
	switch {
	case r.State == publicLost:
		fprintf(w, "\nWhat is public is not known, because the route record is lost or damaged.\n")
	case r.State == publicNotRead:
		fprintf(w, "\nWhether something is public is not known, because it could not be read.\n")
	case r.State == publicNothingOpen && len(r.stopped) == 0:
		fprintf(w, "\nNothing is public now.\n")
	}
}

func (e psElsewhere) says(instance string) string {
	switch e.Why {
	case elsewhereUnread:
		return "its namespace could not be read"
	case elsewhereGone:
		return "it does not run there"
	}
	return fmt.Sprintf("another machine may have deployed it. 'farcast ps %s --namespace %s' looks there", instance, terminalText(e.Namespace))
}
