package cli

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.11, builder A (E3, M3b.10's D9): storage cp's upload and
// secret set, under --yes, on newDataEnv's "prod" whose bucket is recorded
// and not yet created, so the writer's session creates it, say on stderr
// that the instance's verified reader is not yet granted the bucket
// (msgReaderBucketGrantDue), naming 'reader grant' and no email; they say
// nothing with a reader that is granted it, one not yet verified, or no
// reader, and nothing where the session created no bucket.
func TestM3b11UploadAndSecretSetNoteTheReadersBucketGrant(t *testing.T) {
	note := fmt.Sprintf(msgReaderBucketGrantDue, "prod", dataBucket, "run 'farcast reader grant prod'") + "\n"
	for _, cmd := range []struct {
		name    string
		prepare func(t *testing.T, env *Env)
		run     func(t *testing.T, env *Env) error
	}{
		{"storage cp's upload", nil, func(t *testing.T, env *Env) error {
			return withFlags(t, &storageCpCommand{}, "--yes").Run(t.Context(), env, []string{m3b10cLocal(t, "q3.csv", []byte("q3")), "prod:app/q3.csv"})
		}},
		{"secret set", func(t *testing.T, env *Env) { mintAppScopes(t, env, "apps", "api") }, func(t *testing.T, env *Env) error {
			controllingTerminalFor(t, nil, errNoControllingTerminal)
			env.In = strings.NewReader("")
			return withFlags(t, &secretSetCommand{}, "--yes", "--from-file", m3b10cLocal(t, "value", []byte("s3cret"))).
				Run(t.Context(), env, []string{"prod", "apps/api", "TOKEN"})
		}},
	} {
		for _, row := range []struct {
			name    string
			edit    func(t *testing.T, dir config.Dir)
			created bool
			says    bool
		}{
			{"a verified reader not granted the bucket", func(t *testing.T, dir config.Dir) { grantReaderOn(t, dir, "prod") }, true, true},
			{"a reader granted the bucket", nil, true, false},
			{"a reader not verified", func(t *testing.T, dir config.Dir) {
				m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Reader.GrantedAt, m.Reader.Bucket = time.Time{}, "" })
			}, true, false},
			{"no reader", func(t *testing.T, dir config.Dir) {
				m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
					m.Identity.SetRoute(config.RoleReader, config.RouteNone)
					m.Reader = nil
				})
			}, true, false},
			{"a bucket created before", func(t *testing.T, dir config.Dir) { grantReaderOn(t, dir, "prod") }, false, false},
		} {
			t.Run(cmd.name+"; "+row.name, func(t *testing.T) {
				env, _, errb, dir, _ := newDataEnv(t, output.ModeJSON)
				fixtureKeyringHere(t, dir, "prod")
				if cmd.prepare != nil {
					cmd.prepare(t, env)
				}
				if row.created {
					m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
				}
				if row.edit != nil {
					row.edit(t, dir)
				}
				if err := cmd.run(t, env); err != nil {
					t.Fatalf("%s: %s", cmd.name, m3b9dSaid(err))
				}
				said := errb.String()
				if strings.Contains(said, note) != row.says {
					t.Errorf("%s said %q; want the reader's bucket notice %t", cmd.name, printable(said), row.says)
				}
				if strings.Contains(said, "@") {
					t.Errorf("%s named an email: %q", cmd.name, printable(said))
				}
			})
		}
	}
}

// ADR 0024 M3b.11, item 2: readerMayRead decides from the record and stats
// alone: a record whose reader route is none is readerNone, a reader
// recorded there included; a reader on a route openRole refuses (the
// public-key route) is that refusal's text, no usable reader, with no
// error; a verified reader whose record does not show it granted the
// record's bucket is stateGrantedNotOn and the bucket; and a verified one
// granted it, or a record that names no bucket, is "".
func TestM3b11ReaderMayReadDecidesFromTheRecord(t *testing.T) {
	for _, row := range []struct {
		name string
		edit func(m *config.InstanceMetadata)
		want string
	}{
		{"a granted reader on a record whose reader route is none", func(m *config.InstanceMetadata) {
			m.Identity.SetRoute(config.RoleReader, config.RouteNone)
		}, readerNone},
		{"a reader on the public-key route", func(m *config.InstanceMetadata) {
			m.Identity.SetRoute(config.RoleReader, config.RoutePublicKey)
		}, fmt.Sprintf(msgReaderPublicKey, "prod")},
		{"a verified reader not granted the bucket", func(m *config.InstanceMetadata) { m.Reader.Bucket = "" }, stateGrantedNotOn + "gs://" + dataBucket},
		{"a verified reader granted another bucket", func(m *config.InstanceMetadata) { m.Reader.Bucket = "farcast-prod-ffffffff" },
			stateGrantedNotOn + "gs://" + dataBucket},
		{"a verified reader granted the bucket", nil, ""},
		{"a record that names no bucket", func(m *config.InstanceMetadata) { m.Storage.Bucket, m.Reader.Bucket = "", "" }, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			_, _, _, dir, _ := newDataEnv(t, output.ModeHuman)
			if row.edit != nil {
				m3b10cRecordEdit(t, dir, "prod", row.edit)
			}
			meta, err := dir.LoadInstanceMetadata("prod")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			got, err := readerMayRead(dir, meta, resourceBucket)
			if err != nil || got != row.want {
				t.Errorf("readerMayRead = %q, %s; want %q", got, m3b9dSaid(err), row.want)
			}
			if errors.Is(err, errCredentialMissing) {
				t.Error("readerMayRead returned a refusal as an error; want it as the state")
			}
		})
	}
}
