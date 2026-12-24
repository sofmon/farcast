package setupblock

// The two Workload Identity counts (D4's "How it holds"), printed before the
// block creates anything, counts only.
//
// The rights are the permissions rightsPermissions names; a role carries them
// if its permission list holds any of them, a basic or a custom role
// included. A member of the project's Kubernetes pool, $PROJECT.svc.id.goog,
// is written principal:// or principalSet:// on that pool, or
// serviceAccount:$PROJECT.svc.id.goog[…].
//   - The first count is the bindings, on the project and on each of its
//     accounts, of a role carrying the rights to a member of that pool.
//   - The second is the project's accounts that hold a role carrying the
//     rights (a binding naming the account, on the project or on any of its
//     accounts) and that such a member can act as: a binding, on the account
//     or on the project, to such a member, of a role whose permission list
//     holds any of actPermissions (roles/iam.workloadIdentityUser, the token
//     creator role and the key admin role among them).
//
// Not counted: bindings inherited from a folder or the organization, which
// the block does not read, and chains through more than one account.
//
// Each role is described once (the sorted, distinct list of the roles that
// matter is the cache). A role the Owner cannot describe, a custom role in
// another project or organization among them, is unknown: a binding it
// decides counts as unknown, and so does a policy that cannot be read. A
// count other than 0, or anything unknown, asks y/N on the terminal, and a no
// stops the block before it creates anything. The APIs are enabled before
// the counts, so a no leaves them enabled: nothing is created, but the APIs
// are changed (the guide says so).

// countsQuestion and countsStop are the counts' y/N and the line a no
// prints.
const (
	countsQuestion = "A Workload Identity count is not 0, or was not read in full. Go on?"
	countsStop     = "Stopped before creating anything; the APIs above stay enabled."
	// countsStopMade is countsStop in a project the block made.
	countsStopMade = "Stopped before creating anything in the project; it stays, with the APIs above enabled."
)

// rightsPermissions are the permissions that change a pool's providers, the
// project's IAM policy or an account's.
var rightsPermissions = []string{
	"iam.workloadIdentityPoolProviders.create",
	"iam.workloadIdentityPoolProviders.update",
	"resourcemanager.projects.setIamPolicy",
	"iam.serviceAccounts.setIamPolicy",
}

// actPermissions are the permissions that let a member act as an account:
// mint its access token (getAccessToken); attach it to a workload that then
// runs as it (actAs); make a key for it, with which the member then
// authenticates as the account (serviceAccountKeys.create); or sign a JWT
// or a blob as it, which Google's token endpoint takes as the account's
// assertion and exchanges for its token (signJwt, signBlob) [inf: from
// Google's documented flows, not run]. A role holding any of them counts,
// whatever else it holds.
var actPermissions = []string{
	"iam.serviceAccounts.getAccessToken",
	"iam.serviceAccounts.actAs",
	"iam.serviceAccountKeys.create",
	"iam.serviceAccounts.signJwt",
	"iam.serviceAccounts.signBlob",
}

// poolMemberAwk is the awk function that tells a member of the project's
// Kubernetes pool, whose name is in the environment as WIPOOL.
const poolMemberAwk = `function pool_member(m) { return ((index(m, "principal://") == 1 || index(m, "principalSet://") == 1) && index(m, "/workloadIdentityPools/" ENVIRON["WIPOOL"] "/") > 0) || index(m, "serviceAccount:" ENVIRON["WIPOOL"] "[") == 1 }`

// countAwk counts, from the classes ($ROLES: role, tab, class), the
// accounts ($ACCTS) and the bindings ($BINDS: where, tab, role, tab,
// member), and prints four numbers: the first count, its unknown bindings,
// the second count, its unknown accounts. A class holds r for the rights, a
// for acting, n for neither, u for unknown.
const countAwk = `WIPOOL="$WIPOOL" awk -F '\t' '` + poolMemberAwk + `
FILENAME == ARGV[1] { cls[$1] = $2; next }
FILENAME == ARGV[2] { if ($0 != "") acct[$0] = 1; next }
{
  c = ($2 in cls) ? cls[$2] : "n"
  if (pool_member($3)) {
    if (c ~ /r/) n1++; else if (c == "u") u1++
    if (c ~ /a/) { if ($1 == "project") all = 1; else act[$1] = 1 }
    else if (c == "u") { if ($1 == "project") allu = 1; else actu[$1] = 1 }
  }
  if (index($3, "serviceAccount:") == 1) {
    a = substr($3, 16)
    if (a in acct) { if (c ~ /r/) holds[a] = 1; else if (c == "u") holdsu[a] = 1 }
  }
}
END {
  for (a in acct) {
    h = (a in holds); x = all || (a in act)
    if (h && x) n2++
    else if ((h || (a in holdsu)) && (x || allu || (a in actu))) u2++
  }
  printf "%d %d %d %d\n", n1, u1, n2, u2
}' "$ROLES" "$ACCTS" "$BINDS" >"$OUT"`

// counts writes the counts' lines. It needs the temporaries BINDS, ACCTS,
// ROLES, PERMS and NEEDED.
func (s *script) counts() {
	// The bindings: the project's, and each account's.
	s.line(`WIPOOL="$PROJECT.svc.id.goog"`)
	s.line(`UNREAD=0`)
	s.line(`: >"$BINDS"`)
	s.line(`if gcloud projects get-iam-policy "$PROJECT" --flatten='bindings[].members' --format='value(bindings.role,bindings.members)' --quiet </dev/null >"$OUT" 2>/dev/null; then`)
	s.line(`  awk -F '\t' '$1 != "" && $2 != "" { print "project\t" $1 "\t" $2 }' "$OUT" >>"$BINDS"`)
	s.line(`else`)
	s.line(`  UNREAD=$((UNREAD + 1))`)
	s.line(`fi`)
	s.line(`if gcloud iam service-accounts list --project="$PROJECT" --format='value(email)' --quiet </dev/null >"$ACCTS" 2>/dev/null; then`)
	s.line(`  while IFS= read -r A; do`)
	s.line(`    [ -n "$A" ] || continue`)
	s.line(`    if gcloud iam service-accounts get-iam-policy "$A" --project="$PROJECT" --flatten='bindings[].members' --format='value(bindings.role,bindings.members)' --quiet </dev/null >"$OUT" 2>/dev/null; then`)
	s.line(`      A="$A" awk -F '\t' '$1 != "" && $2 != "" { print ENVIRON["A"] "\t" $1 "\t" $2 }' "$OUT" >>"$BINDS"`)
	s.line(`    else`)
	s.line(`      UNREAD=$((UNREAD + 1))`)
	s.line(`    fi`)
	s.line(`  done <"$ACCTS"`)
	s.line(`else`)
	s.line(`  : >"$ACCTS"`)
	s.line(`  UNREAD=$((UNREAD + 1))`)
	s.line(`fi`)
	// The roles that matter: those bound to a member of the pool or to one
	// of the project's accounts, each described once.
	s.line(`WIPOOL="$WIPOOL" awk -F '\t' '`, poolMemberAwk, ` FILENAME == ARGV[1] { if ($0 != "") acct["serviceAccount:" $0] = 1; next } pool_member($3) || ($3 in acct) { print $2 }' "$ACCTS" "$BINDS" | sort -u >"$NEEDED"`)
	s.line(`: >"$ROLES"`)
	s.line(`while IFS= read -r R; do`)
	s.line(`  [ -n "$R" ] || continue`)
	s.line(`  C=u`)
	s.line(`  case "$R" in`)
	s.line(`    roles/*) set -- "$R" ;;`)
	s.line(`    projects/*/roles/*) X="${R#projects/}"; set -- "${R##*/}" --project="${X%%/*}" ;;`)
	s.line(`    organizations/*/roles/*) X="${R#organizations/}"; set -- "${R##*/}" --organization="${X%%/*}" ;;`)
	s.line(`    *) set -- ;;`)
	s.line(`  esac`)
	s.line(`  if [ "$#" -gt 0 ] && gcloud iam roles describe "$@" --flatten=includedPermissions --format='value(includedPermissions)' --quiet </dev/null >"$PERMS" 2>/dev/null; then`)
	s.line(`    C=n`)
	s.line(`    if grep -qxF`, grepPatterns(rightsPermissions), ` "$PERMS"; then`)
	s.line(`      C=r`)
	s.line(`    fi`)
	s.line(`    if grep -qxF`, grepPatterns(actPermissions), ` "$PERMS"; then`)
	s.line(`      C="${C%n}a"`)
	s.line(`    fi`)
	s.line(`  fi`)
	s.line(`  printf '%s\t%s\n' "$R" "$C" >>"$ROLES"`)
	s.line(`done <"$NEEDED"`)
	s.line(countAwk)
	s.line(`read -r N1 U1 N2 U2 <"$OUT"`)
	s.line(`echo "Workload Identity count 1, bindings that give a Kubernetes workload of this project rights over providers or IAM policies: $N1"`)
	s.line(`echo "Workload Identity count 2, accounts of this project holding such rights that a Kubernetes workload can act as: $N2"`)
	s.line(`if [ "$U1" != 0 ] || [ "$U2" != 0 ] || [ "$UNREAD" != 0 ]; then`)
	s.line(`  echo "Workload Identity counts, not read in full: $U1 bindings and $U2 accounts rest on a role that could not be described, and $UNREAD policies could not be read"`)
	s.line(`fi`)
	s.line(`if [ "$N1" = 0 ] && [ "$N2" = 0 ] && [ "$U1" = 0 ] && [ "$U2" = 0 ] && [ "$UNREAD" = 0 ]; then`)
	s.line(`  echo 'Workload Identity counts: both 0'`)
	s.line(`else`)
	stop := countsStop
	if s.made {
		stop = countsStopMade
	}
	s.ask("  ", countsQuestion, stop)
	s.line(`fi`)
}

// grepPatterns is each pattern as a grep -e word.
func grepPatterns(ps []string) string {
	out := ""
	for _, p := range ps {
		out += " -e " + p
	}
	return out
}
