package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// ADR 0024 M3b.8, fix round 4 (fixer T1): the refusals of the commands that
// deploy when no terminal can answer them. Kernel deploy's and storage
// deploy's on a record that names no registry name --yes alone (V1); and on
// a machine that holds no installer key the no-terminal refusals split by
// command on purpose: five keep their usage errors, which look for no key,
// and redeploy refuses in the missing key's words before the registry is
// read (K-R4-3 with V2).

// The endings of the no-terminal refusals, written out here rather than
// taken from the product's constants: --yes alone, as kernel deploy's and
// storage deploy's cost gates end on a record that names no registry (below
// the floor, kernel deploy's), and the plan's route, which consentSuffix adds
// on one that names it.
const (
	m3b8t1hYesAlone           = "; pass --yes to confirm"
	m3b8t1hBelowFloorYesAlone = "; pass --yes to deploy the kernel anyway"
	m3b8t1hPlanRoute          = ", or --plan and then --confirm <digest>"
)

// m3b8t1hDeploy is one no-terminal run of kernel deploy or storage deploy on
// its rig: the command, its seams logged on log (the plan's reader and the
// writer), the rig's config directory, and reached, which is how many times
// the run reached the provider, the registry, the builder, the cluster's
// writes, the storage mint or the bucket's IAM, with what it says.
type m3b8t1hDeploy struct {
	dir     config.Dir
	cmd     Command
	log     *m3b8bLog
	reached func() (int, string)
}

// m3b8t1hKernelDeploy is kernel deploy on a kernel rig whose cost limit is
// limit, its record naming a registry or, when registry is false, none.
func m3b8t1hKernelDeploy(t *testing.T, limit float64, registry bool) m3b8t1hDeploy {
	t.Helper()
	r := newKernelRig(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = limit })
	if !registry {
		m3b8t1gNoRegistry(t, r.dir, writeName)
	}
	log := &m3b8bLog{}
	return m3b8t1hDeploy{dir: r.dir, cmd: m3b8bKernel(t, r, log), log: log, reached: func() (int, string) {
		n := r.opened + len(r.fp.ensured) + len(r.fb.resolved) + len(r.fb.embedded) + len(r.fb.built) + len(r.fc.applied)
		return n, fmt.Sprintf("opened the provider %d times, ensured %d registries, looked up %d images, pushed %d, built %d and applied %d",
			r.opened, len(r.fp.ensured), len(r.fb.resolved), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied))
	}}
}

// m3b8t1hStorageDeploy is storage deploy on a storage rig whose cost limit
// is limit, its record naming a registry or, when registry is false, none.
func m3b8t1hStorageDeploy(t *testing.T, limit float64, registry bool) m3b8t1hDeploy {
	t.Helper()
	r := newStorageRig(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = limit })
	if !registry {
		m3b8t1gNoRegistry(t, r.dir, writeName)
	}
	log := &m3b8bLog{}
	return m3b8t1hDeploy{dir: r.dir, cmd: m3b8bStorage(t, r, log), log: log, reached: func() (int, string) {
		n := r.opened + r.minted + len(r.fp.ensured) + len(r.fb.resolved) + len(r.fb.embedded) + len(r.fb.built) + len(r.fc.applied) +
			r.bg.opened + r.bg.reads + r.bg.sets
		return n, fmt.Sprintf("opened the provider %d times, minted storage %d times, ensured %d registries, looked up %d images, pushed %d, built %d, applied %d, and opened the bucket's IAM %d times, reading it %d times and writing it %d",
			r.opened, r.minted, len(r.fp.ensured), len(r.fb.resolved), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied), r.bg.opened, r.bg.reads, r.bg.sets)
	}}
}

// ADR 0024 M3b.8 (fix round 4, V1, K-R4-1): with no terminal and no --yes,
// kernel deploy (its cost, and a limit below the floor) and storage deploy
// (the keyholder's cost) on a record that names no registry are refused, a
// usage error, exit 2, in their cost gate's words but for the plan's route:
// the refusal ends in --yes alone ("; pass --yes to confirm", and below the
// floor "; pass --yes to deploy the kernel anyway") and names no --plan and
// no --confirm. A plan of such a record is itself refused
// (msgNoRegistryRecorded), and only --yes, which ensures the registry
// first, can carry the deploy out, as connect's and redeploy's refusals say
// beside it (TestM3b8cWithNoRegistryTheRefusalNamesYesAlone). On a record
// that names a registry the same refusals are unchanged, byte for byte, and
// still end with the plan's route (consentSuffix). In human and JSON mode
// alike nothing is opened, sent or changed: no reader and no writer, no
// provider, no registry ensured or recorded, no image looked up, pushed or
// built, nothing applied or minted, the bucket's IAM untouched, and no file
// changed.
func TestM3b8eWithNoRegistryKernelAndStorageDeployNameYesAlone(t *testing.T) {
	setInteractive(t, false)
	for _, row := range []struct {
		name  string
		limit float64
		open  func(t *testing.T, limit float64, registry bool) m3b8t1hDeploy
		// unregistered and registered are the refusal on the run's record,
		// meta, naming no registry and naming one; yesAlone is how the
		// former ends.
		unregistered, registered func(meta *config.InstanceMetadata) string
		yesAlone                 string
	}{
		{"kernel deploy, its cost", 100, m3b8t1hKernelDeploy,
			func(*config.InstanceMetadata) string {
				return fmt.Sprintf(msgKernelCostYesUnregistered, amount(cents(kernelMonthlyUSD)))
			},
			func(*config.InstanceMetadata) string {
				return fmt.Sprintf(msgKernelCostYes, amount(cents(kernelMonthlyUSD)))
			}, m3b8t1hYesAlone},
		{"kernel deploy, a limit below the floor", 50, m3b8t1hKernelDeploy,
			func(meta *config.InstanceMetadata) string {
				return fmt.Sprintf(msgKernelBelowFloorYesUnregistered, "USD 50.00", "monthly", money("USD", cents(floorFull(meta).Total)))
			},
			func(meta *config.InstanceMetadata) string {
				return fmt.Sprintf(msgKernelBelowFloorYes, "USD 50.00", "monthly", money("USD", cents(floorFull(meta).Total)))
			}, m3b8t1hBelowFloorYesAlone},
		{"storage deploy, the keyholder's cost", 100, m3b8t1hStorageDeploy,
			func(*config.InstanceMetadata) string {
				return fmt.Sprintf(msgKeyholderCostYesUnregistered, amount(cents(keyholderMonthlyUSD)), keyholderReplicas)
			},
			func(*config.InstanceMetadata) string {
				return fmt.Sprintf(msgKeyholderCostYes, amount(cents(keyholderMonthlyUSD)), keyholderReplicas)
			}, m3b8t1hYesAlone},
	} {
		for _, registry := range []bool{false, true} {
			for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
				what := fmt.Sprintf("%s, a registry named %t, %s", row.name, registry, m3b8cModeName(mode))
				t.Run(what, func(t *testing.T) {
					d := row.open(t, row.limit, registry)
					meta := m3b8dMeta(t, d.dir)
					if (registryPrefix(meta) != "") != registry {
						t.Fatalf("guard: the record names the registry %q; want one named %t", registryPrefix(meta), registry)
					}
					before := treeFiles(t, string(d.dir))
					env, _, _ := testEnvBoth(d.dir, mode)
					err := d.cmd.Run(t.Context(), env, []string{writeName})
					var ue *usageError
					if !errors.As(err, &ue) || exitCodeOf(err) != 2 {
						t.Fatalf("%s with no terminal = %s (exit %d); want a usage error, exit 2", what, m3b8dSaid(d.dir, err), exitCodeOf(err))
					}
					if registry {
						if want := row.registered(meta); err.Error() != want || !strings.HasSuffix(err.Error(), row.yesAlone+m3b8t1hPlanRoute) {
							t.Errorf("%s with no terminal = %s; want %q, ending %q", what, m3b8dSaid(d.dir, err), want, row.yesAlone+m3b8t1hPlanRoute)
						}
					} else {
						if want := row.unregistered(meta); err.Error() != want || !strings.HasSuffix(err.Error(), row.yesAlone) ||
							strings.Contains(err.Error(), "--plan") || strings.Contains(err.Error(), "--confirm") {
							t.Errorf("%s with no terminal = %s; want %q, ending %q and naming no --plan or --confirm", what, m3b8dSaid(d.dir, err), want, row.yesAlone)
						}
					}
					if n, said := d.reached(); n != 0 || len(d.log.Events()) != 0 {
						t.Errorf("%s with no terminal %s, and reached %q of its reader and writer; want nothing", what, said, d.log.Events())
					}
					if after := m3b8dMeta(t, d.dir); registryPrefix(after) != registryPrefix(meta) {
						t.Errorf("%s with no terminal recorded the registry %q; want %q", what, registryPrefix(after), registryPrefix(meta))
					}
					sameFiles(t, what, before, treeFiles(t, string(d.dir)))
				})
			}
		}
	}
}

// m3b8t1hScript runs cmd on fx with no terminal (setInteractive), in mode,
// its stdin a "y" that no question may take: run.read reports whether
// anything read it.
func m3b8t1hScript(t *testing.T, fx m3b8dFixture, keys *m3b8dKeys, cmd Command, args []string, mode output.Mode) m3b8dRun {
	t.Helper()
	setInteractive(t, false)
	forgetRoleCredentials()
	env, out, errb := testEnvBoth(fx.dir, mode)
	var run m3b8dRun
	env.In = m3b8cAnswering("y\n", func() { run.read = true })
	run.err = cmd.Run(t.Context(), env, args)
	run.out, run.errb, run.end = out.String(), errb.String(), m3b8dSee(fx, keys, errb)
	return run
}

// m3b8t1hGoogleUntouched fails t unless the run whose fakes are f reached
// nothing of Google's or of the carrier: no registry ensured, no project or
// grant read, no image looked up, pushed or built, no bucket IAM opened,
// read or written, no storage minted, no Git token read and no carrier
// dialled. m3b8t2fNothingOpened checks the provider's opens and the rest.
func m3b8t1hGoogleUntouched(t *testing.T, what string, f *planFakes) {
	t.Helper()
	if f == nil {
		return
	}
	n := len(f.provider.ensured) + len(f.provider.grantCalls) + len(f.builder.resolved) + len(f.builder.embedded) + len(f.builder.built) +
		f.grants.opened + f.grants.reads + f.grants.sets + f.storages + f.tokens + f.dialled
	if n != 0 {
		t.Errorf("%s ensured %d registries, made %d grant reads, looked up %d images, pushed %d, built %d, opened the bucket's IAM %d times (%d reads, %d writes), minted storage %d times, read a Git token %d times and dialled the carrier %d times; want none",
			what, len(f.provider.ensured), len(f.provider.grantCalls), len(f.builder.resolved), len(f.builder.embedded), len(f.builder.built),
			f.grants.opened, f.grants.reads, f.grants.sets, f.storages, f.tokens, f.dialled)
	}
}

// m3b8t1hReadFile reports whether reads hold a file named base.
func m3b8t1hReadFile(reads []string, base string) bool {
	return slices.ContainsFunc(reads, func(p string) bool { return filepath.Base(p) == base })
}

// The fixture of fix round 5 of ADR 0024 M3b.8, fixer T1.

// m3b8t1iUnreadableCA puts writeName's cluster-ca.crt in dir at mode 000
// now, and returns readable, which puts its mode back (it runs at cleanup
// too, and may run twice), and the system's error a read of it then gives
// (the *fs.PathError's Err, which names no path). A test run as root, whom
// no mode stops, is skipped. Its failures name no path.
func m3b8t1iUnreadableCA(t *testing.T, dir config.Dir) (readable func(), sysErr error) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of any mode")
	}
	ca := filepath.Join(dir.InstancePath(writeName), "cluster-ca.crt")
	info, err := os.Stat(ca)
	if err != nil {
		t.Fatal("the fixture holds no cluster-ca.crt")
	}
	readable = func() { _ = os.Chmod(ca, info.Mode().Perm()) }
	t.Cleanup(readable)
	if err := os.Chmod(ca, 0); err != nil {
		t.Fatal("cluster-ca.crt's mode could not be changed")
	}
	_, err = os.ReadFile(ca)
	pe, ok := errors.AsType[*fs.PathError](err)
	if !ok {
		t.Fatal("guard: cluster-ca.crt at mode 000 was read, or failed without a path error")
	}
	return readable, pe.Err
}

// ADR 0024 M3b.8 (fix round 4, K-R4-3 with V2): on fallback 3 (the writer
// the installer's key, the reader an uploaded key, granted, and a registry
// recorded), on a machine whose credentials.yaml is missing, a run with no
// terminal and no answer splits by command, on purpose, in human and JSON
// mode alike.
//
//   - kernel deploy, storage deploy, build, run, and connect's first deploy
//     and resume keep their usage errors, exit 2, in their own no-terminal
//     words, which name --yes and the plan's route: each is refused from
//     the record alone and looks for no key (fix round 3, U3's decision), so
//     credentials.yaml is never read, the installer's key is never opened
//     as the writer (installerKeyRead), and neither cluster-ca.crt nor
//     reader.key is read.
//   - redeploy, with and without --fatline-image, is refused
//     credential_missing, exit 1, in the missing file's words
//     (msgInstallerKeyMissing), as reader grant and git-credential are with
//     no terminal (V2): writerReadyHere refuses before the registry is read,
//     so no "Warning:", "Continuing:" or "deploying FatLine alone" line comes
//     first, and credentials.yaml is never read, for Google or for the
//     writer.
//   - redeploy on a record that names no registry, with and without
//     --fatline-image, and with cluster-ca.crt readable or not (mode 000),
//     keeps its usage error, exit 2, in unansweredRedeploy's words
//     (msgRedeployYesUnregistered, --yes alone): fix round 4's V2 puts that
//     refusal, from the record alone, before writerReadyHere, so neither
//     credentials.yaml nor cluster-ca.crt is read (fix round 5, K-R5-2).
//
// Every row asks nothing and reads no stdin; sends nothing to the cluster
// fake, the federation or Google (no provider opened, no registry ensured,
// no image looked up, pushed or built, no grant or bucket IAM read); opens
// no reader, writer or keyholder; prints no break-glass line; and changes
// no file.
func TestM3b8eWithNoTerminalAndNoInstallerKeyTheRefusalsSplitByCommand(t *testing.T) {
	fakeDeployDefaults(t)
	missing := fmt.Sprintf(msgInstallerKeyMissing, writeName, writeName)
	// unregistered is unansweredRedeploy's refusal of a record that names no
	// registry, naming the image --fatline-image gives, if any.
	unregistered := func(named string) func(meta *config.InstanceMetadata) string {
		return func(meta *config.InstanceMetadata) string {
			if named == "" {
				return fmt.Sprintf(msgRedeployYesUnregistered, fmt.Sprintf(msgRedeployNoRegistry, writeName))
			}
			return fmt.Sprintf(msgRedeployYesUnregistered, describeRedeploy(writeName, deployedImage(meta), imageDecision{action: plan.ImageNamed, target: named}))
		}
	}
	for _, r := range []struct {
		name, shape string
		flags       []string
		// usage: the refusal is a usage error, exit 2, in want's words;
		// otherwise credential_missing, exit 1, in msgInstallerKeyMissing's.
		usage bool
		want  func(meta *config.InstanceMetadata) string
		// noRegistry clears the record's registry; caUnreadable puts
		// cluster-ca.crt at mode 000 for the run (fix round 5, K-R5-2).
		noRegistry, caUnreadable bool
	}{
		{name: "kernel deploy", shape: "the carried image", usage: true, want: func(*config.InstanceMetadata) string {
			return fmt.Sprintf(msgKernelCostYes, amount(cents(kernelMonthlyUSD)))
		}},
		{name: "storage deploy", shape: "the recorded bucket", usage: true, want: func(*config.InstanceMetadata) string {
			return fmt.Sprintf(msgKeyholderCostYes, amount(cents(keyholderMonthlyUSD)), keyholderReplicas)
		}},
		{name: "build", shape: "a named builder", usage: true, want: func(meta *config.InstanceMetadata) string {
			job := buildCost(meta).OneOff[0]
			return fmt.Sprintf(msgBuildCostYes, job.CPUMilli/1000, job.MemMiB)
		}},
		{name: "run", shape: "the images named", usage: true, want: func(*config.InstanceMetadata) string { return msgRunYes }},
		{name: "connect", shape: "first deploy", usage: true, want: func(meta *config.InstanceMetadata) string {
			cost := connectCost(meta)
			return fmt.Sprintf(msgConnectCostYes, amount(cost.Standing[0].MonthCents), amount(cost.Standing[1].MonthCents))
		}},
		{name: "connect", shape: "resume", usage: true, want: func(*config.InstanceMetadata) string { return msgConnectResumeYes }},
		{name: "redeploy", shape: "the carried images", want: func(*config.InstanceMetadata) string { return missing }},
		{name: "redeploy", shape: "the carried images", flags: []string{"--fatline-image", testNamedImage}, want: func(*config.InstanceMetadata) string { return missing }},
		{name: "redeploy", shape: "the carried images", usage: true, want: unregistered(""), noRegistry: true},
		{name: "redeploy", shape: "the carried images", flags: []string{"--fatline-image", testNamedImage}, usage: true, want: unregistered(testNamedImage), noRegistry: true},
		{name: "redeploy", shape: "the carried images", usage: true, want: unregistered(""), noRegistry: true, caUnreadable: true},
		{name: "redeploy", shape: "the carried images", flags: []string{"--fatline-image", testNamedImage}, usage: true, want: unregistered(testNamedImage),
			noRegistry: true, caUnreadable: true},
	} {
		for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
			what := fmt.Sprintf("%s (%s)", r.name, r.shape)
			if len(r.flags) != 0 {
				what += " --fatline-image"
			}
			if r.noRegistry {
				what += ", no registry recorded"
			}
			if r.caUnreadable {
				what += ", cluster-ca.crt unreadable"
			}
			what += ", " + m3b8cModeName(mode)
			t.Run(what, func(t *testing.T) {
				row := planCommandNamed(t, r.name, r.shape)
				fx := m3b8dInstance(t, row, m3b8dFallback)
				meta := m3b8dMeta(t, fx.dir)
				if route, _ := meta.Identity.RouteOf(config.RoleWriter); registryPrefix(meta) == "" || route != config.RouteGoogleMadeKey {
					t.Fatalf("guard: the fixture's record names the registry %q and the writer route %q; want a registry and fallback 3",
						registryPrefix(meta), route)
				}
				if r.noRegistry {
					m3b8t1gNoRegistry(t, fx.dir, writeName)
					if meta = m3b8dMeta(t, fx.dir); registryPrefix(meta) != "" {
						t.Fatalf("guard: the record still names the registry %q", registryPrefix(meta))
					}
				}
				m3b8t1gNoInstallerKey(t, fx.dir, writeName)
				keys := m3b8dCountKeys(t)
				reads := observeConfigReads(t)
				before := treeFiles(t, string(fx.dir))
				readable := func() {}
				if r.caUnreadable {
					readable, _ = m3b8t1iUnreadableCA(t, fx.dir)
				}
				run := m3b8t1hScript(t, fx, keys, m3b8dCommand(t, row, r.flags...), row.args, mode)
				readable()
				var ue *usageError
				want := r.want(meta)
				switch {
				case r.usage:
					if !errors.As(run.err, &ue) || exitCodeOf(run.err) != 2 || run.err.Error() != want {
						t.Errorf("%s with no terminal and no credentials.yaml = %s (exit %d); want its usage error, exit 2, %q",
							what, m3b8dSaid(fx.dir, run.err), exitCodeOf(run.err), want)
					}
				default:
					if run.err == nil || errors.As(run.err, &ue) || exitCodeOf(run.err) != 1 || run.err.Error() != want ||
						kindOf(classified(run.err)) != kindCredentialMissing {
						t.Errorf("%s with no terminal and no credentials.yaml = %s (exit %d); want %q, credential_missing, exit 1, not a usage error",
							what, m3b8dSaid(fx.dir, run.err), exitCodeOf(run.err), want)
					}
				}
				for _, line := range []string{"Warning:", "Continuing:", "deploying FatLine alone"} {
					if strings.Contains(run.errb, line) || strings.Contains(run.out, line) {
						t.Errorf("%s with no terminal printed a %q line before refusing", what, line)
					}
				}
				if run.read || run.end.asked {
					t.Errorf("%s with no terminal read its stdin (%t) or asked (%t)", what, run.read, run.end.asked)
				}
				read := reads()
				if len(keys.Kinds()) != 0 || readsCredentials(fx.dir, read) {
					t.Errorf("%s with no terminal opened the installer's key as the writer %d times, or read credentials.yaml", what, len(keys.Kinds()))
				}
				if m3b8t1hReadFile(read, "reader.key") {
					t.Errorf("%s with no terminal read reader.key", what)
				}
				if r.usage && m3b8t1hReadFile(read, "cluster-ca.crt") {
					t.Errorf("%s with no terminal read cluster-ca.crt before its usage error, which the record alone gives", what)
				}
				m3b8t2fNothingOpened(t, what, fx, row)
				m3b8t1hGoogleUntouched(t, what, row.fakes)
				sameFiles(t, what, before, treeFiles(t, string(fx.dir)))
			})
		}
	}
}

// m3b8t1iGrantBucketTerminalAlone is storage deploy --grant-bucket's refusal
// with no terminal and no answer on a record that names no registry, written
// out here rather than taken from the product's constants: the terminal
// alone, with neither the plan's route nor --yes.
const m3b8t1iGrantBucketTerminalAlone = "--grant-bucket needs a terminal to confirm"

// ADR 0024 M3b.8 (fix round 5, W3, K-R5-5): storage deploy --grant-bucket
// with no terminal and no answer reads the record, locally and to no other
// end, before it refuses, so that on a record that names no registry it
// names the terminal alone ("--grant-bucket needs a terminal to confirm"),
// with no --plan, --confirm or --yes: a plan of that record is refused
// (msgNoRegistryRecorded), and --yes never covers --grant-bucket. On a
// record that names a registry, on a name with no record, on a record whose
// identity farcast refuses (recordNamed), and on a name farcast refuses,
// which is never made a path, the refusal is msgGrantBucketTerminal, byte for
// byte, naming the plan's route. --grant-bucket --yes is msgGrantBucketYes
// as before, refused before anything is read, the record included. Each is
// a usage error, exit 2, in human and JSON mode alike; nothing but the named
// instance's record is read, and only where no --yes is given and the name
// is one farcast accepts; no reader, writer, provider, registry, bucket IAM,
// builder or pin is opened; nothing is printed, written or changed.
func TestM3b8eGrantBucketWithNoTerminalNamesTheTerminalAloneOnARecordWithNoRegistry(t *testing.T) {
	for _, row := range []struct {
		name     string
		instance string
		edit     func(t *testing.T, r *storageRig)
		flags    []string
		want     string
		// readsRecord: the run may read the named instance's record, and
		// nothing else; otherwise it reads nothing.
		readsRecord bool
	}{
		{name: "a registry recorded", instance: writeName, want: msgGrantBucketTerminal, readsRecord: true},
		{name: "no registry recorded", instance: writeName, edit: func(t *testing.T, r *storageRig) { m3b8t1gNoRegistry(t, r.dir, writeName) },
			want: m3b8t1iGrantBucketTerminalAlone, readsRecord: true},
		{name: "no record", instance: "nowhere", want: msgGrantBucketTerminal, readsRecord: true},
		{name: "a record whose identity is refused, no registry recorded", instance: writeName, edit: func(t *testing.T, r *storageRig) {
			if _, err := r.dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
				m.Registry, m.Identity = nil, nil
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}, want: msgGrantBucketTerminal, readsRecord: true},
		{name: "a name farcast refuses", instance: "Not_An_Instance", want: msgGrantBucketTerminal},
		{name: "--yes, no registry recorded", instance: writeName, edit: func(t *testing.T, r *storageRig) { m3b8t1gNoRegistry(t, r.dir, writeName) },
			flags: []string{"--yes"}, want: fmt.Sprintf(msgGrantBucketYes, writeName, writeName)},
	} {
		for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
			what := fmt.Sprintf("--grant-bucket %v with no terminal, %s, %s", row.flags, row.name, m3b8cModeName(mode))
			t.Run(what, func(t *testing.T) {
				setInteractive(t, false)
				r := newStorageRig(t, nil)
				if row.edit != nil {
					row.edit(t, r)
				}
				before := treeFiles(t, string(r.dir))
				reads := observeConfigReads(t)
				log := &m3b8bLog{}
				env, out, errb := testEnvBoth(r.dir, mode)
				err := m3b8bStorage(t, r, log, append([]string{"--grant-bucket"}, row.flags...)...).Run(t.Context(), env, []string{row.instance})
				var ue *usageError
				if !errors.As(err, &ue) || exitCodeOf(err) != 2 || err.Error() != row.want {
					t.Errorf("%s = %s (exit %d); want %q, a usage error, exit 2", what, m3b8dSaid(r.dir, err), exitCodeOf(err), row.want)
				}
				if row.want == m3b8t1iGrantBucketTerminalAlone && err != nil &&
					(strings.Contains(err.Error(), "--plan") || strings.Contains(err.Error(), "--confirm") || strings.Contains(err.Error(), "--yes")) {
					t.Errorf("%s names another route than the terminal: %s", what, m3b8dSaid(r.dir, err))
				}
				record := filepath.Join(r.dir.InstancePath(row.instance), "metadata.yaml")
				for _, p := range reads() {
					switch {
					case !row.readsRecord:
						t.Errorf("%s read %s before refusing; want nothing read", what, filepath.Base(p))
					case p != record:
						t.Errorf("%s read %s before refusing; want the named instance's record alone", what, filepath.Base(p))
					}
				}
				if opened, greads, _ := r.bg.counts(); opened+greads+r.writers+r.opened+len(r.ps.openedBy())+len(log.Events()) != 0 {
					t.Errorf("%s opened the bucket's IAM %d times (%d reads), the writer %d times, the provider %d times and the pin as %q, and reached %q; want nothing",
						what, opened, greads, r.writers, r.opened, r.ps.openedBy(), log.Events())
				}
				if out.Len()+errb.Len() != 0 {
					t.Errorf("%s printed %d bytes to stdout and %d to stderr; want nothing", what, out.Len(), errb.Len())
				}
				r.wroteNothing(t)
				sameFiles(t, what, before, treeFiles(t, string(r.dir)))
			})
		}
	}
}
