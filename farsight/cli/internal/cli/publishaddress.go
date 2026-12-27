package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
)

// The first half of 'farcast publish add': the public address, which a project
// Owner reserves in Cloud Shell and which costs money from then on (ADR 0026
// decision 7).

const (
	msgAddressHeader = "Reserve the public address of instance %q in project %s: paste the block below into Cloud Shell as a project Owner (sha256 %s). " +
		"The address costs " + addressCost + " while nothing uses it. The block prints one line at the end, and farcast needs that line back."
	msgAddressThen    = "Then: farcast publish add %s %s --app %s … --setup-only --address-line '<the line>'"
	msgAddressSaved   = "✓ saved the public address %s of instance %q on this machine\n"
	msgAddressPrompt  = "Paste the line the block printed"
	msgAddressRefused = "Refused: %v. Paste the line the block printed."
	msgAddressNotGivn = "no line was given. The address may be reserved now, and costs " + addressCost + ". " +
		"The same command shows the same block again, and the block prints the line again"
	msgAddressLineBad = "--address-line is refused: %w. Nothing was saved"
	msgAddressNoBlock = "this machine has not shown a block for instance %q's address, so it cannot tell whether the line is right. " +
		"Run the command with --setup-only and without --address-line first"
	msgAddressOpen = "instance %q has a public site already, and its address stays as it is. Leave out --setup-only and --address-line"
	// msgAddressSecond is an instance with another address that this machine
	// showed a block for: the name in use, and the other one.
	msgAddressSecond = "The instance's own record names the address %s, so that one is used. This machine showed a block for another one, %s. " +
		"If somebody pasted it, that address costs money and nothing uses it. 'farcast publish check %s' prints the block that gives it back."
)

// needsAddress reports whether this run has to have the address reserved, or
// its line pasted, before it can go on: the first site of an instance, without a
// line on this machine that no opening has used.
func (p preparedAdd) needsAddress(meta *config.InstanceMetadata) bool {
	if !p.decision.first {
		return false
	}
	name, _ := addressName(p.side.record, meta.Public)
	known, _ := meta.Public.Of(name)
	return !known.Line
}

// addressName is the name of the address that a first site uses, and "" when one
// has to be drawn. other is one that this machine showed a block for and that
// is not used.
func addressName(record *routes.Document, public *config.Public) (name, other string) {
	shown, any := public.LastShown()
	switch {
	case record.AddressName == "":
		return shown.Name, ""
	case any && shown.Name != record.AddressName:
		return record.AddressName, shown.Name
	}
	return record.AddressName, ""
}

// drawAddressName draws the name of a new address: one letter and 15 more
// characters of a-z0-9. It says nothing of FarCast and nothing of the instance,
// because the provider keeps it.
func drawAddressName(rnd io.Reader) (string, error) {
	const letters, all = "abcdefghijklmnopqrstuvwxyz", "abcdefghijklmnopqrstuvwxyz0123456789"
	out := make([]byte, 0, 16)
	one := make([]byte, 1)
	for len(out) < cap(out) {
		if _, err := io.ReadFull(rnd, one); err != nil {
			return "", fmt.Errorf("draw a name for the address: %w", err)
		}
		of := all
		if len(out) == 0 {
			of = letters
		}
		// A byte above the last whole round of the alphabet would make its first
		// letters more likely than the others.
		if n := int(one[0]); n < 256-256%len(of) {
			out = append(out, of[n%len(of)])
		}
	}
	return string(out), nil
}

// addressHalf is the first half. done says that the command ends here.
func (c *publishAddCommand) addressHalf(ctx context.Context, env *Env, meta *config.InstanceMetadata, p preparedAdd) (done bool, err error) {
	if !p.decision.first {
		return true, usagef(msgAddressOpen, meta.Name)
	}
	name, other := addressName(p.side.record, meta.Public)
	if other != "" {
		fprintf(env.Err, msgAddressSecond+"\n", name, other, meta.Name)
	}
	if c.addressGiven {
		if name == "" {
			return true, usagef(msgAddressNoBlock, meta.Name)
		}
		answer, err := c.addressAnswer(ctx, env)
		if err != nil {
			return true, err
		}
		line, err := setupblock.CheckAddressLine(strings.TrimSpace(answer), name)
		if err != nil {
			return true, addressRefused(fmt.Errorf(msgAddressLineBad, err), err)
		}
		return c.setupOnly, c.saveAddress(env, meta, line)
	}

	if name == "" {
		if name, err = drawAddressName(c.random); err != nil {
			return true, err
		}
	}
	if err := c.showAddress(env, meta, p, name); err != nil || c.setupOnly {
		return true, err
	}
	line, err := askAddress(ctx, env, name)
	if err != nil {
		return true, err
	}
	return false, c.saveAddress(env, meta, line)
}

// showAddress prints the block, once this machine has noted that it does: from
// then on the address may be there, and somebody has to be able to find it.
func (c *publishAddCommand) showAddress(env *Env, meta *config.InstanceMetadata, p preparedAdd, name string) error {
	block, err := setupblock.ReserveAddress(
		setupblock.Instance{Project: meta.Project, WriterAccount: writerAccountOf(meta)},
		setupblock.PublicAddress{Name: name, Region: meta.Region})
	if err != nil {
		// setupblock's own words name its fields, which nobody outside knows.
		return fmt.Errorf("instance %q's record on this machine does not hold what the block needs: its project, its region and its writer's account", meta.Name)
	}
	now := c.deployer.now()
	if err := c.updatePublic(env, meta, func(public *config.Public) { public.Show(name, now) }); err != nil {
		return err
	}
	return env.Printer.Print(addressSetup{
		Instance: meta.Name, Project: meta.Project, Region: meta.Region, AddressName: name, Block: block.Text, SHA256: block.SHA256,
		again: c.setupOnly, hostname: p.request.hostname, app: p.request.at(),
	})
}

// writerAccountOf is the account that writes the instance, which the block gives
// the right to ask for a certificate account.
func writerAccountOf(meta *config.InstanceMetadata) string {
	if meta.Identity == nil {
		return ""
	}
	return meta.Identity.WriterAccount
}

// certificateRight is what the block gives the writer, for an instance that has
// lost it: once a site is open, no command shows the block again.
func certificateRight(meta *config.InstanceMetadata) string {
	return fmt.Sprintf("the account %s of the project the role %s", writerAccountOf(meta), setupblock.CertificateRole)
}

func (c *publishAddCommand) saveAddress(env *Env, meta *config.InstanceMetadata, line setupblock.AddressLine) error {
	if err := c.updatePublic(env, meta, func(public *config.Public) { public.TakeLine(line.Name, line.Address) }); err != nil {
		return err
	}
	if c.setupOnly {
		return env.Printer.Print(addressSetup{Instance: meta.Name, Project: meta.Project, Region: meta.Region, AddressName: line.Name, Address: line.Address})
	}
	fprintf(env.Err, msgAddressSaved, line.Address, meta.Name)
	return nil
}

// updatePublic changes what this machine keeps of the instance's public side,
// on disk and in meta. The record is read anew for it. So a release that began
// while the operator was in Cloud Shell is seen here.
func (c *publishAddCommand) updatePublic(env *Env, meta *config.InstanceMetadata, change func(*config.Public)) error {
	return updatePublic(env, meta, c.deployer.now(), change)
}

func updatePublic(env *Env, meta *config.InstanceMetadata, now time.Time, change func(*config.Public)) error {
	return updateRecord(env, meta, now, func(m *config.InstanceMetadata) {
		if m.Public == nil {
			m.Public = new(config.Public)
		}
		change(m.Public)
	})
}

func updateRecord(env *Env, meta *config.InstanceMetadata, now time.Time, change func(*config.InstanceMetadata)) error {
	onDisk, err := env.ConfigDir.UpdateInstanceMetadata(meta.Name, func(m *config.InstanceMetadata) error {
		if err := recordNamed(m, meta.Name); err != nil {
			return err
		}
		if err := releasingRefused(meta.Name, m); err != nil {
			return err
		}
		change(m)
		m.UpdatedAt = now.UTC()
		return nil
	})
	if err != nil {
		return fmt.Errorf("save what this machine knows of the instance's public side: %w", err)
	}
	*meta = *onDisk
	return nil
}

// askAddress asks for the line until it is the right one.
func askAddress(ctx context.Context, env *Env, name string) (setupblock.AddressLine, error) {
	prompt := newPrompter(env.In, env.Err).until(ctx)
	for {
		answer, err := prompt.line(msgAddressPrompt)
		if err != nil {
			if ctx.Err() != nil {
				return setupblock.AddressLine{}, fmt.Errorf("%w. %s", err, msgAddressNotGivn)
			}
			return setupblock.AddressLine{}, errors.New(msgAddressNotGivn)
		}
		line, err := setupblock.CheckAddressLine(strings.TrimSpace(answer), name)
		if err == nil {
			return line, nil
		}
		fprintf(env.Err, msgAddressRefused+"\n", err)
	}
}

// addressAnswer is --address-line's value, or what stdin holds for "-".
func (c *publishAddCommand) addressAnswer(ctx context.Context, env *Env) (string, error) {
	if c.address != stdinAnswer {
		return c.address, nil
	}
	read, err := unlessStopped(ctx, func() ([]byte, error) { return io.ReadAll(io.LimitReader(env.In, maxStdinAnswer+1)) })
	switch {
	case ctx.Err() != nil:
		return "", fmt.Errorf("the line was not taken, because the run was stopped while it read stdin: %w", ctx.Err())
	case err != nil:
		return "", errors.New("the line could not be read from stdin. Nothing was saved")
	case len(read) > maxStdinAnswer:
		return "", errors.New("stdin holds more than one line could be. Nothing was saved")
	}
	return string(read), nil
}

// addressRefused gives the refusal of a line its kind and its parts, as install
// does with its own line.
func addressRefused(err, cause error) error {
	var line *setupblock.LineError
	if !errors.As(cause, &line) {
		return err
	}
	return &lineRefusedError{err: err, refusal: output.LineRefusal{Line: setupblock.LineAddress, Field: line.Field, Reason: line.Reason}}
}

// addressSetup is what the first half prints: the block, or the address once its
// line was taken.
type addressSetup struct {
	Instance    string `json:"instance"`
	Project     string `json:"project"`
	Region      string `json:"region"`
	AddressName string `json:"address_name"`
	Address     string `json:"address,omitempty"`
	Block       string `json:"block,omitempty"`
	SHA256      string `json:"sha256,omitempty"`

	again         bool // a run that ends here says how to go on
	hostname, app string
}

// Human writes it all at once and gives that write's error, because a block that
// did not reach the screen was not shown. The block begins at column 0: an
// indent would break the documents inside it.
func (s addressSetup) Human(w io.Writer) error {
	b := &strings.Builder{}
	if s.Block == "" {
		fprintf(b, msgAddressSaved, s.Address, s.Instance)
	} else {
		fprintf(b, msgAddressHeader+"\n\n", s.Instance, s.Project, s.SHA256)
		b.WriteString(s.Block)
		if s.again {
			fprintf(b, "\n"+msgAddressThen+"\n", s.Instance, "https://"+s.hostname, s.app)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
