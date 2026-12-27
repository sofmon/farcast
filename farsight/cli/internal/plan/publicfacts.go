package plan

// The facts of `farcast publish` (ADR 0026 decision 1): what it opens to the
// internet or closes, what that may cost, who makes the certificates, and which
// DNS records have to be there. What changes by itself is in none of them, such
// as the spending, the time or what stands in DNS now: a plan that bound it
// could not be confirmed. Document.Seen shows such things. The one exception is
// how the site stands, and why (PublicBudgetFact.State): from another state the
// same command does something else, so the plan no longer holds.

// ------------------------------------------------------------------ public route

// PublicRouteFact is one hostname that the command opens or closes.
type PublicRouteFact struct {
	Type string `json:"type"`
	// Action is PublicOpen or PublicClose.
	Action      string `json:"action"`
	Hostname    string `json:"hostname"`
	Namespace   string `json:"namespace"`
	Application string `json:"application"`
	// Image is what the application runs, "" when it is not there or could not
	// be read, which does not keep a hostname from being closed. Origin is the
	// label that ties it to its repository, manifest file, instance and
	// namespace.
	Image  string `json:"image"`
	Origin string `json:"origin"`
	// Repository is the one that this machine deployed the application from, ""
	// when this machine's record does not have the origin that runs.
	Repository string `json:"repository"`
	// Restarts is true when the application's Pod is replaced, because the app's
	// door goes into it or out of it.
	Restarts bool `json:"restarts"`
	// OnlyOfApplication and OnlyOfInstance say that no other hostname leads
	// there: opened, it is the first one, and closed, the last one.
	OnlyOfApplication bool `json:"only_of_application"`
	OnlyOfInstance    bool `json:"only_of_instance"`
}

// What a command does to a hostname.
const (
	PublicOpen  = "open"
	PublicClose = "close"
)

func (PublicRouteFact) FactType() string { return TypePublicRoute }

// ------------------------------------------------------------------ public budget

// PublicBudgetFact is the month's budget for public traffic and its speed, as
// the command leaves them, and the state of the site that it starts from.
type PublicBudgetFact struct {
	Type string `json:"type"`
	// The amounts are USD a month, in cents. Before is 0 when there was none.
	BeforeCents int64 `json:"before_cents"`
	AfterCents  int64 `json:"after_cents"`
	BeforeMbps  int   `json:"before_mbps"`
	AfterMbps   int   `json:"after_mbps"`
	// Limit is the cost limit that TechnoCore enforces, as decimal text with
	// every digit it has.
	Limit string `json:"limit"`
	// Fits is true when the standing cost and the budget were added up and stay
	// within 90% of the limit. It is false when nobody had to, because the
	// amount does not go up. A sum that does not fit is a block.
	Fits bool `json:"fits"`
	// State is "open", "resting", "closed", or "" where nothing is public, and
	// Reason is TechnoCore's word for why it is closed.
	State  string `json:"state"`
	Reason string `json:"reason"`
}

func (PublicBudgetFact) FactType() string { return TypePublicBudget }

// ------------------------------------------------------------------ certificate authority

// CertificateAuthorityFact is who makes the certificates of what is public, and
// what happens to the instance's account there.
type CertificateAuthorityFact struct {
	Type string `json:"type"`
	Name string `json:"name"`
	// Browsers is false for an authority that is for tests.
	Browsers bool `json:"browsers"`
	// Terms is the link to the agreement that a new account accepts, "" when no
	// account is opened, or when the authority has no such link.
	Terms string `json:"terms"`
	// Account is one of the Account* words.
	Account string `json:"account"`
	// Address is the account that the route record names now, "" for none.
	Address string `json:"address"`
}

// What happens to the account at the certificate authority.
const (
	AccountOpened   = "opened"
	AccountKept     = "kept"
	AccountReplaced = "replaced"
	// AccountLeft is a replaced account that farcast cannot close, because this
	// machine does not have its key.
	AccountLeft = "replaced_not_closed"
)

func (CertificateAuthorityFact) FactType() string { return TypeCertificateAuthority }

// ------------------------------------------------------------------ dns record

// DNSRecordFact is one record that has to be in DNS. Nobody but the operator
// sets it. A value that names an account which does not exist yet has <account>
// in its place.
type DNSRecordFact struct {
	Type   string `json:"type"`
	Name   string `json:"name"`
	Record string `json:"record"` // "A", "CAA" or "TXT"
	Value  string `json:"value"`
	// Remove is true for a record that should go.
	Remove bool `json:"remove"`
}

func (DNSRecordFact) FactType() string { return TypeDNSRecord }
