package keyholder

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/sofmon/farcast/datasphere"
)

// Header names carried by the data path.
//
// The logical key rides a header, base64-encoded, rather than a URL path or
// query. Both halves of that matter. A logical key is raw bytes that
// participate in authentication — this module performs no Unicode folding, no
// slash collapsing, no trimming — and net/http cleans request paths, so a key
// routed through a path would arrive silently different from the one written,
// making the object permanently unreadable. Base64 keeps arbitrary UTF-8,
// embedded newlines and non-normalized forms byte-exact through a header that
// must stay ASCII. It also keeps logical keys out of request logs, which are
// the one place a name would otherwise leak in the clear.
const (
	HeaderKey    = "X-Farcast-Key"
	HeaderPrefix = "X-Farcast-Prefix"
	HeaderScope  = "X-Farcast-Scope"
	HeaderCode   = "X-Farcast-Code"
)

// Content types the unseal endpoint accepts. The endpoint contract is "opaque
// bytes, encoding named by Content-Type", so the sealed form can arrive
// alongside the plain one without the route changing.
const (
	ContentTypeSealed = "application/vnd.farcast.sealed-bundle"
	ContentTypePin    = "application/json"
)

// PinOverride is the value of the unseal route's pin parameter that skips the
// key pin. Only the operator, unsealing, may send it.
const PinOverride = "override"

// PinPath is where the operator raises a running replica's key pin.
const PinPath = "/v1/pin"

// SealChallengePath is where a pusher fetches the single-use challenge it must
// answer before this process will accept key material.
const SealChallengePath = "/v1/seal-challenge"

// DefaultMaxObjectBytes caps a single object. It matches the blob format's own
// object cap; streaming for larger objects is an interface decision the frozen
// StorageAPI does not yet carry.
const DefaultMaxObjectBytes = 64 << 20

// StoreFor builds a Store over a scope's key material.
//
// It is a seam rather than a Provider field so the HTTP layer holds no
// knowledge of buckets or cloud adapters — the layering rule, in the type
// system. A Store is built per request rather than cached: an unseal can
// replace key material at any moment, and a cached Store would keep serving
// the retired keys.
type StoreFor func(datasphere.Scope) (*datasphere.Store, error)

// Config parameterizes a keyholder's HTTP surface.
type Config struct {
	// Instance is the instance this keyholder serves.
	Instance string
	// Vault holds the key material and the seal state.
	Vault *Vault
	// Stores builds a Store for a scope.
	Stores StoreFor
	// Challenger opens sealed bundles. Nil mints one, which is the normal
	// case: the recipient key must be per process and must not outlive it.
	Challenger *Challenger
	// MaxObjectBytes caps a single object; zero means DefaultMaxObjectBytes.
	MaxObjectBytes int64
	// Log receives structured events. Key material never reaches it, and
	// neither do logical keys.
	Log *slog.Logger
	// Node is the name of the Kubernetes node this process runs on, as the
	// Downward API gave it in EnvNode. Empty when the manifest predates it.
	//
	// It is reported on the control surface only, so the operator can see
	// two replicas sharing a node: one node repair restarts both, and both
	// come back sealed. It never takes part in a decision.
	Node string
}

// EnvNode is the environment variable the deploy fills from the Pod's
// spec.nodeName. A Pod never changes node, and an eviction is a new Pod and a
// new process, so a value read once at start cannot go stale.
const EnvNode = "DATASPHERED_NODE"

// Server is the keyholder's HTTP surface. It exposes three muxes rather than
// one, because the three audiences are different and must not share a port:
// the kubelet (unauthenticated, must work while sealed), the operator and
// keepers (mTLS, may change the seal state), and applications, AllThing and
// devices (mTLS, may read and write plaintext).
type Server struct {
	cfg        Config
	challenger *Challenger
	max        int64
	log        *slog.Logger
}

// NewServer validates the configuration and returns the surface.
func NewServer(cfg Config) (*Server, error) {
	if cfg.Instance == "" {
		return nil, errors.New("keyholder: instance is required")
	}
	if cfg.Vault == nil {
		return nil, errors.New("keyholder: vault is required")
	}
	if cfg.Stores == nil {
		return nil, errors.New("keyholder: a StoreFor seam is required")
	}
	max := cfg.MaxObjectBytes
	if max <= 0 {
		max = DefaultMaxObjectBytes
	}
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	challenger := cfg.Challenger
	if challenger == nil {
		var err error
		if challenger, err = NewChallenger(); err != nil {
			return nil, err
		}
	}
	return &Server{cfg: cfg, challenger: challenger, max: max, log: log}, nil
}

// StatusHandler serves the probes and the seal state.
//
// It carries no key material and no plaintext, which is what lets it run
// unauthenticated on a port the kubelet can reach — and, more importantly,
// what lets it be published for NOT-ready pods. When every replica is sealed
// the data Service has no endpoints at all, so without a status endpoint that
// answers while sealed, an application would receive an opaque dial error
// instead of ErrStorageSealed: the ADR's flagship contract failing in exactly
// the scenario it was written for.
func (s *Server) StatusHandler() http.Handler {
	mux := http.NewServeMux()

	// Liveness must NEVER fail because the keyholder is sealed. A sealed
	// keyholder is healthy and waiting; failing liveness here would restart
	// it in a loop, and every restart is another seal. This is the single
	// most dangerous misconfiguration in the deployment.
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})

	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if s.cfg.Vault.Ready() {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "ready")
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, string(s.cfg.Vault.State().Phase))
	})

	mux.HandleFunc("GET /v1/state", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, stateBody(s.cfg.Instance, s.cfg.Vault.State()))
	})

	return mux
}

// ControlHandler serves the operator and, from 5.4, keeper devices. Every
// route here changes or reports the seal state; none of them touch stored
// data. The caller wraps it in mTLS that admits only operator and keeper
// leaves.
//
// Authenticated is not authorized. This handler used to assume that a peer
// the listener admitted could do anything the surface offers, and the
// listener admits every keeper — so any keeper could release an operator
// hold, unseal through one by claiming intent=operator-unseal, or place a hold
// in the operator's name. Each route now reads the caller's identity and
// decides from its role, the same way the data path does. It also no longer
// depends on the listener being configured correctly: ControlTLS skips its
// URI check entirely when it is given no allow function.
func (s *Server) ControlHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /v1/state", func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.controlCaller(r); err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, s.controlStateBody(s.cfg.Vault.State()))
	})

	mux.HandleFunc("GET "+SealChallengePath, func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.controlCaller(r); err != nil {
			s.fail(w, r, err)
			return
		}
		ch, err := s.challenger.Issue()
		if err != nil {
			s.log.Warn("challenge refused", "error", err)
			writeJSONWithCode(w, http.StatusTooManyRequests, CodeBadRequest,
				errorResponse{Code: CodeBadRequest, Message: "cannot issue a challenge"})
			return
		}
		writeJSON(w, http.StatusOK, ch)
	})

	mux.HandleFunc("POST /v1/unseal", func(w http.ResponseWriter, r *http.Request) {
		id, err := s.controlCaller(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		intent := Intent(r.URL.Query().Get("intent"))
		switch intent {
		case IntentOperator, IntentReseed, IntentHandOver:
		case "":
			// Absent intent is the conservative one: a caller that does
			// not claim to be a person is not treated as one.
			intent = IntentReseed
		default:
			s.fail(w, r, fmt.Errorf("%w: unknown intent %q", datasphere.ErrBundleInvalid, intent))
			return
		}
		// Refused before the body is read: a caller that may not make this
		// claim learns nothing about the envelope, the bundle or the vault.
		if !id.MayPush(intent) {
			s.log.Warn("unseal refused for role", "role", id.Role, "intent", intent)
			s.fail(w, r, fmt.Errorf("%w: %s %q may not push with intent %q", ErrNotAuthorized, id.Role, id.Name, intent))
			return
		}
		var belowPin bool
		switch pin := r.URL.Query().Get("pin"); pin {
		case "":
		case PinOverride:
			belowPin = true
		default:
			s.fail(w, r, fmt.Errorf("%w: unknown pin parameter %q", datasphere.ErrBundleInvalid, pin))
			return
		}
		// A person past a pin no keyring satisfies any more. Never a keeper,
		// and never a push that is not an unseal: the pin is the keeper's
		// guard and the hand-over's, and the way past it is a person's act.
		// The role check is defence in depth — MayPush above already refuses
		// a keeper that claims operator-unseal, and mutation testing confirms
		// it is not load-bearing for refusal today. It stays so that this
		// line does not depend on that one.
		if belowPin && (id.Role != RoleOperator || intent != IntentOperator) {
			s.log.Warn("unseal below the key pin refused", "role", id.Role, "intent", intent)
			s.fail(w, r, fmt.Errorf("%w: only the operator unsealing may push below the key pin", ErrNotAuthorized))
			return
		}

		// The envelope is the only way in. The boundary is Open below,
		// which refuses anything that is not a well-formed envelope
		// answering a live challenge; this check exists so that posting a
		// bare bundle is refused as the mistake it is rather than as an
		// opaque cryptographic failure.
		if ct := r.Header.Get("Content-Type"); ct != ContentTypeSealed {
			s.fail(w, r, fmt.Errorf("%w: unseal requires %s", datasphere.ErrBundleInvalid, ContentTypeSealed))
			return
		}
		sealed, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.max))
		if err != nil {
			s.fail(w, r, fmt.Errorf("%w: unreadable body", datasphere.ErrBundleInvalid))
			return
		}
		payload, err := s.challenger.Open(sealed, s.cfg.Instance)
		clear(sealed)
		if err != nil {
			s.log.Warn("unseal envelope refused", "intent", intent)
			s.fail(w, r, err)
			return
		}
		// A keeper pushes the bundle its leaf was issued for, byte for byte,
		// or nothing.
		if err := id.bindsBundle(payload); err != nil {
			clear(payload)
			// The role, never the device name: this line reaches the
			// provider's side, and a keeper's name is the operator's fact
			// to hold. Every other refusal here logs the role alone.
			s.log.Warn("keeper bundle refused", "role", id.Role, "error", err)
			s.fail(w, r, err)
			return
		}
		bundle, err := datasphere.ParseBundle(payload)
		clear(payload)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		defer bundle.Zero()

		unseal := func() error { return s.cfg.Vault.Unseal(bundle, intent) }
		if belowPin {
			unseal = func() error { return s.cfg.Vault.UnsealBelowPin(bundle) }
		}
		if err := unseal(); err != nil {
			// Logged without the bundle: a refusal names phases and
			// generations, never material.
			s.log.Warn("unseal refused", "intent", intent, "generation", bundle.Generation(), "error", err)
			s.fail(w, r, err)
			return
		}
		st := s.cfg.Vault.State()
		if belowPin {
			s.log.Warn("unsealed below the key pin", "generation", st.Generation, "scopes", len(st.Scopes),
				"serving_below", st.Pin.ServingBelow)
		}
		s.log.Info("unsealed", "intent", intent, "generation", st.Generation, "scopes", len(st.Scopes))
		writeJSON(w, http.StatusOK, s.controlStateBody(st))
	})

	// The operator raising a running replica's key pin. The environment is
	// read once, at start; without this a replica that was sealed when a
	// rotation moved the pin would keep the old one until it next restarted,
	// and that is exactly the window a lost keeper's old bundle needs.
	mux.HandleFunc("POST "+PinPath, func(w http.ResponseWriter, r *http.Request) {
		if err := s.mayChangeSeal(r); err != nil {
			s.fail(w, r, err)
			return
		}
		if ct := r.Header.Get("Content-Type"); ct != ContentTypePin {
			s.fail(w, r, fmt.Errorf("%w: a key pin is sent as %s", ErrPinInvalid, ContentTypePin))
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPinBytes))
		if err != nil {
			s.fail(w, r, fmt.Errorf("%w: unreadable body", ErrPinInvalid))
			return
		}
		pin, present, err := ParsePin(string(raw))
		if err != nil || !present {
			s.fail(w, r, fmt.Errorf("%w: %v", ErrPinInvalid, err))
			return
		}
		replace := r.URL.Query().Get("replace") == "true"
		st := s.cfg.Vault.RaisePin(pin, replace)
		s.log.Info("key pin raised", "replace", replace,
			"require", len(st.Pin.Require), "retired", len(st.Pin.Retired), "serving_below", st.Pin.ServingBelow)
		writeJSON(w, http.StatusOK, s.controlStateBody(st))
	})

	mux.HandleFunc("POST /v1/seal", func(w http.ResponseWriter, r *http.Request) {
		if err := s.mayChangeSeal(r); err != nil {
			s.fail(w, r, err)
			return
		}
		hold := r.URL.Query().Get("hold") == "true"
		reason := r.URL.Query().Get("reason")
		st := s.cfg.Vault.Seal(hold, reason)
		s.log.Info("sealed", "hold", hold, "phase", st.Phase)
		writeJSON(w, http.StatusOK, s.controlStateBody(st))
	})

	mux.HandleFunc("POST /v1/release-hold", func(w http.ResponseWriter, r *http.Request) {
		if err := s.mayChangeSeal(r); err != nil {
			s.fail(w, r, err)
			return
		}
		st := s.cfg.Vault.ReleaseHold()
		s.log.Info("hold released", "phase", st.Phase)
		writeJSON(w, http.StatusOK, s.controlStateBody(st))
	})

	return mux
}

// DataHandler serves the four frozen StorageAPI operations: to applications,
// and to AllThing, which speaks the same wire.
func (s *Server) DataHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/object", s.read)
	mux.HandleFunc("PUT /v1/object", s.write)
	mux.HandleFunc("DELETE /v1/object", s.delete)
	mux.HandleFunc("GET /v1/list", s.list)
	return mux
}

func (s *Server) read(w http.ResponseWriter, r *http.Request) {
	key, _, scope, store, err := s.resolve(r, HeaderKey)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer scope.Zero()
	data, err := store.Read(r.Context(), key)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) write(w http.ResponseWriter, r *http.Request) {
	key, id, scope, store, err := s.resolve(r, HeaderKey)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer scope.Zero()
	if err := refuseSecretMutation(id, scope, key); err != nil {
		// Refused before the body is read, so an application cannot spend the
		// instance's bandwidth on a write that was never going to happen.
		s.fail(w, r, err)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.max))
	if err != nil {
		s.fail(w, r, fmt.Errorf("%w: body exceeds %d bytes", datasphere.ErrTooLarge, s.max))
		return
	}
	if err := store.Write(r.Context(), key, body); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) delete(w http.ResponseWriter, r *http.Request) {
	key, id, scope, store, err := s.resolve(r, HeaderKey)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer scope.Zero()
	if err := refuseSecretMutation(id, scope, key); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := store.Delete(r.Context(), key); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	prefix, _, scope, store, err := s.resolve(r, HeaderPrefix)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer scope.Zero()
	keys, err := store.List(r.Context(), prefix)
	if err != nil {
		// A sealed or failing List must never answer with an empty set and
		// success: an application that read "no objects" from a seal could
		// conclude its data is gone.
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

// controlCaller identifies who is asking on the control surface, and refuses
// any role with no business there. The listener should already have refused
// them; this does not rely on it.
func (s *Server) controlCaller(r *http.Request) (Identity, error) {
	id, err := identityFrom(r, s.cfg.Instance)
	if err != nil {
		return Identity{}, err
	}
	if id.Role != RoleOperator && id.Role != RoleKeeper {
		return Identity{}, fmt.Errorf("%w: %s %q has no business on the control surface", ErrNotAuthorized, id.Role, id.Name)
	}
	return id, nil
}

// mayChangeSeal admits only a caller that may seal, hold or release a hold.
func (s *Server) mayChangeSeal(r *http.Request) error {
	id, err := s.controlCaller(r)
	if err != nil {
		return err
	}
	if !id.MaySeal() {
		s.log.Warn("seal change refused for role", "role", id.Role, "path", r.URL.Path)
		return fmt.Errorf("%w: %s %q may not change the seal state", ErrNotAuthorized, id.Role, id.Name)
	}
	return nil
}

// resolve decodes the requested logical key and returns a Store over the scope
// that owns it.
func (s *Server) resolve(r *http.Request, header string) (string, Identity, datasphere.Scope, *datasphere.Store, error) {
	none := datasphere.Scope{}
	// Identity first, before the key is even decoded. A caller the listener
	// could not identify learns nothing — not whether the key parsed, not
	// whether the keyholder is sealed.
	id, err := identityFrom(r, s.cfg.Instance)
	if err != nil {
		return "", Identity{}, none, nil, err
	}

	raw := r.Header.Get(header)
	if raw == "" && header == HeaderKey {
		return "", id, none, nil, fmt.Errorf("%w: missing %s header", datasphere.ErrInvalidKey, header)
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return "", id, none, nil, fmt.Errorf("%w: %s is not base64", datasphere.ErrInvalidKey, header)
	}
	key := string(decoded)

	// The scope header is a cross-check, not an authorization input (ADR
	// 0018 decision 1). It is still required: the SDK has always sent it, and
	// a caller whose idea of the scope disagrees with the keyholder's is
	// addressing something other than what it thinks.
	declared := r.Header.Get(HeaderScope)
	if declared == "" {
		return "", id, none, nil, fmt.Errorf("%w: missing %s header", ErrOutOfScope, HeaderScope)
	}

	// The vault hands back this request's own copy of the scope's keys; see
	// Vault.Scope. Every refusal below wipes it before returning, and on
	// success the handler that asked for it wipes it once the request ends.
	scope, err := s.cfg.Vault.Scope(key)
	if err != nil {
		return "", id, none, nil, err
	}
	// What the caller may reach follows from the role its leaf names.
	if !id.MayReach(scope.Name) {
		scope.Zero()
		return "", id, none, nil, fmt.Errorf("%w: %s %q may not reach scope %q", ErrNotAuthorized, id.Role, id.Name, scope.Name)
	}
	if scope.Name != declared {
		scope.Zero()
		return "", id, none, nil, fmt.Errorf("%w: key belongs to scope %q, request declared %q", ErrOutOfScope, scope.Name, declared)
	}
	store, err := s.cfg.Stores(scope)
	if err != nil {
		scope.Zero()
		return "", id, none, nil, err
	}
	return key, id, scope, store, nil
}

// refuseSecretMutation keeps what runs in the instance, an application or
// AllThing, from creating or destroying secrets.
//
// It was written when the data path could not tell one application from
// another (ADR 0017 decision 3), and it was the one rule that path could
// enforce honestly: not WHOSE secret, but that no application writes one.
// Identity on the path (ADR 0018 decision 1) adds the whose — decision 5
// gave each application its own scope, so resolve refuses a neighbour's
// subtree outright — and this rule stays, narrowed to the callers it was always
// about.
//
// Listing the secrets ROOT is still not refused: the parent prefix is
// listable, so refusing it would imply an enumeration boundary that does not
// exist. Listing INSIDE another application's subtree is refused by resolve,
// because that boundary now does.
func refuseSecretMutation(id Identity, scope datasphere.Scope, key string) error {
	if !datasphere.IsSecretsKey(scope.Prefix, key) {
		return nil
	}
	// Since ADR 0018 decision 1 the path CAN tell who is asking, so the
	// refusal narrows to exactly the callers it was aimed at: the operator and
	// a thin device provision secrets through the keyholder as they would from
	// the laptop, and nobody else does. AllThing is refused in its own scope
	// too: a secret there is one the operator gave it, and whoever takes the
	// gateway over must not be able to replace it. The two are named rather
	// than the refused, so a role added later is refused until somebody
	// decides otherwise.
	if id.Role == RoleOperator || id.Role == RoleDevice {
		return nil
	}
	return fmt.Errorf("%w: %s/ is provisioned by the operator; this caller may read a secret and may not write or delete one",
		ErrSecretsReadOnly, datasphere.SecretsSegment)
}

// ErrSecretsReadOnly reports a write or delete under a scope's secrets
// subtree. It reaches an application as the frozen "permission" code, which is
// what it is: this caller may not touch that key.
var ErrSecretsReadOnly = errors.New("keyholder: the secrets subtree is read-only on the application data path")

// fail writes the wire error. The message never quotes the logical key: it is
// a name the cloud must not learn, and an error body is the easiest place for
// one to escape into a log.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	status, code := classify(err)
	if status == http.StatusInternalServerError {
		// An unrecognized error is a bug in the mapping, not a condition
		// to describe to a caller. Log it here and say nothing outward.
		s.log.Error("unclassified keyholder error", "path", r.URL.Path, "error", err)
		writeJSONWithCode(w, status, code, errorResponse{Code: code, Message: "internal error"})
		return
	}
	writeJSONWithCode(w, status, code, errorResponse{Code: code, Message: safeMessage(err)})
}

// safeMessage renders an error for a caller. Sentinel text is written in this
// package and in datasphere and never contains caller data; anything else is
// reduced to its sentinel so a wrapped message cannot carry a logical key out.
func safeMessage(err error) string {
	for _, known := range []error{
		ErrSealed, ErrOperatorHold, ErrGenerationTooOld, ErrInstanceMismatch, ErrOutOfScope,
		ErrNotServing, ErrAlreadyServing, ErrWouldDrop,
		ErrBelowPin, ErrPinUnreadable, ErrPinInvalid, ErrKeeperBundle,
		ErrSecretsReadOnly, ErrNotAuthorized, ErrNoIdentity,
		datasphere.ErrObjectNotFound, datasphere.ErrIntegrity, datasphere.ErrUnknownKey, datasphere.ErrForeignObject,
		datasphere.ErrInvalidKey, datasphere.ErrTooLarge, datasphere.ErrBundleInvalid,
		datasphere.ErrKeyringInvalid,
	} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return "request refused"
}

type stateResponse struct {
	Instance   string    `json:"instance"`
	Phase      string    `json:"phase"`
	Since      time.Time `json:"since"`
	Generation uint64    `json:"generation"`
	HoldReason string    `json:"hold_reason,omitempty"`
	Scopes     []string  `json:"scopes,omitempty"`

	// Boot is set on the control surface only. See controlStateBody.
	Boot string `json:"boot,omitempty"`
	// Keys is set on the control surface only: scope name to the hex IDs of
	// every KEK it holds, the active one first. See State.Keys.
	Keys map[string][]string `json:"keys,omitempty"`
	// Pin is set on the control surface only: the key pin this replica
	// enforces. Nil from an image that predates the pin.
	Pin *PinReport `json:"pin,omitempty"`
	// Node is set on the control surface only: the node this replica runs
	// on. Empty when the manifest predates it, which a reader must take as
	// "placement unknown", never as a node of its own.
	Node string `json:"node,omitempty"`
}

// stateBody is what the UNAUTHENTICATED status endpoint answers.
//
// It deliberately omits the process's boot label. That endpoint has to be
// reachable while sealed — the kubelet probes it, and the SDK asks it to tell a
// seal from an outage — so anything on it is readable by whatever can route to
// the port, and how many times this instance has restarted is not something to
// publish there.
func stateBody(instance string, st State) stateResponse {
	return stateResponse{
		Instance:   instance,
		Phase:      string(st.Phase),
		Since:      st.Since,
		Generation: st.Generation,
		HoldReason: st.HoldReason,
		Scopes:     st.Scopes,
	}
}

// controlStateBody is what the mutually-authenticated control surface answers:
// the same state, plus the boot label a keeper needs in order to record WHICH
// process it seeded (ADR 0008 finding 1), and the node this replica runs on.
//
// The node is topology, and topology stays off the unauthenticated status
// port for the same reason the boot label does.
func (s *Server) controlStateBody(st State) stateResponse {
	body := stateBody(s.cfg.Instance, st)
	body.Node = s.cfg.Node
	body.Boot = st.Boot
	body.Keys = st.Keys
	if st.Pin.Status != "" {
		pin := st.Pin
		body.Pin = &pin
	}
	return body
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	writeJSONWithCode(w, status, "", body)
}

func writeJSONWithCode(w http.ResponseWriter, status int, code string, body any) {
	w.Header().Set("Content-Type", "application/json")
	if code != "" {
		// The code also rides a header so a caller can classify without
		// parsing a body it may have failed to read.
		w.Header().Set(HeaderCode, code)
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
