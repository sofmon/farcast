package setupblock

// The role table: the one source of every grant the blocks make and remove,
// the console guide shows, and the tests check (the M3b plan's M3b.5; D4, D5).

// account is one of an instance's three service accounts.
type account int

const (
	readerAccount account = iota + 1
	writerAccount
	nodeAccount
)

// variable is the shell variable a block holds the account's email in.
func (a account) variable() string {
	switch a {
	case readerAccount:
		return "READER_SA"
	case writerAccount:
		return "WRITER_SA"
	}
	return "NODE_SA"
}

// word is the account's word in a block's lines and the guide.
func (a account) word() string {
	switch a {
	case readerAccount:
		return "reader"
	case writerAccount:
		return "writer"
	}
	return "node"
}

// id is the account's ID in inst.
func (a account) id(inst Instance) string {
	switch a {
	case readerAccount:
		return inst.ReaderAccount
	case writerAccount:
		return inst.WriterAccount
	}
	return inst.NodeAccount
}

// resource is what a grant is made on.
type resource int

const (
	onProject     resource = iota + 1
	onNodeAccount          // the node account alone: D4's actAs rule
)

// grant is one role an account is granted, and where.
type grant struct {
	member account
	role   string
	on     resource
	// conditional is the writer's storage grant: under phase 3's
	// condition, scoped to the instance's buckets, with the instance's
	// drawn title and no description (storageCondition).
	conditional bool
	// shownAs is the role's title, as the console's role picker shows it
	// [inf: from Google's predefined roles as known when this was written;
	// the guide gives the role's ID beside it, which is what binds].
	shownAs string
}

// roleTable is every grant, in the order the blocks make them:
//   - the writer, on the project: container.admin and artifactregistry.admin
//     unconditionally, and storage.admin under the storage condition;
//   - the writer, on the node account alone: iam.serviceAccountUser (D4's
//     actAs rule; never on the project);
//   - the reader, on the project: container.clusterViewer and the pool
//     viewer, which the read-back needs (D4);
//   - the node account, on the project: container.defaultNodeServiceAccount,
//     the minimum GKE documents for a node account (D4).
//
// No account holds a role that can change the project's or an account's IAM
// policy, a pool or a provider (D4): TestWriterAllowlist holds that. The
// writer's storage.admin and artifactregistry.admin do set the policies of
// buckets and repositories, which are not those.
var roleTable = []grant{
	{member: writerAccount, role: "roles/container.admin", on: onProject, shownAs: "Kubernetes Engine Admin"},
	{member: writerAccount, role: "roles/artifactregistry.admin", on: onProject, shownAs: "Artifact Registry Administrator"},
	{member: writerAccount, role: "roles/storage.admin", on: onProject, conditional: true, shownAs: "Storage Admin"},
	{member: writerAccount, role: "roles/iam.serviceAccountUser", on: onNodeAccount, shownAs: "Service Account User"},
	{member: readerAccount, role: "roles/container.clusterViewer", on: onProject, shownAs: "Kubernetes Engine Cluster Viewer"},
	{member: readerAccount, role: "roles/iam.workloadIdentityPoolViewer", on: onProject, shownAs: "IAM Workload Identity Pool Viewer"},
	{member: nodeAccount, role: "roles/container.defaultNodeServiceAccount", on: onProject, shownAs: "Kubernetes Engine Default Node Service Account"},
}

// bindingRole is the role each role ID's principal holds on its own account,
// and on no other (D3).
const bindingRole = "roles/iam.workloadIdentityUser"

// bindingRoleShownAs is bindingRole's title in the console [M3a's P2
// recorded it].
const bindingRoleShownAs = "Workload Identity User"

// accountOf is the account a role's principal is bound on.
func accountOf(r role) account {
	if r.writer {
		return writerAccount
	}
	return readerAccount
}

// setupAPIs are the APIs every route enables: D7's four (IAM, IAM
// Credentials, STS, Resource Manager), the ones install needs (phase 1's
// step 1: Kubernetes Engine and Artifact Registry), and Cloud Storage (the
// M3b plan's build defaults).
var setupAPIs = []string{
	"iam.googleapis.com",
	"iamcredentials.googleapis.com",
	"sts.googleapis.com",
	"cloudresourcemanager.googleapis.com",
	"container.googleapis.com",
	"artifactregistry.googleapis.com",
	"storage.googleapis.com",
}

// storageExpression is phase 3's condition expression
// (docs/runbooks/phase-3-validation.md), naming prefix: storage.admin holds
// for everything that is not a bucket or an object, and for the buckets, and
// their objects, whose names begin with prefix. prefix is prefixShape's.
func storageExpression(prefix string) string {
	return `(resource.type != "storage.googleapis.com/Bucket" && resource.type != "storage.googleapis.com/Object") || resource.name.startsWith("projects/_/buckets/` + prefix + `")`
}

// storageCondition is the file gcloud's --condition-from-file reads: the
// expression and the drawn title, each a single-quoted YAML scalar, and no
// description (D7). A single-quoted scalar takes the expression's double
// quotes as they are; neither value holds a single quote.
func storageCondition(inst Instance) []byte {
	return []byte("expression: '" + storageExpression(inst.BucketPrefix) + "'\n" +
		"title: '" + inst.ConditionTitle + "'\n")
}
