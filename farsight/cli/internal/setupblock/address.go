package setupblock

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// The two blocks for an instance's public address (ADR 0026 decision 9). No
// identity of an instance may reserve an address or give one back, because
// such a right could not be limited to the instance's own. So a project's Owner
// does both.
//
// ReserveAddress is what the first `farcast publish add` shows, and every later
// one on an instance that publishes nothing. ReturnAddress is what `farcast
// publish check` and `farcast release` show, once no name leads there.

// AddressLineTag opens the line that ReserveAddress's block prints for farcast:
// the tag, the address itself and its name. It is short enough for a narrow
// window to keep it on one line. The name is last because farcast knows it: a
// line that was copied without its end is refused, and never read as a shorter
// address, which would be somebody else's.
const AddressLineTag = "a1"

// The kind of line, and its fields, as a LineError names them.
const (
	LineAddress      = "address"
	FieldAddressName = "address_name"
	FieldAddress     = "address"
)

// The questions, with the block's word for the project behind them.
const (
	reserveAddressQuestion = "Reserve one public address, which costs money for as long as it is held, turn on the certificate service, and let the writer account open accounts there?"
	returnAddressQuestion  = "Give this public address back? It can go to somebody else then."

	// returnAddressUnseen follows it where nobody knows the names, so the yes
	// covers that.
	returnAddressUnseen = " Which names lead to it is not known here, and this block looks at none of them. See at your DNS provider first that no name leads there."
)

// lookupName is the program that finds where a name leads: one IPv4 address a
// line. A name that does not exist, or has none, gives no line, and that is an
// answer. Every other failure ends with 3, a missing Python with 127, and then
// nobody knows. The tools without Python do not tell the two apart: getent ends
// with 2 for both.
//
// The dot behind the name keeps this shell's own search list out of it.
const lookupName = `import socket, sys
try:
    for a in socket.getaddrinfo(sys.argv[1] + ".", None, socket.AF_INET, socket.SOCK_STREAM):
        print(a[4][0])
except socket.gaierror as e:
    sys.exit(0 if e.errno in (socket.EAI_NONAME, getattr(socket, "EAI_NODATA", socket.EAI_NONAME)) else 3)`

// addressAPIs are what ReserveAddress turns on: the one that has the addresses,
// and Google's public certificate authority.
var addressAPIs = []string{"compute.googleapis.com", "publicca.googleapis.com"}

// certificateGrant lets the writer ask for the one-time secret with which an
// account at the certificate authority is opened (ADR 0026 decision 8). It
// opens nothing else. It is not in roleTable, because an instance that never
// publishes does not have it.
var certificateGrant = grant{member: writerAccount, role: "roles/publicca.externalAccountKeyCreator", on: onProject, shownAs: CertificateRole}

// CertificateRole is what Google's console calls the role of certificateGrant.
const CertificateRole = "Public CA External Account Key Creator"

// PublicAddress is an instance's public address: what it is called at Google,
// the region it is in, and, once it is known, the address itself.
type PublicAddress struct {
	Name, Region, Address string
}

// addressNameShape is an address's name at Compute Engine [doc: its REST page]:
// 1 to 63 of a-z, 0-9 and -, a letter first and no - last.
var addressNameShape = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`)

const (
	shapeAddressName = "1 to 63 of a-z, 0-9 and -, starting with a letter and not ending with -"
	shapeAddress     = "a public IPv4 address"
	shapeHostname    = "a hostname in small letters: 1 to 253 of a-z, 0-9, - and ., with a . in it"
)

// isPublicAddress is what concourse/routes accepts as one. There is one way to
// write such an address: netip refuses leading zeros.
func isPublicAddress(s string) bool {
	ip, err := netip.ParseAddr(s)
	return err == nil && ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate()
}

// hostnameShape is a hostname as the route record has it.
var hostnameShape = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// check refuses an address a block cannot be rendered from. known says that the
// address itself is needed.
func (a PublicAddress) check(known bool) error {
	switch {
	case !addressNameShape.MatchString(a.Name):
		return refuse("PublicAddress.Name is not %s", shapeAddressName)
	case !IsRegionName(a.Region):
		return refuse("PublicAddress.Region is not %s", shapeRegion)
	case known && !isPublicAddress(a.Address):
		return refuse("PublicAddress.Address is not %s", shapeAddress)
	case !known && a.Address != "":
		return refuse("PublicAddress.Address is set, and this block is what finds it out")
	}
	return nil
}

// ReserveAddress is the block that reserves the address. It turns on the two
// services, gives the writer certificateGrant, and reserves the address unless
// one with that name is there already. The address comes last, because it alone
// costs money: a project whose policy refuses the grant is left without one.
//
// Only when nothing was refused does it print the address line. So it can be
// pasted again after a failure, and prints the same address for as long as that
// one is held.
//
// The address is of the Standard network tier, as the entrance's Service asks
// for. Google's overview says that every region has it [doc, 2026-12-25].
func ReserveAddress(inst Instance, a PublicAddress) (Block, error) {
	if err := checkInstance(inst, needProject|needWriter); err != nil {
		return Block{}, err
	}
	if err := a.check(false); err != nil {
		return Block{}, err
	}
	s := &script{}
	s.open(Instance{Project: inst.Project, WriterAccount: inst.WriterAccount}, tagSetup, reserveAddressQuestion, "APIS", "FOUNDLINE", "WHY")
	s.enable(addressAPIs)
	s.addGrant(inst, certificateGrant)
	s.line(`if [ "$INCOMPLETE" = yes ]; then`)
	s.line(`  echo 'Stopped: no address was reserved.'`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.addressReads(a)
	s.line(`address_made() {`)
	s.line(`  gcloud compute addresses create `, s.q(a.Name), ` --region=`, s.q(a.Region), ` --network-tier=STANDARD --project="$PROJECT" --quiet </dev/null >"$OUT" 2>&1 || address_there`)
	s.line(`}`)
	s.line(`if ! retry address_read; then`)
	s.line(`  echo 'address: not read. Stopped: no address was reserved.'`)
	s.line(`  exit 1`)
	s.line(`elif [ "$FOUND" = yes ]; then`)
	s.line(`  echo 'address: exists'`)
	s.line(`elif retry address_made; then`)
	s.line(`  echo 'address: reserved'`)
	s.line(`else`)
	s.line(`  refused 'address'`)
	s.line(`  if grep -qi -e tier "$OUT"; then`)
	s.line(`    echo 'address: the message names the network tier. This address needs the Standard tier in this region'`)
	s.line(`  fi`)
	s.line(`  echo '`, stopLine, `'`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.line(`if ! retry address_there; then`)
	s.line(`  echo 'address: not read yet. It is reserved and costs money. Paste this block again in a minute.'`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.line(`if [ "$TIER" != STANDARD ] || [ "$KIND" != EXTERNAL ]; then`)
	s.line(`  echo 'address: one with this name is there, and it is not a public address of the Standard tier. This block did not make it and cannot use it.'`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.complete("Reservation",
		`echo 'Paste the next line back where you were asked for it:'`,
		`printf '%s %s %s\n' `+s.q(AddressLineTag)+` "$ADDRESS" `+s.q(a.Name))
	return s.block()
}

// addressReads defines the block's two reads of the address. address_read says
// with FOUND whether there is one with this name in this region. That there is
// none has to be said by Google, about this very name. gcloud's list would not
// do: when Google refuses it, gcloud prints a warning and an empty list, and
// ends with 0 [read in its source, api_lib/compute/lister.py, 581.0.0].
//
// address_there succeeds once there is one and its number is known.
//
// The address stands last in the line, because read takes two tabs for one. The
// reason of a failure goes to a file of its own, so that a refused create or
// delete keeps its own in OUT.
func (s *script) addressReads(a PublicAddress) {
	s.line(`address_read() {`)
	s.line(`  FOUND=no TIER='' KIND='' STATUS='' ADDRESS=''`)
	s.line(`  if ! gcloud compute addresses describe `, s.q(a.Name), ` --region=`, s.q(a.Region),
		` --format='value(networkTier,addressType,status,address)' --project="$PROJECT" --quiet </dev/null >"$FOUNDLINE" 2>"$WHY"; then`)
	s.line(`    grep -qF -e "addresses/"`, s.q(a.Name), `"' was not found" "$WHY" || return 1`)
	s.line(`    return 0`)
	s.line(`  fi`)
	s.line(`  FOUND=yes`)
	s.line(`  IFS="$TAB" read -r TIER KIND STATUS ADDRESS <"$FOUNDLINE" || return 1`)
	s.line(`}`)
	s.line(`address_there() {`)
	s.line(`  address_read || return 1`)
	s.line(`  case "$ADDRESS" in`)
	s.line(`    ''|*[!0-9.]*) return 1 ;;`)
	s.line(`  esac`)
	s.line(`}`)
}

// ReturnAddress is the block that gives the address back. names are every
// hostname that the instance had open, now or before. If one of them still
// leads to the address, or cannot be looked up, the block stops: whoever gets
// the address next would get its visitors. namesKnown false says that nobody
// knows them, and then the question says so.
//
// It also keeps an address that something still uses, one that has another
// number than the instance's, and one that it cannot read. An address that is
// not there is no failure, so the block can be pasted again.
//
// An instance whose address line never came back knows the name and not the
// number, and had no hostname open. For it a.Address is empty, and the block
// goes by the name, which was drawn for this instance alone.
func ReturnAddress(inst Instance, a PublicAddress, names []string, namesKnown bool) (Block, error) {
	if err := checkInstance(inst, needProject); err != nil {
		return Block{}, err
	}
	if err := a.check(a.Address != ""); err != nil {
		return Block{}, err
	}
	switch {
	case len(names) > 0 && !namesKnown:
		return Block{}, refuse("names are given and said not to be known")
	case len(names) > 0 && a.Address == "":
		return Block{}, refuse("PublicAddress.Address is needed, because names may lead to it")
	}
	for i, n := range names {
		if len(n) > 253 || !hostnameShape.MatchString(n) {
			return Block{}, refuse("names[%d] is not %s", i, shapeHostname)
		}
	}
	names = slices.Compact(slices.Sorted(slices.Values(names)))

	question := returnAddressQuestion
	if !namesKnown {
		question += returnAddressUnseen
	}
	s := &script{}
	s.open(Instance{Project: inst.Project}, tagStep, question, "FOUNDLINE", "WHY", "NAMES")
	if a.Address != "" {
		s.line(`OURS=`, s.q(a.Address))
	}
	if len(names) > 0 {
		s.lookUp(names)
	}
	s.addressReads(a)
	s.line(`address_gone() {`)
	s.line(`  gcloud compute addresses delete `, s.q(a.Name), ` --region=`, s.q(a.Region), ` --project="$PROJECT" --quiet </dev/null >"$OUT" 2>&1 || { address_read && [ "$FOUND" = no ]; }`)
	s.line(`}`)
	s.line(`if ! retry address_read; then`)
	s.line(`  INCOMPLETE=yes`)
	s.line(`  echo 'address: not read; kept'`)
	s.line(`elif [ "$FOUND" = no ]; then`)
	s.line(`  echo 'address: absent'`)
	if a.Address != "" {
		s.line(`elif [ "$ADDRESS" != "$OURS" ]; then`)
		s.line(`  echo 'address: one with this name is there, and its number is another. It is kept, because this block does not know whose it is.'`)
		s.line(`  exit 1`)
	}
	s.line(`elif [ "$TIER" != STANDARD ] || [ "$KIND" != EXTERNAL ]; then`)
	s.line(`  echo 'address: one with this name is there, and it is not a public address of the Standard tier. It is kept, because this instance never had such a one.'`)
	s.line(`  exit 1`)
	s.line(`elif [ "$STATUS" != RESERVED ]; then`)
	s.line(`  echo 'address: still in use; kept. Its load balancer has to go first, which needs some minutes after the site was closed. Then paste this block again.'`)
	s.line(`  exit 1`)
	s.line(`elif retry address_gone; then`)
	s.line(`  echo 'address: given back'`)
	s.line(`else`)
	s.line(`  refused 'address'`)
	s.line(`fi`)
	s.complete("Return of the address")
	return s.block()
}

// lookUp stops the block unless every name was looked up and none leads to the
// address.
func (s *script) lookUp(names []string) {
	s.hereDoc("NAMES", tagNames, []byte(strings.Join(names, "\n")))
	s.line(`LOOKUP=`, `'`, lookupName, `'`)
	s.line(`LEADS=no UNSEEN=no`)
	s.line(`while read -r N; do`)
	s.line(`  if ! python3 -I -c "$LOOKUP" "$N" </dev/null >"$OUT" 2>/dev/null; then`)
	s.line(`    echo "$N: could not be looked up"`)
	s.line(`    UNSEEN=yes`)
	s.line(`  elif grep -qxF -e "$OURS" "$OUT"; then`)
	s.line(`    echo "$N: still leads to this address"`)
	s.line(`    LEADS=yes`)
	s.line(`  fi`)
	s.line(`done <"$NAMES"`)
	s.line(`if [ "$LEADS" = yes ]; then`)
	s.line(`  echo 'Stopped: the address is kept. Take these names away at your DNS provider first. A change can need an hour or more until it is seen here.'`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.line(`if [ "$UNSEEN" = yes ]; then`)
	s.line(`  echo 'Stopped: the address is kept, because a name that could not be looked up may still lead to it. Paste this block again later. If its DNS stays broken and the name is not yours any more, give the address back in the Google Cloud console.'`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.line(`echo 'names: none leads to this address'`)
}

// AddressLine is the address line's values.
type AddressLine struct {
	Name, Address string
}

// CheckAddressLine reads the line that ReserveAddress's block printed, and
// requires its name to be the one that was drawn. Every refusal is a
// *LineError, but for a name that is none, which is a caller's bug.
func CheckAddressLine(line, name string) (AddressLine, error) {
	if !addressNameShape.MatchString(name) {
		return AddressLine{}, refuse("the name an address line is checked against is not %s", shapeAddressName)
	}
	v, err := addressKind.split(line)
	if err != nil {
		return AddressLine{}, err
	}
	got := AddressLine{Name: v[1], Address: v[0]}
	switch {
	case got.Name == "":
		return AddressLine{}, addressKind.refuse(FieldAddressName, ReasonAbsent)
	case !addressNameShape.MatchString(got.Name):
		return AddressLine{}, addressKind.refuse(FieldAddressName, ReasonShape)
	case got.Name != name:
		return AddressLine{}, addressKind.refuse(FieldAddressName, ReasonMismatch)
	case got.Address == "":
		return AddressLine{}, addressKind.refuse(FieldAddress, ReasonAbsent)
	case !isPublicAddress(got.Address):
		return AddressLine{}, addressKind.refuse(FieldAddress, ReasonShape)
	}
	return got, nil
}
