package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// planNow is the clock the rendering tests print plans at.
var planNow = time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)

// sampleBound is a plan with header values of its own, holding facts.
func sampleBound(facts ...plan.Fact) plan.Bound {
	return plan.Bound{
		Protocol: plan.Protocol, FarCast: plan.Stamp{Version: "h-version", Commit: "h-commit"},
		Command: "h-command", Instance: "h-instance",
		Target: plan.Target{Provider: "h-provider", Project: "h-project", Region: "h-region", Cluster: "h-cluster",
			Endpoint: "h-endpoint", CreatedAt: "h-created", SystemNamespaceUID: "h-uid"},
		ClusterIdentity: "reader", Facts: facts,
	}
}

// renderPlan is b's human rendering, as --plan prints it, through the
// document (so b must encode).
func renderPlan(t *testing.T, b plan.Bound) string {
	t.Helper()
	r, err := newPlanResult(&Env{}, b, planNow)
	if err != nil {
		t.Fatal(err)
	}
	var w bytes.Buffer
	if err := r.Human(&w); err != nil {
		t.Fatal(err)
	}
	return w.String()
}

// renderRow is one sample for TestEveryBoundFactIsRendered: a plan whose
// typ value carries a distinct printable sentinel per field, and the text
// each of typ's JSON paths must show.
type renderRow struct {
	name   string
	typ    reflect.Type
	bound  plan.Bound
	want   map[string][]string
	exempt []string
}

func factRow(name string, f plan.Fact, want map[string][]string, context ...plan.Fact) renderRow {
	return renderRow{name: name, typ: reflect.TypeOf(f), bound: sampleBound(append(context, f)...), want: want}
}

// The facts' samples. Each string is a sentinel, each number distinct, each
// amount of cents one %.0f would round; each boolean appears as true in one
// row and false in another.
func renderRows() []renderRow {
	i32 := func(v int32) *int32 { return &v }
	i64 := func(v int64) *int64 { return &v }
	api1, web1, api2 := placeholderKeyID("api", 1).String(), placeholderKeyID("web", 1).String(), placeholderKeyID("api", 2).String()

	bound := sampleBound()
	bound.Stage = "h-stage"
	bound.Options = []plan.Option{{Flag: "h-flag-a", Value: "h-value-a"}, {Flag: "h-flag-b", Value: ""}}
	bound.Blocked = []plan.Block{{Kind: "h-kind", Message: "h-block-message"}}
	unread := sampleBound()
	unread.ClusterIdentity, unread.Target.SystemNamespaceUID = "none", ""
	absent := sampleBound()
	absent.Target.SystemNamespaceUID = ""
	nameOnly := sampleBound()
	nameOnly.Target, nameOnly.ClusterIdentity = plan.Target{}, "none"

	return []renderRow{
		{name: "bound", typ: reflect.TypeOf(plan.Bound{}), bound: bound, exempt: []string{"facts[]"}, want: map[string][]string{
			"protocol":                    {"plan protocol " + plan.Protocol},
			"farcast.version":             {"farcast h-version (commit"},
			"farcast.commit":              {"(commit h-commit)"},
			"command":                     {"farcast h-command h-instance, stage"},
			"instance":                    {"instance h-instance: provider"},
			"target.provider":             {"provider h-provider, project"},
			"target.project":              {"project h-project, region"},
			"target.region":               {"region h-region, cluster"},
			"target.cluster":              {"cluster h-cluster, endpoint"},
			"target.endpoint":             {"endpoint h-endpoint (recorded"},
			"target.created_at":           {"(recorded h-created); farcast-system"},
			"target.system_namespace_uid": {"; farcast-system h-uid\n"},
			"stage":                       {", stage h-stage, reading"},
			"options[].flag":              {"options: --h-flag-a=h-value-a, --h-flag-b (not given)\n"},
			"options[].value":             {"--h-flag-a=h-value-a,"},
			"cluster_identity":            {"reading the cluster as reader\n"},
			"blocked[].kind":              {"blocked (h-kind): ", "blocked: --confirm would refuse this plan (h-kind)\n"},
			"blocked[].message":           {"): h-block-message\n"},
		}},
		{name: "bound, reading no cluster", typ: reflect.TypeOf(plan.Bound{}), bound: unread, want: map[string][]string{
			"stage":                       {", stage -, reading"},
			"options[].flag":              {"options: none\n"},
			"target.system_namespace_uid": {"; farcast-system not read\n"},
			"cluster_identity":            {"reading the cluster as none\n"},
			"blocked[].kind":              {"To do exactly this: run the same command with --confirm sha256:"},
		}},
		{name: "bound, before farcast-system exists", typ: reflect.TypeOf(plan.Bound{}), bound: absent, want: map[string][]string{
			"target.system_namespace_uid": {"; farcast-system absent\n"},
		}},
		// An abandon's plan of an entry whose pending.yaml is gone knows the
		// name alone, and an install's has no endpoint yet.
		{name: "bound, a target of a name alone", typ: reflect.TypeOf(plan.Bound{}), bound: nameOnly, want: map[string][]string{
			"instance":          {"instance h-instance: provider -, project -, region -, cluster -, endpoint - (recorded -); farcast-system not read\n"},
			"target.endpoint":   {", endpoint - (recorded"},
			"target.created_at": {"(recorded -); farcast-system"},
		}},

		factRow("cost", plan.CostFact{Type: plan.TypeCost, Currency: "f-cur", Period: "f-period", LimitCents: 1234501,
			Standing:           []plan.StandingCost{{Name: "f-line", What: "f-standing", Replicas: 7, CPUMilli: 251, MemMiB: 513, MonthCents: 2001, MaxMonthCents: i64(3009)}},
			OneOff:             []plan.OneOffCost{{What: "f-oneoff", Jobs: 3, CPUMilli: 1501, MemMiB: 2049, DeadlineS: 901}},
			StandingMonthCents: 6103, StandingMaxMonthCents: i64(7204), FloorMonthCents: 4507, BelowFloor: true, Pricing: plan.Pricing{Region: "f-region", AsOf: "f-asof"}},
			map[string][]string{
				"type":                       {"cost, against the cost limit"},
				"currency":                   {"f-cur 12345.01"},
				"period":                     {"/f-period:\n"},
				"limit_cents":                {"the cost limit f-cur 12345.01/f-period"},
				"standing[].name":            {"  standing (f-line): "},
				"standing[].what":            {"): f-standing, "},
				"standing[].replicas":        {", 7 replica(s) at"},
				"standing[].cpu_milli":       {" at 251m CPU"},
				"standing[].mem_mib":         {" and 513 MiB, f-cur"},
				"standing[].month_cents":     {"f-cur 20.01 a month"},
				"standing[].max_month_cents": {"at most f-cur 30.09 a month"},
				"one_off[].what":             {"  one-off: f-oneoff, "},
				"one_off[].jobs":             {", 3 job(s) at"},
				"one_off[].cpu_milli":        {" at 1501m CPU"},
				"one_off[].mem_mib":          {" and 2049 MiB, each"},
				"one_off[].deadline_s":       {"each stopped after 901 s"},
				"standing_month_cents":       {"  standing together: f-cur 61.03 a month, "},
				"standing_max_month_cents":   {"a month, at most f-cur 72.04 a month\n"},
				"floor_month_cents":          {"floor is f-cur 45.07 a month"},
				"below_floor":                {"; the cost limit is below it\n"},
				"pricing.region":             {"prices: f-region as of"},
				"pricing.as_of":              {" as of f-asof\n"},
			}),
		factRow("cost, not below the floor", plan.CostFact{Type: plan.TypeCost, Currency: "f-cur", Period: "f-period", LimitCents: 5},
			map[string][]string{
				"standing_month_cents": {"  standing together: f-cur 0.00 a month\n"},
				"below_floor":          {"; the cost limit is not below it\n"},
				"limit_cents":          {"the cost limit f-cur 0.05/f-period"},
			}),
		factRow("cost, a line that is none of the floor's", plan.CostFact{Type: plan.TypeCost, Standing: []plan.StandingCost{{What: "f-app"}}},
			map[string][]string{
				"standing[].name": {"  standing: f-app, "},
			}),

		factRow("image", plan.ImageFact{Type: plan.TypeImage, Component: "f-component", Action: "f-action", Target: "f-target", Go: "f-go",
			Current:              &plan.ImageCurrent{Image: "f-cur-image", Origin: "f-cur-origin", FarCast: "f-cur-farcast", Go: "f-cur-go"},
			ReplacesOtherVersion: true, Source: &plan.ImageSource{Dir: "f-dir", GoPath: "f-gopath", GoVersion: "f-goversion"}},
			map[string][]string{
				"type":                   {"image f-component: "},
				"component":              {"image f-component: f-action"},
				"action":                 {": f-action f-target"},
				"target":                 {"f-action f-target, go"},
				"go":                     {"f-target, go f-go\n"},
				"current.image":          {"today: f-cur-image (origin"},
				"current.origin":         {"(origin f-cur-origin, farcast"},
				"current.farcast":        {", farcast f-cur-farcast, go"},
				"current.go":             {", go f-cur-go)"},
				"replaces_other_version": {"  it replaces a component another farcast version deployed\n"},
				"source.dir":             {"a source build of f-dir, with"},
				"source.go_path":         {", with f-gopath ("},
				"source.go_version":      {"(f-goversion)\n"},
			}),
		factRow("image, nothing recorded", plan.ImageFact{Type: plan.TypeImage, Component: "f-component2", Action: "f-action2", Target: "f-target2"},
			map[string][]string{
				"current":                {"  today: nothing recorded\n"},
				"replaces_other_version": {"  it replaces no component another farcast version deployed\n"},
				"go":                     {"f-action2 f-target2\n"},
			}),

		factRow("write", plan.WriteFact{Type: plan.TypeWrite, API: "f-api", Kind: "f-kind", Namespace: "f-ns", Name: "f-name",
			Method: "f-method", Force: true, ResourceVersion: "f-rv", SHA256: "f-sha"},
			map[string][]string{
				"type":             {"write: f-method"},
				"api":              {"f-ns/f-name (f-api)"},
				"kind":             {"f-method f-kind f-ns"},
				"namespace":        {" f-ns/f-name "},
				"name":             {"/f-name (f-api)"},
				"method":           {"write: f-method f-kind"},
				"force":            {", force: yes, "},
				"resource_version": {", at resourceVersion f-rv, "},
				"sha256":           {", sha256 f-sha\n"},
			}),
		factRow("write, cluster-scoped, the hold-stage version", plan.WriteFact{Type: plan.TypeWrite, API: "f-api2", Kind: "f-kind2",
			Name: "f-name2", Method: plan.WriteReplace, SHA256: "f-sha2"},
			map[string][]string{
				"namespace":        {"write: replace f-kind2 f-name2 (f-api2)"},
				"resource_version": {", at the version the hold-stage write produced, "},
				"force":            {", force: no, "},
			}),
		// git-credential rm's delete (ADR 0023 M2.8, design §33, A33-31): no
		// document, so no sha256, on the uid read after consent.
		factRow("write, git-credential rm's delete", plan.WriteFact{Type: plan.TypeWrite, API: "f-api3", Kind: "f-kind3", Namespace: "f-ns3",
			Name: "f-name3", Method: plan.WriteDelete},
			map[string][]string{
				"method": {"write: delete f-kind3 f-ns3/f-name3 (f-api3), on the uid read after consent, force: no\n"},
			}),
		factRow("write, a delete that binds what none does", plan.WriteFact{Type: plan.TypeWrite, API: "f-api4", Kind: "f-kind4", Namespace: "f-ns4",
			Name: "f-name4", Method: plan.WriteDelete, Force: true, ResourceVersion: "f-rv4", SHA256: "f-sha4"},
			map[string][]string{
				"resource_version": {", on the uid read after consent, at resourceVersion f-rv4, force: yes, sha256 f-sha4\n"},
			}),

		factRow("mint", plan.MintFact{Type: plan.TypeMint, What: "f-what", Subject: "f-subject"},
			map[string][]string{"type": {"mint f-what"}, "what": {"mint f-what: f-subject\n"}, "subject": {": f-subject\n"}}),
		factRow("mint, the instance key space", plan.MintFact{Type: plan.TypeMint, What: plan.MintKey},
			map[string][]string{"subject": {"mint key: a new key for the instance key space\n"}}),
		factRow("mint, a scope's keys", plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: "api"},
			map[string][]string{"subject": {"mint key: new key 1 of api\nmint key: new key 1 of web\nmint key: new key 2 of api\n"}},
			plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: "api"},
			plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: "web"}),

		factRow("restart", plan.RestartFact{Type: plan.TypeRestart, Component: "f-rcomp", Because: "f-because"},
			map[string][]string{"type": {"restart f-rcomp"}, "component": {"restart f-rcomp: "}, "because": {": f-because\n"}}),
		factRow("unseal", plan.UnsealFact{Type: plan.TypeUnseal, Component: "f-ucomp", Replicas: 7, Applications: []string{"f-uapp1", "f-uapp2"}},
			map[string][]string{"type": {"unseal f-ucomp"}, "component": {"unseal f-ucomp: "}, "replicas": {": 7 replicas, "},
				"applications[]": {"are sent: f-uapp1, f-uapp2\n"}}),
		factRow("unseal, with no application", plan.UnsealFact{Type: plan.TypeUnseal, Component: "f-ucomp", Replicas: 2},
			map[string][]string{"applications[]": {"are sent: none\n"}}),
		factRow("cloud", plan.CloudFact{Type: plan.TypeCloud, Service: "f-service", Action: "f-caction", Target: "f-ctarget"},
			map[string][]string{"type": {"cloud f-service"}, "service": {"cloud f-service: "}, "action": {": f-caction f-ctarget"}, "target": {" f-ctarget\n"}}),

		factRow("kernel_settings", plan.KernelSettingsFact{Type: plan.TypeKernelSettings, Adapt: true, AdaptCooldownS: 4321, IntervalS: 75,
			Namespaces: []string{"f-kns1", "f-kns2"}, Reader: "f-kreader", ReaderBindingsCreated: []string{"f-krb"}},
			map[string][]string{
				"type":                      {"kernel settings: "},
				"adapt":                     {", adapting on, "},
				"adapt_cooldown_s":          {"adapt cooldown 1h12m1s;"},
				"interval_s":                {"interval 1m15s,"},
				"namespaces[]":              {"; metering f-kns1, f-kns2\n"},
				"reader":                    {"the reader f-kreader is bound in"},
				"reader_bindings_created[]": {"is bound in: f-krb\n"},
			}),
		factRow("kernel_settings, the defaults", plan.KernelSettingsFact{Type: plan.TypeKernelSettings},
			map[string][]string{
				"adapt":            {", adapting off, "},
				"adapt_cooldown_s": {"adapt cooldown 6h0m0s (default);"},
				"interval_s":       {"interval 30s (default),"},
				"namespaces[]":     {"; metering none\n"},
				"reader":           {"  no reader binding is added\n"},
			}),

		factRow("meter", plan.MeterFact{Type: plan.TypeMeter, Add: []string{"f-add"}, Remove: []string{"f-remove"},
			BindingsCreated: []string{"f-bc"}, BindingsLeft: []string{"f-bl"}, Reader: "f-mreader",
			ReaderBindingsCreated: []string{"f-mrb"}, MeteredAfter: []string{"f-ma1", "f-ma2"}},
			map[string][]string{
				"type":                      {"meter: "},
				"add[]":                     {"meter: start metering f-add;"},
				"remove[]":                  {"; stop metering f-remove;"},
				"bindings_created[]":        {"RoleBinding is created in: f-bc;"},
				"bindings_left[]":           {"; left in place in: f-bl\n"},
				"reader":                    {"the reader f-mreader is bound in"},
				"reader_bindings_created[]": {"is bound in: f-mrb\n"},
				"metered_after[]":           {"metered afterwards: f-ma1, f-ma2\n"},
			}),

		factRow("confirmation", plan.ConfirmationFact{Type: plan.TypeConfirmation, From: "f-from", To: "f-to", AmountCents: 15003,
			AsOfDay: "f-asofday", WindowsAfter: []plan.ConfirmationWindow{{From: "f-wfrom", To: "f-wto", AmountCents: 207}}},
			map[string][]string{
				"type":                         {"confirmation: "},
				"from":                         {" for f-from..f-to,"},
				"to":                           {"..f-to, as of"},
				"amount_cents":                 {"the provider charged 150.03 for"},
				"as_of_day":                    {", as of f-asofday\n"},
				"windows_after[].from":         {"afterwards: f-wfrom..f-wto"},
				"windows_after[].to":           {"..f-wto 2.07"},
				"windows_after[].amount_cents": {"f-wto 2.07\n"},
			}),

		factRow("a bill's two parts", plan.PublicCostFact{Type: plan.TypePublicCost, PublicCents: 1903, RestCents: 1101},
			map[string][]string{
				"type":         {"\npublic cost: "},
				"public_cents": {"public cost: 19.03 of the 30.04 is for data that strangers sent to the public address. It counts in the total and never toward stopping an application."},
				"rest_cents":   {" The other 11.01 counts toward both, except public traffic above the month's budget.\n"},
			}),
		factRow("a bill with no part for strangers", plan.PublicCostFact{Type: plan.TypePublicCost, RestCents: 1101},
			map[string][]string{
				"public_cents": {"public cost: No part of the 11.01 is entered as data that strangers sent to the public address. It counts toward stopping applications, except public traffic above the month's budget.\n"},
			}),
		factRow("a correction", plan.CorrectionFact{Type: plan.TypeCorrection, From: "f-cfrom", To: "f-cto", OldAmountCents: 1307, OldPublicCents: 503, OldEnteredAt: "f-entered"},
			map[string][]string{
				"type":             {"\ncorrection: "},
				"from":             {" that this machine's record holds for f-cfrom..f-cto,"},
				"to":               {"..f-cto, entered"},
				"old_amount_cents": {"This replaces the 13.07 (5.03"},
				"old_public_cents": {"(5.03 of it for data that strangers sent to the public address) that this machine's record holds"},
				"old_entered_at":   {", entered at f-entered.\n"},
			}),
		factRow("a correction of an entry with no time", plan.CorrectionFact{Type: plan.TypeCorrection, From: "f-cfrom", To: "f-cto", OldAmountCents: 1307},
			map[string][]string{
				"old_public_cents": {"This replaces the 13.07 that this machine's record holds for"},
				"old_entered_at":   {", entered before farcast recorded the time.\n"},
			}),

		factRow("a cost limit over what is counted", plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "f-period",
			Kernel: plan.KernelLimitRead, OldAmount: "100.07", NewAmount: "50.09", RecordedAmount: "70.004",
			Counted: plan.CountedRead, Level: "limit reached", AppsLevel: "limit reached", ClosesPublic: true, StopsApplications: true},
			map[string][]string{
				"type":               {"\ncost limit: "},
				"currency":           {"from USD 100.07/", "to USD 50.09/", "says USD 70.004/"},
				"period":             {"100.07/f-period", "50.09/f-period\n", "70.004/f-period\n"},
				"kernel":             {"\n  the kernel has USD 100.07/f-period now, and"},
				"old_amount":         {"from USD 100.07/"},
				"new_amount":         {"to USD 50.09/"},
				"recorded_amount":    {"and this machine's record says USD 70.004/"},
				"counted":            {"  of the new limit, by TechnoCore's last look and the bills in this machine's record, all that is counted is"},
				"level":              {"all that is counted is all of it or more,"},
				"apps_level":         {"counts toward stopping applications is all of it or more\n"},
				"closes_public":      {"\n  it closes the public address: visitors reach nothing you have published until you open it again\n"},
				"stops_applications": {"\n  it stops your applications, the most expensive first, and TechnoCore never starts them again\n"},
			}),
		factRow("a cost limit that stops nothing", plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "f-period",
			Kernel: plan.KernelLimitRead, OldAmount: "100.07", NewAmount: "50.09", RecordedAmount: "100.07", Counted: plan.CountedRead, Level: "75%", AppsLevel: "ok"},
			map[string][]string{
				"level":               {"all that is counted is 75% or more,"},
				"apps_level":          {"counts toward stopping applications is less than half\n"},
				"closes_public":       {"is less than half\n  it stops no application now\n"},
				"public_stays_closed": {"is less than half\n  it stops no application now\n"},
				"stops_applications":  {"\n  it stops no application now\n"},
			}),
		factRow("a cost limit under a closed public address", plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "f-period",
			Kernel: plan.KernelLimitRead, OldAmount: "50.09", NewAmount: "500.07", RecordedAmount: "50.09", Counted: plan.CountedRead, Level: "ok", AppsLevel: "ok", PublicStaysClosed: true},
			map[string][]string{
				"public_stays_closed": {"is less than half\n  the public address is closed, and no limit opens it again: that takes 'farcast publish budget'\n  it stops no application now\n"},
			}),
		factRow("a cost limit under a public address closed long ago", plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "f-period",
			Kernel: plan.KernelLimitRead, OldAmount: "50.09", NewAmount: "500.07", RecordedAmount: "50.09", Counted: plan.CountedStale, LookedAt: "f-looked", PublicStaysClosed: true},
			map[string][]string{
				"public_stays_closed": {"and that can stop applications\n  the public address is closed, and no limit opens it again: that takes 'farcast publish budget'\n"},
			}),
		factRow("a cost limit, the record's put back", plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "f-period",
			Kernel: plan.KernelLimitRead, OldAmount: "20.07", NewAmount: "50.09", RecordedAmount: "50.09", Counted: plan.CountedStale, LookedAt: "f-looked"},
			map[string][]string{
				"old_amount":      {"from USD 20.07/", "\n  to keep the kernel's limit, give --cost-limit 20.07\n"},
				"recorded_amount": {"and this machine's record says USD 50.09/f-period\n"},
				"counted": {", so what the new limit stops now is not known\n" +
					"  at its next look it can charge the time since its last one, and that can stop applications\n"},
				"looked_at": {"\n  TechnoCore last looked at f-looked, so"},
			}),
		factRow("a cost limit --cost-limit cannot give", plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "f-period",
			Kernel: plan.KernelLimitRead, OldAmount: "20.004", NewAmount: "50.09", RecordedAmount: "50.09", Counted: plan.CountedStale},
			map[string][]string{
				"old_amount": {"\n  no --cost-limit keeps the kernel's limit of USD 20.004/f-period: it takes whole cents only"},
				"looked_at":  {"\n  TechnoCore's checkpoint does not say when it last looked, so what"},
			}),
		factRow("a cost limit only the record lacks", plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "f-period",
			Kernel: plan.KernelLimitRead, OldAmount: "50.09", NewAmount: "50.09", RecordedAmount: "70.01", Counted: plan.CountedUnread},
			map[string][]string{
				"kernel":     {"\ncost limit: the kernel has USD 50.09/f-period already, so its limit does not change\n"},
				"new_amount": {"the kernel has USD 50.09/f-period already"},
				"recorded_amount": {"\n  this machine's record says USD 70.01/f-period, " +
					"and it takes the kernel's limit once the deploy has landed\n"},
			}),
		factRow("a cost limit before the first kernel", plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "f-period",
			Kernel: plan.KernelLimitNone, NewAmount: "50.09", RecordedAmount: "70.01", Counted: plan.CountedNothing},
			map[string][]string{
				"kernel":          {"\n  the instance has no kernel yet, so USD 70.01/f-period is what this machine's record says\n"},
				"new_amount":      {"to USD 50.09/f-period\n"},
				"recorded_amount": {"\ncost limit: from USD 70.01/f-period"},
				"counted":         {"  TechnoCore has counted nothing against it in this period yet, so it stops nothing now\n"},
			}),
		factRow("a cost limit, the kernel's not known", plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "f-period",
			Kernel: plan.KernelLimitUnknown, NewAmount: "50.09", RecordedAmount: "70.01", Counted: plan.CountedUnread},
			map[string][]string{
				"kernel":          {"; which one the kernel has now is not known\n  its Deployment states no limit in USD/f-period that farcast can read;"},
				"new_amount":      {"\ncost limit: to USD 50.09/f-period;"},
				"recorded_amount": {"; this machine's record says USD 70.01/f-period\n"},
				"counted":         {"  what TechnoCore has counted is not known, so nothing here says whether the new limit stops anything now\n"},
			}),

		factRow("pin", plan.PinFact{Type: plan.TypePin, Require: []string{"f-req"}, Retired: []string{"f-ret"},
			Lowering: []string{"f-low"}, Repairing: true},
			map[string][]string{
				"type":       {"pin: "},
				"require[]":  {"pin: require f-req;"},
				"retired[]":  {"; retired f-ret\n"},
				"lowering[]": {"it lowers the pin, dropping f-low;"},
				"repairing":  {"; it replaces a pin that could not be read\n"},
			}),
		factRow("pin, raising, over a readable one", plan.PinFact{Type: plan.TypePin},
			map[string][]string{
				"require[]":  {"pin: require none; retired none\n"},
				"lowering[]": {"  it lowers nothing; "},
				"repairing":  {"; it repairs no unreadable pin\n"},
			}),
		factRow("pin, two scopes' new keys", plan.PinFact{Type: plan.TypePin, Require: []string{api1, "00112233aabbccdd", api2},
			Retired: []string{web1}, Lowering: []string{}},
			map[string][]string{
				"require[]": {"pin: require new key 1 of api, 00112233aabbccdd, new key 2 of api;"},
				"retired[]": {"; retired new key 1 of web\n"},
			},
			plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: "api"},
			plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: "web"},
			plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: "api"}),

		factRow("rotation", plan.RotationFact{Type: plan.TypeRotation, NewKeys: 11, HandoverReplicas: 13},
			map[string][]string{"type": {"rotation: "}, "new_keys": {"rotation: 11 new key(s)"}, "handover_replicas": {"handed to 13 keyholder replica(s)"}}),
		factRow("fetch", plan.FetchFact{Type: plan.TypeFetch, Repository: "f-repo", Ref: "f-ref", Manifest: "f-manifest", Job: "f-job", Fetcher: "f-fetcher"},
			map[string][]string{
				"type": {"fetch: "}, "manifest": {"fetch: the manifest f-manifest from"}, "repository": {" from f-repo at"},
				"ref": {" at f-ref, read"}, "job": {"by the Job f-job with"}, "fetcher": {" with f-fetcher\n"},
			}),

		factRow("run", plan.RunFact{Type: plan.TypeRun, JobUID: "f-uid", FetchPlanDigest: "f-fpd", Commit: "f-commit", ManifestDigest: "f-md",
			Namespace: "f-rns", ReplacesRepository: "f-rr",
			Apps: []plan.RunApp{{Name: "f-app", Containerfile: "f-cf", Context: "f-ctx",
				External: []plan.RunHost{{Host: "f-host", Reason: "f-reason"}, {Host: "f-host2", Reason: "f-reason2"}},
				Public:   []string{"f-url", "f-url2"}}},
			OtherDeploymentsKept: []string{"f-other"}, MeteringAdded: true, LimitReached: true, LimitReason: "f-lr"},
			map[string][]string{
				"type":                     {"run: deploy "},
				"job_uid":                  {"(Job uid f-uid)\n"},
				"fetch_plan_digest":        {"fetched by the plan f-fpd (Job uid"},
				"commit":                   {"at commit f-commit, fetched"},
				"manifest_digest":          {"from the manifest f-md at"},
				"namespace":                {"run: deploy f-rns from"},
				"replaces_repository":      {"  it replaces the repository f-rr recorded for f-rns\n"},
				"apps[].name":              {"  app f-app: "},
				"apps[].containerfile":     {": f-cf in f-ctx;"},
				"apps[].context":           {" in f-ctx; reaches"},
				"apps[].external[].host":   {"reaches f-host (f-reason), f-host2 (f-reason2); public at"},
				"apps[].external[].reason": {"(f-reason)"},
				"apps[].public[]":          {"; public at f-url, f-url2\n"},
				"other_deployments_kept[]": {"other deployments kept in f-rns: f-other;"},
				"metering_added":           {"; f-rns is added to what the kernel meters\n"},
				"limit_reached":            {"\n  the instance's spending is at its limit ("},
				"limit_reason":             {"at its limit (f-lr); this deploy adds to it until the kernel's next tick stops its applications\n"},
			}),
		factRow("run, into a metered namespace, replacing nothing", plan.RunFact{Type: plan.TypeRun, Namespace: "f-rns2",
			Apps: []plan.RunApp{{Name: "f-app2"}}},
			map[string][]string{
				"replaces_repository":      {"  it replaces no other repository\n"},
				"apps[].external[].host":   {"; reaches nothing outside the instance\n"},
				"other_deployments_kept[]": {"other deployments kept in f-rns2: none;"},
				"metering_added":           {"; f-rns2 is already metered\n"},
				"limit_reached":            {"\n  the instance's spending is not at its limit\n"},
			}),

		factRow("build", plan.BuildFact{Type: plan.TypeBuild, Repository: "f-brepo", Ref: "f-bref", App: "f-bapp",
			Containerfile: "f-bcf", Context: "f-bctx", Tag: "f-tag", Destination: "f-dest"},
			map[string][]string{
				"type": {"build: "}, "app": {"build: f-bapp from"}, "repository": {" from f-brepo at"}, "ref": {" at f-bref, "},
				"containerfile": {", f-bcf in f-bctx"}, "context": {" in f-bctx, tagged"}, "tag": {"tagged f-tag, pushed"},
				"destination": {"pushed to f-dest\n"},
			}),

		factRow("application_reset", plan.ApplicationResetFact{Type: plan.TypeApplicationReset, Namespace: "f-arns", App: "f-arapp",
			State: "f-state", StoppedByCostGuard: true, LimitReached: true, ReplicasLive: i32(17), ReplicasAfter: 19,
			RequestsLive: &plan.Requests{CPUMilli: 23, MemMiB: 29}, RequestsAfter: plan.Requests{CPUMilli: 31, MemMiB: 37}},
			map[string][]string{
				"type":                     {"reset f-arns/"},
				"namespace":                {"reset f-arns/f-arapp: "},
				"app":                      {"/f-arapp: f-state,"},
				"state":                    {": f-state, "},
				"stopped_by_cost_guard":    {", stopped by the cost guard; "},
				"limit_reached":            {"; the spending reads the limit reached, or cannot be read\n"},
				"replicas_live":            {"replicas: 17 now, "},
				"replicas_after":           {" now, 19 after;"},
				"requests_live.cpu_milli":  {"requests: 23m CPU and 29 MiB now"},
				"requests_live.mem_mib":    {" and 29 MiB now, "},
				"requests_after.cpu_milli": {"now, 31m CPU and"},
				"requests_after.mem_mib":   {" and 37 MiB after\n"},
			}),
		factRow("application_reset, unread", plan.ApplicationResetFact{Type: plan.TypeApplicationReset, Namespace: "f-arns2", App: "f-arapp2",
			State: plan.ResetUnknown},
			map[string][]string{
				"stopped_by_cost_guard": {", not stopped by the cost guard; "},
				"limit_reached":         {"; the spending does not read the limit reached\n"},
				"replicas_live":         {"replicas: not read now, 0 after;"},
				"requests_live":         {"requests: not read now, 0m CPU and 0 MiB after\n"},
			}),

		factRow("reader", plan.ReaderFact{Type: plan.TypeReader, Email: "f-email", IAMRole: "f-role", Scope: "f-scope",
			Namespaces: []string{"f-rns1", "f-rns2"}, Resources: []string{"f-res1", "f-res2"}, ConfigMaps: []string{"f-cm"},
			ServiceAccounts: []string{"f-sa1", "f-sa2"}},
			map[string][]string{
				"type": {"reader: "}, "email": {"reader: f-email (f-role)"}, "iam_role": {" (f-role), scope"},
				"scope": {", scope f-scope: "}, "resources[]": {": f-res1, f-res2 in"}, "namespaces[]": {" in f-rns1, f-rns2;"},
				"configmaps[]":       {"; the ConfigMaps f-cm; in farcast-system"},
				"service_accounts[]": {"; in farcast-system, the ServiceAccounts f-sa1, f-sa2 (their uid)\n"},
			}),

		factRow("notice", plan.NoticeFact{Type: plan.TypeNotice, Text: "f-notice <&> line\nand its second"},
			map[string][]string{"type": {"notice: "}, "text": {"notice: f-notice <&> line\n  and its second\n"}}),

		// The grant (A33-11): apply in both words, and each observation's
		// three states.
		factRow("grant", plan.GrantFact{Type: plan.TypeGrant, Name: plan.GrantBucket, Target: "f-gtarget",
			ServiceAccount: "f-gsa", Principal: "f-gprincipal", Roles: []string{"f-grole1", "f-grole2"}, State: plan.GrantMissing,
			SharedPrincipal: "f-gshared", Shared: plan.GrantPresent},
			map[string][]string{
				"type":             {"grant "},
				"name":             {"grant bucket: f-gprincipal "},
				"principal":        {": f-gprincipal (ServiceAccount"},
				"service_account":  {"(ServiceAccount f-gsa) on"},
				"target":           {") on f-gtarget as "},
				"roles[]":          {" as f-grole1, f-grole2: "},
				"state":            {"f-grole2: missing\n"},
				"shared_principal": {"\n  the shared principal f-gshared, which every FarCast instance in the project shares: "},
				"shared":           {"in the project shares: present\n"},
				"apply":            {"present\n  not applied: the printed commands do it, or --grant-bucket\n"},
			}),
		factRow("grant, push, state present, shared missing", plan.GrantFact{Type: plan.TypeGrant, Name: plan.GrantPush,
			Target: "f-gtarget2", ServiceAccount: "f-gsa2", Principal: "f-gprincipal2", Roles: []string{"f-grole3"},
			State: plan.GrantPresent, SharedPrincipal: "f-gshared2", Shared: plan.GrantMissing},
			map[string][]string{
				"name":   {"grant push: f-gprincipal2 "},
				"state":  {" as f-grole3: present\n"},
				"shared": {"in the project shares: missing\n"},
				"apply":  {"missing\n  not applied: this command never grants push access; the printed commands do it\n"},
			}),
		factRow("grant, applied, unread", plan.GrantFact{Type: plan.TypeGrant, Name: plan.GrantBucket, Target: "f-gtarget3",
			ServiceAccount: "f-gsa3", Principal: "f-gprincipal3", Roles: []string{}, State: plan.GrantUnknown,
			SharedPrincipal: "f-gshared3", Shared: plan.GrantUnknown, Apply: true},
			map[string][]string{
				"roles[]": {" on f-gtarget3 as none: unknown\n"},
				"state":   {" as none: unknown\n"},
				"shared":  {"in the project shares: unknown\n"},
				"apply":   {"unknown\n  applied: one policy write adds the uid principal to both roles and removes the shared one from them\n"},
			}),
		factRow("grant, for an account this command creates", plan.GrantFact{Type: plan.TypeGrant, Name: plan.GrantBucket,
			Target: "f-gtarget4", ServiceAccount: "f-gsa4", Roles: []string{"f-grole4"}, State: plan.GrantMissing, Shared: plan.GrantMissing,
			Principal: "principal://iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/proj-atlas.svc.id.goog/" +
				"kubernetes.serviceaccount.uid/" + saUIDPlaceholder("f-gns", "f-gname"),
			SharedPrincipal: "principal://iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/proj-atlas.svc.id.goog/" +
				"subject/ns/f-gns/sa/f-gname"},
			map[string][]string{
				"principal": {"grant bucket: the uid of ServiceAccount f-gns/f-gname, once this command creates it (ServiceAccount f-gsa4) on"},
				"shared_principal": {"the shared principal principal://iam.googleapis.com/projects/123456789012/locations/global/" +
					"workloadIdentityPools/proj-atlas.svc.id.goog/subject/ns/f-gns/sa/f-gname, which every"},
			}),
		// The Git credential (A33-29): set, rm, and an action this farcast
		// has no words for, which still shows.
		factRow("git_credential", plan.GitCredentialFact{Type: plan.TypeGitCredential, Action: plan.GitCredentialSet,
			Namespace: "f-gcns", Name: "f-gcname"},
			map[string][]string{
				"type":      {"git credential: "},
				"action":    {"git credential: set Secret"},
				"namespace": {" Secret f-gcns/f-gcname; "},
				"name":      {"/f-gcname; its token is read only after consent, and the plan binds neither the username nor the token\n"},
			}),
		factRow("git_credential, rm", plan.GitCredentialFact{Type: plan.TypeGitCredential, Action: plan.GitCredentialRm,
			Namespace: "f-gcns2", Name: "f-gcname2"},
			map[string][]string{"action": {"git credential: rm Secret f-gcns2/f-gcname2, only if it is a Git credential farcast wrote\n"}}),
		factRow("git_credential, another action", plan.GitCredentialFact{Type: plan.TypeGitCredential, Action: "f-gcaction",
			Namespace: "f-gcns3", Name: "f-gcname3"},
			map[string][]string{"action": {"git credential: f-gcaction Secret f-gcns3/f-gcname3\n"}}),
		// The writer's route (ADR 0024 M3b.8): fallback 3, the certificate
		// route, none (naming the plan's instance in its remedy), and a
		// route this farcast has no words for, which still shows.
		factRow("identity_route", plan.IdentityRouteFact{Type: plan.TypeIdentityRoute, Writer: "google_made_key"},
			map[string][]string{
				"type": {"the writer: "},
				"writer": {"the writer: google_made_key, the installer's key in credentials.yaml (fallback 3); " +
					"Google made this key; it does not expire\n"},
			}),
		factRow("identity_route, certificate", plan.IdentityRouteFact{Type: plan.TypeIdentityRoute, Writer: "certificate"},
			map[string][]string{"writer": {"the writer: certificate, this machine's writer certificate\n"}}),
		factRow("identity_route, none", plan.IdentityRouteFact{Type: plan.TypeIdentityRoute, Writer: "none"},
			map[string][]string{"writer": {"the writer: none on this machine (the record names no writer; " +
				"'farcast device add h-instance --role writer' adds it, from M3b.16)\n"}}),
		factRow("identity_route, another route", plan.IdentityRouteFact{Type: plan.TypeIdentityRoute, Writer: "f-route"},
			map[string][]string{"writer": {"the writer: the f-route route\n"}}),
		// The reader's Google grant (ADR 0024 M3b.11, E3): its member, its
		// roles, its target and its resource, and that only reader grant
		// makes it, never under --yes.
		factRow("reader_grant", plan.ReaderGrantFact{Type: plan.TypeReaderGrant, Resource: "f-rgresource", Target: "f-rgtarget",
			Member: "f-rgmember", Roles: []string{"f-rgrole1", "f-rgrole2"}},
			map[string][]string{
				"type":     {"grant f-rgmember "},
				"member":   {"grant f-rgmember f-rgrole1"},
				"roles[]":  {" f-rgrole1, f-rgrole2 on "},
				"target":   {" on f-rgtarget (the "},
				"resource": {"(the f-rgresource), the reader's read; never under --yes\n"},
			}),
		// The install's setup and region, and its abandon's teardown and erase
		// (the install wizard's design, §5.6 and §5.7): each word the facts
		// have, one they have not, which still shows, and what is bound where
		// pending.yaml is gone. A teardown's block shows as its number of
		// lines alone (TestTheTeardownBlockIsCountedNotPrinted).
		factRow("setup", plan.SetupFact{Type: plan.TypeSetup, SHA256: "f-ssha", LineHMAC: "f-shmac", ProjectOrigin: "f-sorigin"},
			map[string][]string{
				"type":           {"setup: its block's sha256"},
				"sha256":         {"sha256 is f-ssha, as 'farcast install --setup-only' prints the block\n"},
				"line_hmac":      {"\n  the line it was verified with, as a keyed hash whose key stays on this machine: f-shmac\n"},
				"project_origin": {"f-shmac\n  project: f-sorigin\n"},
			}),
		factRow("setup, a project given", plan.SetupFact{Type: plan.TypeSetup, SHA256: "f-ssha2", LineHMAC: "f-shmac2", ProjectOrigin: "given"},
			map[string][]string{"project_origin": {"\n  project: given (the setup does not make it)\n"}}),
		factRow("setup, its own project, pending.yaml gone", plan.SetupFact{Type: plan.TypeSetup, SHA256: "f-ssha3", ProjectOrigin: "setup"},
			map[string][]string{
				"line_hmac":      {"\n  no line is bound: the pending install's pending.yaml is gone\n"},
				"project_origin": {"\n  project: setup (the setup makes it)\n"},
			}),
		factRow("region", plan.RegionFact{Type: plan.TypeRegion, Region: "f-rregion", InCatalogue: true},
			map[string][]string{
				"type":         {"region f-rregion: "},
				"region":       {"\nregion f-rregion: "},
				"in_catalogue": {"region f-rregion: in this farcast's list of the provider's regions\n"},
			}),
		factRow("region, not in the catalogue", plan.RegionFact{Type: plan.TypeRegion, Region: "f-rregion2"},
			map[string][]string{"in_catalogue": {"region f-rregion2: not in this farcast's list of the provider's regions\n"}}),
		factRow("teardown", plan.TeardownFact{Type: plan.TypeTeardown, SHA256: "f-tsha", Block: "f-tb1\nf-tb2\nf-tb3\n",
			Partial: true, ProjectOrigin: "f-torigin"},
			map[string][]string{
				"type":   {"teardown: a block"},
				"sha256": {", sha256 f-tsha, not shown here; --confirm prints it before anything is erased\n"},
				"block":  {"teardown: a block of 3 line(s), "},
				"partial": {"\n  partial: this machine's keys for it are not whole, " +
					"so the block may keep its pool and some of its providers in Google\n"},
				"project_origin": {"\n  project: f-torigin\n"},
			}),
		factRow("teardown, whole", plan.TeardownFact{Type: plan.TypeTeardown, SHA256: "f-tsha2", Block: "f-tb4\n", ProjectOrigin: "setup"},
			map[string][]string{
				"partial":        {"\n  not partial: it keeps nothing back for want of this machine's keys\n"},
				"project_origin": {"\n  project: setup (the setup makes it)\n"},
			}),
		factRow("teardown, never shown", plan.TeardownFact{Type: plan.TypeTeardown, None: plan.TeardownNeverShown, ProjectOrigin: "given"},
			map[string][]string{"none": {"\nteardown: none (never_shown): its setup was never shown, so nothing of it is in Google\n" +
				"  project: given (the setup does not make it)\n\n"}}),
		factRow("teardown, the IDs gone", plan.TeardownFact{Type: plan.TypeTeardown, None: plan.TeardownIDsGone},
			map[string][]string{"none": {"\nteardown: none (ids_gone): its pending.yaml is gone, and with it the IDs a block needs; " +
				"whatever its setup made in Google is removed in the console\n" +
				"  project: not known, because the pending install's pending.yaml is gone\n\n"}}),
		factRow("teardown, another reason, with a hash none binds", plan.TeardownFact{Type: plan.TypeTeardown, SHA256: "f-tsha3", None: "f-tnone"},
			map[string][]string{
				"none":   {"\nteardown: none (f-tnone)\n"},
				"sha256": {"teardown: a block of 0 line(s), sha256 f-tsha3, "},
			}),
		factRow("erase", plan.EraseFact{Type: plan.TypeErase, State: "f-estate",
			Items: []string{plan.EraseReaderKeys, plan.EraseWriterKeys, plan.EraseGoogleMadeKey, plan.ErasePendingInstall, "f-eitem"}},
			map[string][]string{
				"type":  {"erase, on this machine: "},
				"state": {"\n  the pending install is at f-estate\n"},
				"items[]": {"erase, on this machine: the reader's keys and certificates (reader_keys), " +
					"the writer's keys and certificates (writer_keys), farcast's copy of the key Google made (google_made_key), " +
					"the pending install (pending_install), f-eitem\n"},
			}),
		factRow("erase, nothing, pending.yaml gone", plan.EraseFact{Type: plan.TypeErase},
			map[string][]string{
				"state":   {"\n  the pending install's state is not known, because its pending.yaml is gone\n"},
				"items[]": {"erase, on this machine: nothing\n"},
			}),
		factRow("grant, with no project number", plan.GrantFact{Type: plan.TypeGrant, Name: plan.GrantPush, Target: "f-gtarget5",
			ServiceAccount: "f-gsa5", Roles: []string{"f-grole5"}, State: plan.GrantUnknown, Shared: plan.GrantUnknown},
			map[string][]string{
				"principal":        {"grant push: not known (the provider states no project number) (ServiceAccount f-gsa5)"},
				"shared_principal": {"the shared principal not known (the provider states no project number), which every"},
			}),

		factRow("a hostname opened", plan.PublicRouteFact{Type: plan.TypePublicRoute, Action: plan.PublicOpen, Hostname: "f-host", Namespace: "f-pns",
			Application: "f-papp", Image: "f-pimage", Origin: "f-porigin", Repository: "f-prepo", Restarts: true, OnlyOfApplication: true, OnlyOfInstance: true},
			map[string][]string{
				"type":                {"\npublic route: open"},
				"action":              {"public route: open f-host to everybody on the internet"},
				"hostname":            {"open f-host to everybody"},
				"namespace":           {"; it leads to f-pns/f-papp\n"},
				"application":         {"; it leads to f-pns/f-papp\n"},
				"image":               {"\n  it runs f-pimage, deployed from"},
				"origin":              {"(origin f-porigin)\n"},
				"repository":          {", deployed from f-prepo (origin"},
				"restarts":            {"\n  the application restarts once, because the app's door goes into its Pod; "},
				"only_of_application": {"; it is the only public hostname of the instance\n"},
				"only_of_instance":    {"; it is the only public hostname of the instance\n"},
			}),
		factRow("a hostname opened beside others", plan.PublicRouteFact{Type: plan.TypePublicRoute, Action: plan.PublicOpen, Hostname: "f-host",
			Namespace: "f-pns", Application: "f-papp", Image: "f-pimage", Origin: "f-porigin"},
			map[string][]string{
				"repository":          {"\n  it runs f-pimage, this machine cannot tell which repository runs there (origin f-porigin)\n"},
				"restarts":            {"\n  the application does not restart; "},
				"only_of_application": {"; the application has other public hostnames\n"},
				"only_of_instance":    {"; the application has other public hostnames\n"},
			}),
		factRow("a hostname closed", plan.PublicRouteFact{Type: plan.TypePublicRoute, Action: plan.PublicClose, Hostname: "f-host",
			Namespace: "f-pns", Application: "f-papp", Image: "f-pimage", Origin: "f-porigin", Restarts: true, OnlyOfApplication: true},
			map[string][]string{
				"action":              {"\npublic route: close f-host, which leads to f-pns/f-papp\n"},
				"restarts":            {"\n  the application restarts once, because the app's door leaves its Pod; "},
				"only_of_application": {"; it was the only public hostname of the application, and the instance has others\n"},
			}),
		factRow("a hostname closed whose application is not there", plan.PublicRouteFact{Type: plan.TypePublicRoute, Action: plan.PublicClose, Hostname: "f-host",
			Namespace: "f-pns", Application: "f-papp", Origin: "f-porigin"},
			map[string][]string{"image": {"\n  what runs there now is not known, this machine cannot tell"}}),
		factRow("a public budget raised on a closed site", plan.PublicBudgetFact{Type: plan.TypePublicBudget, BeforeCents: 1001, AfterCents: 2003,
			BeforeMbps: 11, AfterMbps: 13, Limit: "f-limit", Fits: true, State: "closed", Reason: kernel.StopReasonPublicBudget},
			map[string][]string{
				"type":         {"\npublic budget: "},
				"after_cents":  {"public budget: USD 20.03 a month for what visitors download"},
				"after_mbps":   {", at most 13 megabits a second for all of them together\n"},
				"before_cents": {"\n  before: USD 10.01 a month and"},
				"before_mbps":  {" and 11 megabits a second\n"},
				"limit":        {"\n  TechnoCore's cost limit is USD f-limit a month; "},
				"fits":         {"; everything standing and this budget stay within 90% of it\n"},
				"state":        {"\n  the site is closed: "},
				"reason":       {": the month's budget for public traffic was used (public_budget). This command asks TechnoCore to open it again\n"},
			}),
		factRow("a first public budget", plan.PublicBudgetFact{Type: plan.TypePublicBudget, AfterCents: 2003, AfterMbps: 13, Limit: "f-limit", Fits: true},
			map[string][]string{
				"before_cents": {"\n  before: none\n"},
				"before_mbps":  {"\n  before: none\n"},
				"state":        {"\n  nothing is public now\n"},
			}),
		factRow("a public budget lowered on a resting site", plan.PublicBudgetFact{Type: plan.TypePublicBudget, BeforeCents: 2003, AfterCents: 1001,
			BeforeMbps: 13, AfterMbps: 13, Limit: "f-limit", State: "resting"},
			map[string][]string{
				"fits":  {"; the budget does not go up, so nothing was added up against it\n"},
				"state": {"\n  the site rests until midnight UTC, because the day's part of the budget is used\n"},
			}),
		factRow("a certificate authority with a new account", plan.CertificateAuthorityFact{Type: plan.TypeCertificateAuthority, Name: "f-ca",
			Browsers: true, Terms: "f-terms", Account: plan.AccountOpened},
			map[string][]string{
				"type":     {"\ncertificate authority: "},
				"name":     {"certificate authority: f-ca, whose"},
				"browsers": {", whose certificates every browser accepts\n"},
				"terms":    {"\n  a new account accepts this agreement: f-terms\n"},
				"account":  {"\n  the instance gets an account there (opened)\n"},
			}),
		factRow("a certificate authority for tests", plan.CertificateAuthorityFact{Type: plan.TypeCertificateAuthority, Name: "f-ca",
			Account: plan.AccountKept, Address: "f-address"},
			map[string][]string{
				"browsers": {": f-ca, which is for tests: no browser accepts its certificates\n"},
				"account":  {"\n  the instance's account there stays (kept): f-address\n"},
				"address":  {"(kept): f-address\n"},
			}),
		factRow("a certificate authority with another account", plan.CertificateAuthorityFact{Type: plan.TypeCertificateAuthority, Name: "f-ca",
			Browsers: true, Account: plan.AccountReplaced, Address: "f-address"},
			map[string][]string{
				"account": {"\n  the instance gets a new account there (replaced), and farcast then closes the one it has: f-address\n"},
			}),
		factRow("a certificate authority with another account beside the old one", plan.CertificateAuthorityFact{Type: plan.TypeCertificateAuthority, Name: "f-ca",
			Browsers: true, Account: plan.AccountLeft, Address: "f-address"},
			map[string][]string{
				"account": {"(replaced_not_closed). The one it has stays open, because this machine does not have its key: f-address. Only the CAA record"},
			}),
		factRow("a DNS record to set", plan.DNSRecordFact{Type: plan.TypeDNSRecord, Name: "f-name", Record: "f-record", Value: placeholderAccount},
			map[string][]string{
				"type":   {"\nDNS record that "},
				"name":   {": f-name f-record"},
				"record": {" f-record <account>\n"},
				"value":  {" <account>\n"},
				"remove": {"\nDNS record that has to be there, and that you set: f-name"},
			}),
		factRow("a DNS record to remove", plan.DNSRecordFact{Type: plan.TypeDNSRecord, Name: "f-name", Record: "f-record", Value: "f-value", Remove: true},
			map[string][]string{"remove": {"\nDNS record that you should remove: f-name f-record f-value\n"}}),
	}
}

// jsonPaths is every JSON path below t: a.b for a field b of the object a,
// a[] for an element of the array a. A pointer to an object is also a path
// of its own (null), in pointers.
func jsonPaths(t reflect.Type, prefix string, leaves, pointers map[string]bool) {
	join := func(name string) string {
		if prefix == "" {
			return name
		}
		return prefix + "." + name
	}
	switch t.Kind() {
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || name == "-" {
				continue
			}
			p := join(name)
			ft := f.Type
			if ft.Kind() == reflect.Pointer && ft.Elem().Kind() == reflect.Struct {
				pointers[p] = true
				jsonPaths(ft.Elem(), p, leaves, pointers)
				continue
			}
			if ft.Kind() == reflect.Slice && ft.Elem().Kind() == reflect.Struct {
				jsonPaths(ft.Elem(), p+"[]", leaves, pointers)
				continue
			}
			if ft.Kind() == reflect.Slice {
				p += "[]"
			}
			if ft.Kind() == reflect.Struct {
				jsonPaths(ft, p, leaves, pointers)
				continue
			}
			leaves[p] = true
		}
	default:
		leaves[prefix] = true
	}
}

// factTypeNames is every type in the plan package with a FactType method,
// by its name, read from the package's source: a fact type added there
// without a row here fails TestEveryBoundFactIsRendered.
func factTypeNames(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	files, err := filepath.Glob(filepath.Join("..", "plan", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("the plan package's sources: %v (%d files)", err, len(files))
	}
	var names []string
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Name.Name != "FactType" || len(fn.Recv.List) != 1 {
				continue
			}
			rt := fn.Recv.List[0].Type
			if star, ok := rt.(*ast.StarExpr); ok {
				rt = star.X
			}
			if id, ok := rt.(*ast.Ident); ok {
				names = append(names, id.Name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// TestEveryBoundFactIsRendered: the operator consents by reading the
// rendering, so every value a plan binds appears in it: every field of every
// fact type, and every field of the plan outside its facts (design §9.6,
// A23-27). Cents print exactly, booleans as words both ways, and an empty
// stage as -. The digests a write binds are exempt from the table, not from
// the rendering; a placeholder key id renders as the key it stands for. One
// string is exempt from the rendering: a teardown's block (shownFact).
func TestEveryBoundFactIsRendered(t *testing.T) {
	rows := append(renderRows(), releaseRenderRows()...)

	byType := map[reflect.Type][]renderRow{}
	for _, r := range rows {
		byType[r.typ] = append(byType[r.typ], r)
	}
	planTypes := map[string]reflect.Type{}
	for typ := range byType {
		planTypes[typ.Name()] = typ
	}
	names := factTypeNames(t)
	if len(names) != 35 {
		t.Errorf("the plan package has %d fact types, %v; want 35", len(names), names)
	}
	for _, n := range names {
		typ, ok := planTypes[n]
		if !ok {
			t.Errorf("the fact type %s has no row", n)
			continue
		}
		// And decodedBound, by which the commands' plans below are read
		// back, knows the type by its word.
		if word := reflect.Zero(typ).Interface().(plan.Fact).FactType(); factTypes[word] != typ {
			t.Errorf("factTypes decodes the word %q as %v, not %s", word, factTypes[word], n)
		}
	}

	for typ, rs := range byType {
		leaves, pointers := map[string]bool{}, map[string]bool{}
		jsonPaths(typ, "", leaves, pointers)
		covered := map[string]bool{}
		bools := map[string]map[string]bool{}
		for _, r := range rs {
			for p := range r.want {
				if !leaves[p] && !pointers[p] {
					t.Errorf("%s: %q is not a path of %s", r.name, p, typ.Name())
				}
				covered[p] = true
				if f, ok := topField(typ, p); ok && f.Type.Kind() == reflect.Bool {
					if bools[p] == nil {
						bools[p] = map[string]bool{}
					}
					bools[p][strconv.FormatBool(boolAt(r, p))] = true
				}
			}
			for _, p := range r.exempt {
				covered[p] = true
			}
		}
		for p := range leaves {
			if !covered[p] {
				t.Errorf("%s: the path %q has no row and no exemption", typ.Name(), p)
			}
		}
		for p, seen := range bools {
			if !seen["true"] || !seen["false"] {
				t.Errorf("%s: the boolean %q is rendered by rows for %v only; both words are needed", typ.Name(), p, seen)
			}
		}
	}

	for _, r := range rows {
		text := renderPlan(t, r.bound)
		for p, wants := range r.want {
			for _, w := range wants {
				if !strings.Contains(text, w) {
					t.Errorf("%s: %q should show as %q in:\n%s", r.name, p, w, text)
				}
			}
		}
	}

	// Every plan a command prints (ADR 0023 M2.6b): each value its facts bind
	// shows in its rendering, so a renderer that drops one only a command's
	// own plan holds (connect's second standing cost, a source build's Go,
	// redeploy's replaced image, rotate's two pins, run's resets and the
	// workloads it keeps) fails here, not only on the samples above. run's
	// deploy plans (M2.6d) are printed by --confirm with the fetch plan's
	// digest (runDeployPlan).
	t.Run("the commands' plans", func(t *testing.T) {
		for _, row := range everyPlanShape(t) {
			t.Run(row.String(), func(t *testing.T) {
				_, dir := planFixture(t, row)
				doc, _ := runPrintedPlan(t, dir, row, output.ModeJSON)
				_, text := runPrintedPlan(t, dir, row, output.ModeHuman)
				b := decodedBound(t, doc)
				// A placeholder key id, rotate's and run's, renders as the
				// key it stands for (A23-32).
				labels, _ := placeholderKeyLabels(b.Facts)
				for i, f := range b.Facts {
					for _, want := range renderedValues(reflect.ValueOf(shownFact(f)), "") {
						if label, ok := labels[want]; ok {
							want = label
						}
						// A principal that carries the uid placeholder renders
						// as the account it stands for (design §33, A33-19).
						if _, _, ok := placeholderServiceAccount(want); ok {
							want = principalText(want)
						}
						if !strings.Contains(text, want) {
							t.Errorf("fact %d (%s) binds %q, which its rendering does not show:\n%s", i, f.FactType(), want, text)
						}
					}
				}
			})
		}
	})
}

// shownFact is f without the one string a plan's rendering leaves out: a
// teardown's block (the install wizard's design, §5.7). It is hundreds of
// lines to paste into Cloud Shell, and would no longer paste indented or
// Go-quoted, as the rendering shows a fact's text. So the rendering says how
// many lines it has, its SHA-256, and that --confirm prints it before
// anything is erased; the JSON document holds it whole.
func shownFact(f plan.Fact) plan.Fact {
	if td, ok := f.(plan.TeardownFact); ok {
		td.Block = ""
		return td
	}
	return f
}

// TestTheTeardownBlockIsCountedNotPrinted: of a teardown's block the
// rendering shows the number of its lines, the last with a newline or
// without, and none of the lines; the hash and everything else the fact
// binds show, and the JSON document holds the block whole (shownFact).
func TestTheTeardownBlockIsCountedNotPrinted(t *testing.T) {
	const block = "sh <<'TEARDOWN' && true\n\tdelete-one 'pool-a' >&2\n\ndelete-two\nTEARDOWN\n"
	for name, tc := range map[string]struct{ block, want string }{
		"ending in a newline":      {block, "teardown: a block of 5 line(s), sha256 "},
		"ending without a newline": {strings.TrimSuffix(block, "\n"), "teardown: a block of 5 line(s), sha256 "},
		"one line":                 {"delete-one", "teardown: a block of 1 line(s), sha256 "},
	} {
		t.Run(name, func(t *testing.T) {
			sum := strings.Repeat("0123456789abcdef", 4)
			b := sampleBound(plan.TeardownFact{Type: plan.TypeTeardown, SHA256: sum, Block: tc.block, ProjectOrigin: "given"})
			text := renderPlan(t, b)
			if !strings.Contains(text, tc.want+sum) {
				t.Errorf("the rendering should hold %q:\n%s", tc.want+sum, text)
			}
			for line := range strings.Lines(tc.block) {
				if line = strings.TrimSpace(line); line != "" && strings.Contains(text, line) {
					t.Errorf("the rendering prints the block's line %q:\n%s", line, text)
				}
			}
			for _, want := range renderedValues(reflect.ValueOf(shownFact(b.Facts[0])), "") {
				if !strings.Contains(text, want) {
					t.Errorf("the fact binds %q, which its rendering does not show:\n%s", want, text)
				}
			}
			r, err := newPlanResult(&Env{}, b, planNow)
			if err != nil {
				t.Fatal(err)
			}
			if got := decodedBound(t, r.Document).Facts; !reflect.DeepEqual(got, b.Facts) {
				t.Errorf("the document's facts are %+v, want %+v", got, b.Facts)
			}
		})
	}
}

// renderedValues is the text a plan's rendering must hold for each value v
// binds (name is v's JSON name): every string but a fact's type, line by
// line, through terminalText; an amount of cents as amount prints it; every
// other number in decimal. A boolean prints as words, which the sample rows
// check both ways.
func renderedValues(v reflect.Value, name string) []string {
	var out []string
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			out = renderedValues(v.Elem(), name)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			f := v.Type().Field(i)
			if !f.IsExported() || f.Name == "Type" {
				continue
			}
			field, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			out = append(out, renderedValues(v.Field(i), field)...)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			out = append(out, renderedValues(v.Index(i), name)...)
		}
	case reflect.String:
		for _, line := range strings.Split(v.String(), "\n") {
			if line != "" {
				out = append(out, terminalText(line))
			}
		}
	case reflect.Int, reflect.Int32, reflect.Int64:
		if strings.HasSuffix(name, "_cents") {
			return []string{amount(v.Int())}
		}
		out = []string{strconv.FormatInt(v.Int(), 10)}
	}
	return out
}

// topField is the field of typ whose JSON name is the whole path p.
func topField(typ reflect.Type, p string) (reflect.StructField, bool) {
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name == p {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// boolAt is the value of the top-level boolean p in r's sample: the last
// fact of r's type in its plan.
func boolAt(r renderRow, p string) bool {
	for i := len(r.bound.Facts) - 1; i >= 0; i-- {
		v := reflect.ValueOf(r.bound.Facts[i])
		if v.Type() != r.typ {
			continue
		}
		f, _ := topField(r.typ, p)
		return v.FieldByIndex(f.Index).Bool()
	}
	return false
}

// TestPlanRenderingQuotesHostileText: a value from a manifest, the cluster
// or the record that would act on the terminal (an escape sequence, a
// carriage return, a bidi override) prints Go-quoted, never raw.
func TestPlanRenderingQuotesHostileText(t *testing.T) {
	const esc, bidi, cr = "pay\x1b[2Kments", "evil\u202etxt.exe", "a\rb"
	b := sampleBound(
		plan.RunFact{Type: plan.TypeRun, Namespace: "web", Apps: []plan.RunApp{{Name: "api",
			External: []plan.RunHost{{Host: bidi, Reason: esc}}, Public: []string{cr}}}},
		plan.NoticeFact{Type: plan.TypeNotice, Text: "line one\n" + cr},
		plan.WriteFact{Type: plan.TypeWrite, Kind: "ConfigMap", Namespace: esc, Name: bidi, Method: plan.WriteApply},
	)
	b.Target.Project = esc
	b.Target.Endpoint = bidi
	b.Options = []plan.Option{{Flag: "source", Value: cr}}
	text := renderPlan(t, b)
	for _, raw := range []string{"\x1b", "\u202e", "\r"} {
		if strings.Contains(text, raw) {
			t.Errorf("the rendering holds %q raw:\n%s", raw, text)
		}
	}
	for _, want := range []string{
		"project " + strconv.QuoteToGraphic(esc) + ",",
		"endpoint " + strconv.QuoteToGraphic(bidi) + " (",
		"--source=" + strconv.QuoteToGraphic(cr),
		"reaches " + strconv.QuoteToGraphic(bidi) + " (" + strconv.QuoteToGraphic(esc) + ")",
		"  " + strconv.QuoteToGraphic(cr) + "\n",
		"ConfigMap " + strconv.QuoteToGraphic(esc) + "/" + strconv.QuoteToGraphic(bidi),
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the rendering should hold %q:\n%s", want, text)
		}
	}

	// A block's message keeps its lines and escapes the rest, as an error does.
	blocked := sampleBound()
	blocked.Blocked = []plan.Block{{Kind: kindInternal, Message: "namespaces are missing:\n  " + esc}}
	text = renderPlan(t, blocked)
	if strings.Contains(text, "\x1b") {
		t.Errorf("a block's message prints an escape raw:\n%s", text)
	}
	if want := "blocked (internal): namespaces are missing:\n  " + output.ErrorText(esc) + "\n"; !strings.HasPrefix(text, want) {
		t.Errorf("the rendering begins %q, want %q", text, want)
	}

	// Every string of every fact type, and of the plan around it (row 81b,
	// M-M26A-MUT-04): a renderer that prints one field raw, a list among
	// them, fails here, whichever fact it is in.
	const hostile = "a\x1b[2Kb\u202ec"
	for _, r := range renderRows() {
		for i, f := range r.bound.Facts {
			v := reflect.New(reflect.TypeOf(f)).Elem()
			v.Set(reflect.ValueOf(f))
			setStrings(v, hostile)
			b := r.bound
			setStrings(reflect.ValueOf(&b).Elem(), hostile)
			b.Protocol = plan.Protocol
			b.Options = []plan.Option{{Flag: hostile, Value: hostile}}
			b.Facts = []plan.Fact{v.Interface().(plan.Fact)}
			text := renderPlan(t, b)
			if strings.Contains(text, "\x1b") || strings.Contains(text, "\u202e") {
				t.Errorf("%s, fact %d (%T): a value prints raw:\n%q", r.name, i, f, text)
			}
		}
	}
	// A fact this farcast has no words for prints its JSON, quoted too.
	text = renderPlan(t, sampleBound(unknownSample{Type: "unknown_sample", What: hostile}))
	if strings.Contains(text, "\x1b") || strings.Contains(text, "\u202e") {
		t.Errorf("a fact with no words prints a value raw:\n%q", text)
	}

	t.Run("the commands", hostileTextOnTheCommands)
}

// hostileTextOnTheCommands is TestPlanRenderingQuotesHostileText's rows for
// connect, redeploy and build (ADR 0023 M2.6b): a value from the command
// line that would act on the terminal, valid UTF-8, never prints raw. A
// --source that holds one is bound by connect's and redeploy's plans as an
// option, as the image's source and in the source-build notice, and each
// prints Go-quoted; build refuses such a value where it renders its
// documents, before any plan, and its refusal does not hold it either. And
// for kernel deploy, storage deploy, storage key pin and storage key rotate
// (M2.6c): a value from the cluster or the record they read.
func hostileTextOnTheCommands(t *testing.T) {
	const hostileDir = "/work/far\x1b[2Kcast\u202etxt"
	raw := func(s string) bool { return strings.Contains(s, "\x1b") || strings.Contains(s, "\u202e") }
	for _, dr := range deployRigs() {
		t.Run(dr.name, func(t *testing.T) {
			r := dr.rig(t)
			r.configure = func(d *fatlineDeployer) { d.findSource = func(dir string) (string, error) { return dir, nil } }
			text, errb, err := r.run(t, output.ModeHuman, "--source", hostileDir, "--plan")
			if err != nil {
				t.Fatalf("%s --source <hostile> --plan: %v", dr.name, err)
			}
			if raw(text) || raw(errb) {
				t.Errorf("%s's plan prints the directory raw:\n%q\n%q", dr.name, text, errb)
			}
			quoted := strconv.QuoteToGraphic(hostileDir)
			for _, want := range []string{
				"--source=" + quoted,
				"  a source build of " + quoted + ", with ",
				"notice: " + strconv.QuoteToGraphic(fmt.Sprintf(msgSourceBuildNotice, hostileDir)) + "\n",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("%s's plan should hold %q:\n%s", dr.name, want, text)
				}
			}
		})
	}
	// What deciding the images said, outside the plan, under --confirm
	// (review S-CSEC-4): a kept operator build whose recorded checkout
	// holds an escape is said Go-quoted after the comparison, as the plan
	// showed it, never raw.
	const hostileSource = "/src\x1b[2Jevil"
	keptHostile := recorded(func(m *config.InstanceMetadata) {
		recordFatLine(m, imageIn("fatline", "a"), config.SystemImage{Origin: config.OriginOperator, Go: "go1.27.5",
			Farcast: testVersion, BuiltAt: testBuiltAt, Source: hostileSource})
	})
	for _, dr := range deployRigs() {
		t.Run(dr.name+" --confirm", func(t *testing.T) {
			r := dr.rig(t, keptHostile)
			r.fb.resolveFn = tagOrDigest
			doc := r.plan(t)
			_, errb, err := r.run(t, output.ModeHuman, "--confirm", doc.Digest)
			if err != nil {
				t.Fatalf("%s --confirm: %v\n%s", dr.name, err, errb)
			}
			if quoted := strconv.QuoteToGraphic(hostileSource); raw(errb) || !strings.Contains(errb, quoted[1:len(quoted)-1]) {
				t.Errorf("%s --confirm should say the kept build's checkout Go-quoted, never raw:\n%q", dr.name, errb)
			}
		})
	}
	// And redeploy's question names a recorded image as it is shown
	// everywhere else: a deploy record that holds an escape, with no
	// provenance, is said Go-quoted in the replacement note and in the
	// change the operator is asked about; and so is the image it deploys
	// when the recorded registry holds one.
	t.Run("redeploy's question", func(t *testing.T) {
		const hostileImage = "registry.example/fat\x1b[2Jline@sha256:0000000000000000000000000000000000000000000000000000000000000000"
		r := newRedeployRig(t, recorded(func(m *config.InstanceMetadata) { recordDeployedImage(m, hostileImage) }))
		r.fb.resolveFn = tagOrDigest
		r.in = devNullTerminal
		_, errb, _ := r.run(t, output.ModeHuman)
		quoted := strconv.QuoteToGraphic(hostileImage)
		if raw(errb) || !strings.Contains(errb, "this replaces the image \"prod\" runs: "+quoted+" → ") ||
			!strings.Contains(errb, strconv.QuoteToGraphic("fatline: replacing "+hostileImage+" (its origin is not recorded on this machine).")+"\n") {
			t.Errorf("redeploy should name the recorded image Go-quoted in its note and its question, never raw:\n%q", errb)
		}

		const hostilePrefix = "us-central1-docker.pkg.dev/proj-1/farcast-\x1b[2Jprod"
		r = newRedeployRig(t, recorded(func(m *config.InstanceMetadata) {
			m.Registry.Prefix = hostilePrefix
			recordDeployedImage(m, imageIn("fatline", "1"))
		}))
		r.fb.resolveFn = tagOrDigest
		r.in = devNullTerminal
		_, errb, _ = r.run(t, output.ModeHuman)
		target := strconv.QuoteToGraphic(hostilePrefix + "/system/fatline@" + sha(tagDigest))
		if raw(errb) || !strings.Contains(errb, "this replaces the image \"prod\" runs: "+imageIn("fatline", "1")+" → "+target+".\n") {
			t.Errorf("redeploy should name the image it deploys Go-quoted in its question, never raw:\n%q", errb)
		}
	})
	// What the plans of the commands that read the cluster bind from it, or
	// from the record (ADR 0023 M2.6c): farcast-system's uid, which the
	// cluster answers and the header names, and, for kernel deploy, a
	// namespace the record meters that the cluster no longer has, which the
	// plan names in a notice. Each prints Go-quoted in the rendering, never
	// raw.
	t.Run("the commands that read the cluster", func(t *testing.T) {
		const hostileUID = "uid\x1b[2Jevil\u202etxt"
		const hostileNamespace = "gone\x1b[2Kns\u202e"
		for _, row := range readerPlans(t) {
			t.Run(row.String(), func(t *testing.T) {
				row.seed = func(s *kubetest.Server) {
					s.Put(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{
						"name": tcdeploy.DefaultNamespace, "uid": hostileUID}})
				}
				if row.name == "kernel deploy" {
					row.edit = func(m *config.InstanceMetadata) { m.Kernel.Namespaces = append(m.Kernel.Namespaces, hostileNamespace) }
				}
				_, dir := planFixture(t, row)
				_, text := runPlan(t, dir, row, output.ModeHuman)
				if raw(text) {
					t.Errorf("%s's plan prints a value raw:\n%q", row, text)
				}
				wants := []string{strconv.QuoteToGraphic(hostileUID)}
				if row.name == "kernel deploy" {
					wants = append(wants, "notice: "+terminalText(fmt.Sprintf(msgNoLongerMetering, hostileNamespace))+"\n")
				}
				for _, want := range wants {
					if !strings.Contains(text, want) {
						t.Errorf("%s's plan should hold %q:\n%s", row, want, text)
					}
				}
			})
		}
	})
	t.Run("run's deploy plan", runDeployHostileText)
	t.Run("build", func(t *testing.T) {
		dir := config.Dir(t.TempDir())
		meteringInstance(t, dir, "p42")
		fj, opened := &fakeJobs{}, 0
		c := buildPlanCmd(t, fj, &fakeBuilder{}, &opened, "--repo", "https://github.com/example/repo.git",
			"--app", "api\x1b[2K\u202e", "--builder-image", builderDigest, "--plan")
		env, out, errb := testEnvBoth(dir, output.ModeHuman)
		err := c.Run(t.Context(), env, []string{"p42"})
		if err == nil || raw(err.Error()) || out.Len() != 0 || raw(errb.String()) {
			t.Errorf("build --app <hostile> --plan = %v, printing %q %q; want it refused, nothing raw", err, out, errb)
		}
		if opened+len(fj.applied) != 0 {
			t.Errorf("opened the writer %d times and applied %d streams", opened, len(fj.applied))
		}
	})
}

// setStrings sets every exported string below v, but a fact's Type, to s.
func setStrings(v reflect.Value, s string) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() && v.Kind() == reflect.Pointer {
			setStrings(v.Elem(), s)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if f := v.Type().Field(i); f.IsExported() && f.Name != "Type" {
				setStrings(v.Field(i), s)
			}
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			setStrings(v.Index(i), s)
		}
	case reflect.String:
		v.SetString(s)
	}
}

// TestPlanDocumentCarriesTheBytesItsDigestCovers: a printed plan's bound
// member is exactly the canonical bytes, so hashing what was printed gives
// the printed digest (row 78). The plan holds <, > and &, which an encoder
// that escapes HTML would rewrite; and the document carries nothing else.
func TestPlanDocumentCarriesTheBytesItsDigestCovers(t *testing.T) {
	b := sampleBound(
		plan.ConfirmationFact{Type: plan.TypeConfirmation, From: "2026-11-01", To: "2026-11-02", AmountCents: 150, AsOfDay: "2026-11-16"},
		plan.NoticeFact{Type: plan.TypeNotice, Text: "Nothing to confirm: <b> & </b> > 0"},
	)
	env, out, _ := testEnvBoth("", output.ModeJSON)
	if err := printPlan(env, b, planNow); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Schema      int             `json:"schema"`
		Kind        string          `json:"kind"`
		GeneratedAt string          `json:"generated_at"`
		Digest      string          `json:"digest"`
		Bound       json.RawMessage `json:"bound"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("%v: %s", err, out.Bytes())
	}
	if got := plan.DigestOf(doc.Bound); got != doc.Digest {
		t.Errorf("the printed bound hashes to %s, the document says %s", got, doc.Digest)
	}
	if want := mustCanonical(t, b); string(doc.Bound) != want {
		t.Errorf("the printed bound is\n%s\nwant the canonical bytes\n%s", doc.Bound, want)
	}
	if !bytes.Contains(doc.Bound, []byte("<b> & </b> > 0")) {
		t.Errorf("the printed bound rewrote <, > or &: %s", doc.Bound)
	}
	if doc.Schema != plan.Schema || doc.Kind != plan.Kind || doc.GeneratedAt != plan.Time(planNow) {
		t.Errorf("the document opens %d %q %q", doc.Schema, doc.Kind, doc.GeneratedAt)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &members); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(members))
	for k := range members {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if want := []string{"bound", "digest", "generated_at", "kind", "schema", "seen"}; !slices.Equal(keys, want) {
		t.Errorf("the document's members are %v, want %v", keys, want)
	}

	// Every plan a command prints, run's deploy plans among them (ADR 0023
	// M2.6d).
	for _, row := range everyPlanShape(t) {
		_, dir := planFixture(t, row)
		doc, out := runPrintedPlan(t, dir, row, output.ModeJSON)
		if got := plan.DigestOf(doc.Bound); got != doc.Digest {
			t.Errorf("%s: the printed bound hashes to %s, the document says %s", row, got, doc.Digest)
		}
		if !strings.Contains(out, `"bound":`+string(doc.Bound)+"}") {
			t.Errorf("%s: the bound member is not printed as its bytes:\n%s", row, out)
		}
	}
}

// TestABlockedPlanIsRefusedWithItsKind: --plan prints a blocked plan and
// exits 0, its blocks first and, in place of the confirm line, the line
// saying --confirm would refuse it; its JSON carries the blocks. --confirm
// compares the digest first, then refuses with the first block's kind and
// message, exit 1 (A23-7). (ADR 0023 M2.6a: rows here print and confirm the
// plan; reader grant's blocked plan adds a row through the command.)
func TestABlockedPlanIsRefusedWithItsKind(t *testing.T) {
	msg := "instance \"atlas\" has no reader identity; run 'farcast reader init atlas'"
	b := sampleBound()
	b.ClusterIdentity, b.Target.SystemNamespaceUID = "none", ""
	b.Blocked = []plan.Block{
		blockOf(refuse(errCredentialMissing, "%s", msg)),
		{Kind: kindInternal, Message: "a second block"},
	}

	env, out, _ := testEnvBoth("", output.ModeHuman)
	err := printPlan(env, b, planNow)
	if exitCodeOf(err) != 0 {
		t.Fatalf("--plan of a blocked plan: %v (exit %d)", err, exitCodeOf(err))
	}
	text := out.String()
	digest := plan.DigestOf([]byte(mustCanonical(t, b)))
	if !strings.HasPrefix(text, "blocked (credential_missing): "+msg+"\nblocked (internal): a second block\n") {
		t.Errorf("the rendering does not begin with its blocks:\n%s", text)
	}
	if !strings.HasSuffix(text, "\ndigest: "+digest+"\nblocked: --confirm would refuse this plan (credential_missing)\n") {
		t.Errorf("the rendering does not end with its digest and the blocked line:\n%s", text)
	}
	if strings.Contains(text, "To do exactly this") {
		t.Errorf("a blocked plan offers a confirm line:\n%s", text)
	}

	env, out, _ = testEnvBoth("", output.ModeJSON)
	if err := printPlan(env, b, planNow); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Digest string `json:"digest"`
		Bound  struct {
			Facts   []json.RawMessage `json:"facts"`
			Blocked []plan.Block      `json:"blocked"`
		} `json:"bound"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Digest != digest || len(doc.Bound.Facts) != 0 || !slices.Equal(doc.Bound.Blocked, b.Blocked) {
		t.Errorf("the JSON plan is %s", out.Bytes())
	}

	err = confirmPlan(b, digest)
	if kindOf(classified(err)) != kindCredentialMissing || err.Error() != msg || exitCodeOf(err) != 1 {
		t.Errorf("--confirm of the blocked plan = %v (kind %s, exit %d), want its first block", err, kindOf(classified(err)), exitCodeOf(err))
	}
	err = confirmPlan(b, sampleDigest)
	if kindOf(classified(err)) != kindPlanChanged {
		t.Errorf("--confirm of a blocked plan whose digest changed = %v (kind %s), want plan_changed first", err, kindOf(classified(err)))
	}

	t.Run("reader grant", func(t *testing.T) {
		s, dir := planFixture(t, planCommandNamed(t, "reader grant", "no reader"))
		before := treeFiles(t, string(dir))
		stdout, stderr, code := farcastIn(t, dir, "reader", "grant", writeName, "--plan")
		if code != 0 || !strings.HasPrefix(stdout, "blocked (credential_missing): "+msg+"\n\n") ||
			!strings.HasSuffix(stdout, "\nblocked: --confirm would refuse this plan (credential_missing)\n") || strings.Contains(stdout, "To do exactly this") {
			t.Errorf("reader grant --plan of a blocked plan: exit %d, %q\n%s", code, stderr, stdout)
		}
		stdout, _, code = farcastIn(t, dir, "-o", "json", "reader", "grant", writeName, "--plan")
		doc := printedDocument(t, []byte(stdout))
		if got := decodedBound(t, doc); code != 0 || len(got.Facts) != 0 || !slices.Equal(got.Blocked, []plan.Block{{Kind: kindCredentialMissing, Message: msg}}) {
			t.Errorf("the JSON plan: exit %d, %s", code, stdout)
		}
		stdout, _, code = farcastIn(t, dir, "-o", "json", "reader", "grant", writeName, "--confirm", doc.Digest)
		var envelope struct {
			Error struct {
				Message string `json:"message"`
				Code    int    `json:"code"`
				Kind    string `json:"kind"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(stdout), &envelope); err != nil || code != 1 ||
			envelope.Error.Kind != kindCredentialMissing || envelope.Error.Message != msg || envelope.Error.Code != 1 {
			t.Errorf("reader grant --confirm of a blocked plan: exit %d, %s (%v)", code, stdout, err)
		}
		if len(s.Requests()) != 0 {
			t.Errorf("a blocked plan sent %d requests", len(s.Requests()))
		}
		sameFiles(t, "a blocked reader grant", before, treeFiles(t, string(dir)))
	})

	// The blocks of the commands that read the cluster (ADR 0023 M2.6c,
	// A23-18): kernel deploy's namespace the cluster lacks, and a keyring
	// behind the pin for storage deploy, storage key pin and storage key
	// rotate. Each plan begins with its one block, internal, and ends with
	// the blocked line and no confirm line; its --confirm recomputes it as
	// the reader and refuses with the block's kind and words, exit 1,
	// printing nothing, having opened no writer, provider, storage or
	// keyholder, sent nothing but the reader's reads, applied nothing and
	// written nothing.
	t.Run("the commands that read the cluster", func(t *testing.T) {
		for _, row := range []planCommand{
			planCommandNamed(t, "kernel deploy", "a missing namespace"),
			planCommandNamed(t, "storage deploy", "behind the pin"),
			planCommandNamed(t, "storage key pin", "behind the pin"),
			planCommandNamed(t, "storage key rotate", "behind the pin"),
		} {
			t.Run(row.String(), func(t *testing.T) {
				s, dir := planFixture(t, row)
				before := treeFiles(t, string(dir))
				doc, _ := runPlan(t, dir, row, output.ModeJSON)
				b := decodedBound(t, doc)
				if len(b.Blocked) != 1 || b.Blocked[0].Kind != kindInternal || len(b.Facts) != 0 {
					t.Fatalf("%s's plan blocks %+v with %d facts; want one internal block and none", row, b.Blocked, len(b.Facts))
				}
				block := b.Blocked[0]
				_, text := runPlan(t, dir, row, output.ModeHuman)
				first, _, _ := strings.Cut(block.Message, "\n")
				if !strings.HasPrefix(text, "blocked (internal): "+output.ErrorText(first)) ||
					!strings.HasSuffix(text, "\ndigest: "+doc.Digest+"\nblocked: --confirm would refuse this plan (internal)\n") ||
					strings.Contains(text, "To do exactly this") {
					t.Errorf("%s --plan of a blocked plan:\n%s", row, text)
				}

				cmd := withFlags(t, row.cmd(), append(slices.Clone(row.flags), "--confirm", doc.Digest)...)
				env, out, _ := testEnvBoth(dir, output.ModeJSON)
				err := cmd.Run(t.Context(), env, row.args)
				if err == nil || err.Error() != block.Message || kindOf(classified(err)) != kindInternal || exitCodeOf(err) != 1 {
					t.Errorf("%s --confirm of the blocked plan = %v (kind %s, exit %d); want its block", row, err, kindOf(classified(err)), exitCodeOf(err))
				}
				f := row.fakes
				if out.Len() != 0 || f.opened+f.writers+f.storages+f.keyholders != 0 {
					t.Errorf("%s --confirm of the blocked plan printed %q, and opened the provider %d times, the writer %d, storage %d and the keyholder %d",
						row, out, f.opened, f.writers, f.storages, f.keyholders)
				}
				onlyThePlansReads(t, row, s, consentConfirm)
				sameFiles(t, "a blocked "+row.name, before, treeFiles(t, string(dir)))
			})
		}
	})

	t.Run("run", runBlockedPlansAreRefusedWithTheirKind)

	// connect, redeploy and build have no block (A23-35 to A23-37): what
	// would stop them refuses before any plan is computed, so every plan
	// they print is unblocked and ends with its confirm line.
	t.Run("connect, redeploy and build never block", func(t *testing.T) {
		for _, row := range planCommands() {
			if !slices.Contains([]string{"connect", "redeploy", "build"}, row.name) {
				continue
			}
			_, dir := planFixture(t, row)
			doc, _ := runPlan(t, dir, row, output.ModeJSON)
			_, text := runPlan(t, dir, row, output.ModeHuman)
			if b := decodedBound(t, doc); len(b.Blocked) != 0 || !strings.Contains(text, "\nTo do exactly this: ") || strings.Contains(text, "blocked") {
				t.Errorf("%s's plan is blocked (%+v), or offers no confirm line:\n%s", row, b.Blocked, text)
			}
		}
	})
}

// TestBlockKindsAreErrorKinds: a block's kind is the kind the router gives
// the refusal, so it is always one of the closed set; its message is the
// refusal's own text. (ADR 0023 M2.6a: rows for the refusals blockOf is
// given; each command that blocks adds its own.)
func TestBlockKindsAreErrorKinds(t *testing.T) {
	for _, tc := range []struct {
		err  error
		kind string
	}{
		{refuse(errCredentialMissing, "instance %q has no reader identity", "atlas"), kindCredentialMissing},
		{fmt.Errorf("instance %q: namespaces are missing:\n  web", "atlas"), kindInternal},
		{fmt.Errorf("load instance %q: %w", "atlas", config.ErrNoInstanceRecord), kindNotFound},
		{fmt.Errorf("read: %w", tkube.ErrForbidden), kindForbidden},
		{withKind(kindPlanChanged, errors.New("moved")), kindPlanChanged},
		{withKind("", errors.New("a kind left empty")), kindInternal},
	} {
		b := blockOf(tc.err)
		if b.Kind != tc.kind || b.Message != tc.err.Error() {
			t.Errorf("blockOf(%v) = %+v, want kind %s", tc.err, b, tc.kind)
		}
		if !slices.Contains(errorKinds, b.Kind) {
			t.Errorf("blockOf(%v) has the kind %q, which is not an error kind", tc.err, b.Kind)
		}
	}

	// storage deploy's, storage key pin's and storage key rotate's blocks, a
	// keyring behind the pin, as their plans raise them (A23-18): internal,
	// with nothing read after.
	// Each block is the command's own refusal, word for word as it says
	// what it did not do.
	for _, tc := range []struct {
		row     planCommand
		refusal string
	}{
		{planCommandNamed(t, "storage deploy", "behind the pin"), "so nothing was deployed"},
		{planCommandNamed(t, "storage key pin", "behind the pin"), "Nothing was written"},
		{planCommandNamed(t, "storage key rotate", "behind the pin"), "so nothing was rotated"},
	} {
		row, refusal := tc.row, tc.refusal
		_, dir := planFixture(t, row)
		doc, _ := runPlan(t, dir, row, output.ModeJSON)
		b := decodedBound(t, doc)
		if len(b.Blocked) != 1 || b.Blocked[0].Kind != kindInternal || !strings.HasPrefix(b.Blocked[0].Message, "this keyring is behind the instance's key pin") ||
			!strings.Contains(b.Blocked[0].Message, refusal) || len(b.Facts) != 0 {
			t.Errorf("%s blocks %+v with %d facts; want one internal block, the keyring behind the pin saying %q, and no facts", row, b.Blocked, len(b.Facts), refusal)
		}
	}

	// kernel deploy's block, a namespace --namespaces names that the cluster
	// lacks, as its plan raises it (A23-18): internal, in the refusal's own
	// words.
	{
		row := planCommandNamed(t, "kernel deploy", "a missing namespace")
		_, dir := planFixture(t, row)
		doc, _ := runPlan(t, dir, row, output.ModeJSON)
		want := plan.Block{Kind: kindInternal, Message: fmt.Sprintf(msgNoSuchNamespace, "web")}
		if blocked := decodedBound(t, doc).Blocked; !slices.Equal(blocked, []plan.Block{want}) || !slices.Contains(errorKinds, blocked[0].Kind) {
			t.Errorf("%s blocks %+v; want %+v, an error kind", row, blocked, want)
		}
	}

	// run's blocks (ADR 0023 M2.6d), as its fetch plan and its deploy plan
	// raise them: each kind an error kind, each message the refusal's own.
	for _, tc := range runBlocks(t) {
		_, dir := planFixture(t, tc.row)
		doc, _ := runPrintedPlan(t, dir, tc.row, output.ModeJSON)
		blocked := decodedBound(t, doc).Blocked
		if len(blocked) != 1 || blocked[0].Kind != tc.kind || !slices.Contains(errorKinds, blocked[0].Kind) || !strings.Contains(blocked[0].Message, tc.phrase) {
			t.Errorf("%s blocks %+v; want one %s block, an error kind, saying %q", tc.row, blocked, tc.kind, tc.phrase)
		}
	}

	// reader grant's blocks, as its plan raises them.
	for name, edit := range map[string]func(m *config.InstanceMetadata){
		"no reader":              func(m *config.InstanceMetadata) { m.Reader = nil },
		"no key id":              func(m *config.InstanceMetadata) { m.Reader.KeyID = "" },
		"not the derived reader": func(m *config.InstanceMetadata) { m.Reader.Email = "writer@kubetest.invalid" },
	} {
		row := planCommandNamed(t, "reader grant", "no reader")
		row.edit = edit
		_, dir := planFixture(t, row)
		doc, _ := runPlan(t, dir, row, output.ModeJSON)
		blocked := decodedBound(t, doc).Blocked
		if len(blocked) != 1 || blocked[0].Kind != kindCredentialMissing || !slices.Contains(errorKinds, blocked[0].Kind) {
			t.Errorf("reader grant with %s blocks %+v; want one credential_missing block", name, blocked)
		}
	}
}

// TestConfirmRefusesAChangedPlan: --confirm executes only the plan whose
// digest it was given; a plan that changed since is refused with
// plan_changed, exit 1, design §9.2's text naming both digests (row 74).
// (ADR 0023 M2.6a: rows here compare the plans; each command adds rows
// that change what its plan binds between --plan and --confirm.)
func TestConfirmRefusesAChangedPlan(t *testing.T) {
	meter := plan.MeterFact{Type: plan.TypeMeter, Add: []string{"extra"}, MeteredAfter: []string{"extra", "farcast-system"}}
	before := sampleBound(meter)
	given := plan.DigestOf([]byte(mustCanonical(t, before)))
	if err := confirmPlan(before, given); err != nil {
		t.Fatalf("--confirm of the same plan: %v", err)
	}

	for name, change := range map[string]func(*plan.Bound){
		"a fact": func(b *plan.Bound) {
			b.Facts = []plan.Fact{plan.MeterFact{Type: plan.TypeMeter, Add: []string{"other"}}}
		},
		"the target": func(b *plan.Bound) { b.Target.Project = "proj-other" },
		"an option":  func(b *plan.Bound) { b.Options = []plan.Option{{Flag: "remove", Value: "true"}} },
		"the stamp":  func(b *plan.Bound) { b.FarCast.Commit = "c-other" },
	} {
		after := sampleBound(meter)
		change(&after)
		now := plan.DigestOf([]byte(mustCanonical(t, after)))
		err := confirmPlan(after, given)
		want := "the plan for this command is now " + now + ", not the " + given + " given to --confirm: " +
			"something it binds has changed since the plan was made; run it with --plan to review the new one. Nothing was written."
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindPlanChanged || exitCodeOf(err) != 1 {
			t.Errorf("%s changed: --confirm = %v (kind %s, exit %d), want %q", name, err, kindOf(classified(err)), exitCodeOf(err), want)
		}
	}

	// Each command's plan, changed between --plan and --confirm by its
	// record: refused plan_changed, exit 1, naming both digests, with
	// nothing sent but a plan's reads as the reader, run or written. Through
	// the router, connect, redeploy and kernel deploy carry no components (a
	// test binary is not a release), so they plan a build of this checkout;
	// what the registry answers is changed below, on a release.
	for _, tc := range []struct {
		row    planCommand
		change func(m *config.InstanceMetadata)
		// changeCluster, when set, changes what the plan read in the
		// cluster instead.
		changeCluster func(s *kubetest.Server)
	}{
		{row: planCommandNamed(t, "kernel meter", "add"), change: func(m *config.InstanceMetadata) {
			m.Kernel.Namespaces = append(m.Kernel.Namespaces, "other")
		}},
		{row: planCommandNamed(t, "kernel confirm", "a window"), change: func(m *config.InstanceMetadata) {
			m.Kernel.Confirmations = []config.KernelConfirmation{{Start: day(planMonth(3)), End: day(planMonth(4)), USD: 1}}
		}},
		{row: planCommandNamed(t, "reader grant", "a recorded reader"), change: func(m *config.InstanceMetadata) {
			m.Kernel.Namespaces = append(m.Kernel.Namespaces, "web")
		}},
		// Through the router, with the deployer's defaults faked: connect's
		// cost fact binds the limit.
		{row: planCommandNamed(t, "connect", "first deploy"), change: func(m *config.InstanceMetadata) {
			m.CostLimit.Amount = 75
		}},
		// redeploy's image fact binds the image the record says FatLine runs.
		{row: planCommandNamed(t, "redeploy", "the carried images"), change: func(m *config.InstanceMetadata) {
			recordDeployedImage(m, m.Registry.Prefix+"/system/fatline@"+sha("0"))
		}},
		// build's binds the builder the instance recorded, which runs today.
		{row: planCommandNamed(t, "build", "a named builder"), change: func(m *config.InstanceMetadata) {
			m.Toolchain = &config.Toolchain{Builder: builderDigest}
		}},
		// kernel deploy's cost fact binds the limit; it reads the cluster as
		// the reader, and the writer never opens.
		{row: planCommandNamed(t, "kernel deploy", "the carried image"), change: func(m *config.InstanceMetadata) {
			m.CostLimit.Amount = 75
		}},
		// storage deploy's cost fact binds the limit too; it reads the pin
		// and the cluster as the reader.
		{row: planCommandNamed(t, "storage deploy", "the recorded bucket"), change: func(m *config.InstanceMetadata) {
			m.CostLimit.Amount = 75
		}},
		// storage key pin's pin fact binds the pin it read: another writer
		// put one there since.
		{row: planCommandNamed(t, "storage key pin", "a pin to write"), changeCluster: pinSeeded(pinRetiringForeign)},
		// storage key rotate's pins bind the pin it read, too.
		{row: planCommandNamed(t, "storage key rotate", "with a keyholder"), changeCluster: pinSeeded(pinRetiringForeign)},
		// And its rotation fact binds the keyholder's replicas.
		{row: planCommandNamed(t, "storage key rotate", "with a keyholder"), change: func(m *config.InstanceMetadata) {
			m.Keyholder.Replicas = 3
		}},
		// run's fetch plan's cost fact binds the limit (ADR 0023 M2.6d). A
		// digest that is not the fetch plan's is a deploy plan's: --confirm
		// reads, as the reader, the fetch Job the new fetch plan names, and
		// no fetch has run, so it says the fetch stage changed or its Job is
		// gone (A23-47).
		{row: planCommandNamed(t, "run", "the images named"), change: func(m *config.InstanceMetadata) {
			m.CostLimit.Amount = 75
		}},
	} {
		t.Run(tc.row.String(), func(t *testing.T) {
			pinPlanClock(t)
			pinRunClock(t)
			fakeDeployDefaults(t)
			s, dir := planFixture(t, tc.row)
			wc := writeCommand{name: tc.row.name, args: tc.row.args, flags: tc.row.flags}
			planned := func() string {
				stdout, stderr, code := runLine(commandLine(dir, wc, "-o", "json", "--plan"))
				if code != 0 {
					t.Fatalf("--plan: exit %d, %s", code, stderr)
				}
				return printedDocument(t, []byte(stdout)).Digest
			}
			given := planned()
			if tc.changeCluster != nil {
				tc.changeCluster(s)
			} else if _, err := dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
				tc.change(m)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			now := planned()
			before := treeFiles(t, string(dir))
			stdout, _, code := runLine(commandLine(dir, wc, "-o", "json", "--confirm", given))
			want := "the plan for this command is now " + now + ", not the " + given + " given to --confirm: " +
				"something it binds has changed since the plan was made; run it with --plan to review the new one. Nothing was written."
			if tc.row.stage == "fetch" {
				want = "the plan's fetch stage changed, or the fetch Job its deploy plan read is gone (a fetch Job is kept 15 minutes after it finishes); " +
					"run the same command with --plan instead of --confirm"
			}
			var envelope struct {
				Error struct {
					Message string `json:"message"`
					Kind    string `json:"kind"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(stdout), &envelope); err != nil || code != 1 || envelope.Error.Kind != kindPlanChanged || envelope.Error.Message != want {
				t.Errorf("--confirm of the old plan: exit %d, %s (%v); want plan_changed, %q", code, stdout, err, want)
			}
			onlyThePlansReads(t, tc.row, s, consentConfirm)
			sameFiles(t, "a changed plan", before, treeFiles(t, string(dir)))
		})
	}

	// run's deploy plan binds the egress policy at the resourceVersion it
	// read (ADR 0023 M2.6d).
	t.Run("run's deploy plan", runDeployPlanChangedByThePolicy)

	// connect's and redeploy's image facts bind what the registry's version
	// tag answered, as a release farcast that carries its components asks
	// it: holding the carried image when planned (a reuse), and gone when
	// confirmed (a push). Refused plan_changed before the writer opens, with
	// nothing minted, ensured, pushed or applied.
	for _, dr := range deployRigs() {
		t.Run(dr.name+"/the version tag gone", func(t *testing.T) {
			r := dr.rig(t)
			given := r.plan(t).Digest
			r.fb.resolveFn = notFoundForTags
			now := r.plan(t).Digest
			before := r.files(t)
			_, _, err := r.run(t, output.ModeJSON, "--confirm", given)
			want := "the plan for this command is now " + now + ", not the " + given + " given to --confirm: " +
				"something it binds has changed since the plan was made; run it with --plan to review the new one. Nothing was written."
			if err == nil || err.Error() != want || kindOf(classified(err)) != kindPlanChanged || exitCodeOf(err) != 1 {
				t.Errorf("%s --confirm after the tag moved = %v (kind %s); want plan_changed, %q", dr.name, err, kindOf(classified(err)), want)
			}
			if r.writers+r.dials+len(r.fp.ensured)+len(r.fb.embedded)+len(r.fb.built)+len(r.fc.applied) != 0 {
				t.Errorf("opened the writer %d times, dialled %d, ensured %d, pushed %d, built %d, applied %d",
					r.writers, r.dials, len(r.fp.ensured), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied))
			}
			sameFiles(t, "a plan whose tag moved", before, r.files(t))
		})
	}
}

// copyConfigDir is a second config directory holding a copy of every file
// under src, at the same modes: the same instances, as another machine's
// directory, or a backup, would hold them.
func copyConfigDir(t *testing.T, src config.Dir) config.Dir {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "other")
	err := filepath.WalkDir(string(src), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(string(src), p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, info.Mode().Perm())
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(to, data, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
	return config.Dir(dst)
}

// confirmRefusedAsChanged runs row's --confirm of digest against dir, as
// the row's command with its own seams, and fails t unless it is refused
// plan_changed, exit 1, design §9.2's text naming the digest given, printing
// nothing, having opened no writer, storage or keyholder, ensured, built or
// pushed nothing, sent nothing to s but a plan's reads as the reader, and
// written nothing under dir.
func confirmRefusedAsChanged(t *testing.T, row planCommand, s *kubetest.Server, dir config.Dir, digest string) {
	t.Helper()
	before := treeFiles(t, string(dir))
	cmd := withFlags(t, row.cmd(), append(slices.Clone(row.flags), "--confirm", digest)...)
	env, out, _ := testEnvBoth(dir, output.ModeJSON)
	err := cmd.Run(t.Context(), env, row.args)
	if err == nil || kindOf(classified(err)) != kindPlanChanged || exitCodeOf(err) != 1 ||
		!strings.HasPrefix(err.Error(), "the plan for this command is now sha256:") || !strings.Contains(err.Error(), ", not the "+digest+" given to --confirm: ") {
		t.Errorf("%s --confirm of the plan = %v (kind %s, exit %d); want plan_changed, naming %s", row, err, kindOf(classified(err)), exitCodeOf(err), digest)
	}
	if out.Len() != 0 {
		t.Errorf("%s --confirm of a plan that changed printed %q", row, out)
	}
	if f := row.fakes; f != nil && (f.writers+f.storages+f.keyholders+f.dialled != 0 || len(f.provider.ensured)+len(f.builder.built)+len(f.builder.embedded) != 0) {
		t.Errorf("%s --confirm of a plan that changed opened the writer %d times, storage %d, the keyholder %d, dialled %d, "+
			"and ensured %d registries, built %d and pushed %d images", row, f.writers, f.storages, f.keyholders, f.dialled,
			len(f.provider.ensured), len(f.builder.built), len(f.builder.embedded))
	}
	onlyThePlansReads(t, row, s, consentConfirm)
	sameFiles(t, row.String()+" --confirm of a plan that changed", before, treeFiles(t, string(dir)))
}

// ADR 0023 M2.6 (design §9.3, row 77): a plan binds the instance's target,
// and its project among it. A plan reviewed against one config directory is
// confirmed against a second that holds a copy of every file of the first,
// the record's project alone changed: the recomputed plan is another, so
// --confirm refuses it plan_changed and nothing is opened, sent or written.
// kernel meter reads no cluster; storage key pin, kernel deploy and run's
// deploy plan (ADR 0023 M2.6d) read it as the reader, both directories
// naming the same one.
func TestPlanFromAnotherConfigDirIsRefused(t *testing.T) {
	for _, row := range []planCommand{
		planCommandNamed(t, "kernel meter", "add"),
		planCommandNamed(t, "storage key pin", "a pin to write"),
		planCommandNamed(t, "kernel deploy", "the carried image"),
		runDeployRowNamed(t, "deploy into a metered namespace"),
	} {
		t.Run(row.String(), func(t *testing.T) {
			s, dir := planFixture(t, row)
			digest := planDigest(t, dir, row)
			other := copyConfigDir(t, dir)
			if _, err := other.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
				m.Project = "proj-test2"
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			confirmRefusedAsChanged(t, row, s, other, digest)
			if applied := len(appliedRequests(s)); applied != 0 {
				t.Errorf("a plan confirmed against another directory: applied %d documents", applied)
			}
		})
	}
}

// ADR 0023 M2.6 (design §9.3): a plan binds the record's creation time. An
// instance released and installed again under the same name, project,
// region and cluster records a new one, so a plan made before is refused
// plan_changed by --confirm after, with nothing opened, sent or written.
// run's deploy plan (M2.6d) is computed again as the reader, and refused.
func TestPlanAfterReinstallIsRefused(t *testing.T) {
	for _, row := range []planCommand{
		planCommandNamed(t, "kernel meter", "add"),
		planCommandNamed(t, "storage key pin", "a pin to write"),
		runDeployRowNamed(t, "deploy into a metered namespace"),
	} {
		t.Run(row.String(), func(t *testing.T) {
			s, dir := planFixture(t, row)
			digest := planDigest(t, dir, row)
			if _, err := dir.UpdateInstanceMetadata(writeName, func(m *config.InstanceMetadata) error {
				m.CreatedAt = m.CreatedAt.Add(24 * time.Hour)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			confirmRefusedAsChanged(t, row, s, dir, digest)
			if applied := len(appliedRequests(s)); applied != 0 {
				t.Errorf("a plan confirmed after a reinstall: applied %d documents", applied)
			}
		})
	}
}

// ADR 0023 M2.6 (design §9.3, row 77): a plan that reads the cluster binds
// farcast-system's uid. The same record, its cluster's farcast-system
// replaced between --plan and --confirm — kubetest seeded again with
// another uid — is another cluster: --confirm, recomputing as the reader,
// refuses plan_changed before the writer opens, for every command whose plan
// reads it: run's deploy plan among them (ADR 0023 M2.6d), whose digest is
// read as the reader alone (runDeployDigest), and whose binding of the uid
// TestRunDeployConfirmNeverWritesTheFetchAgain shows.
func TestPlanAgainstAReplacedSystemNamespaceIsRefused(t *testing.T) {
	for _, row := range append(readerPlans(t), runDeployRowNamed(t, "deploy into a metered namespace")) {
		t.Run(row.String(), func(t *testing.T) {
			s, dir := planFixture(t, row)
			var digest string
			if row.stage == "deploy" {
				digest = runDeployDigest(t, dir, row, nil)
			} else {
				doc, _ := runPlan(t, dir, row, output.ModeJSON)
				if got := decodedBound(t, doc).Target.SystemNamespaceUID; got != planSystemUID {
					t.Fatalf("%s's plan binds farcast-system's uid %q; want %q", row, got, planSystemUID)
				}
				digest = doc.Digest
			}
			s.Put(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{
				"name": tcdeploy.DefaultNamespace, "uid": "00000000-0000-4000-8000-0000000000a2"}})
			confirmRefusedAsChanged(t, row, s, dir, digest)
			if applied := len(appliedRequests(s)); applied != 0 {
				t.Errorf("a plan confirmed against a replaced farcast-system: applied %d documents", applied)
			}
		})
	}
}

// unknownSample is a fact type the rendering has no words for.
type unknownSample struct {
	Type string `json:"type"`
	What string `json:"what"`
}

func (unknownSample) FactType() string { return "unknown_sample" }

// TestFactsRenderInTheirOrder: the facts render in the order the plan binds
// them, whatever they are, and a fact type the rendering has no words for is
// still shown in full, as its JSON. ADR 0023 M2.9a removed the rule that put
// an irreversible fact first, with migrate's, the only one (design A37-12).
func TestFactsRenderInTheirOrder(t *testing.T) {
	notice := plan.NoticeFact{Type: plan.TypeNotice, Text: "a notice"}
	r := planResult{typed: sampleBound(notice, unknownSample{Type: "unknown_sample", What: "x <y>"}), confirm: "To do exactly this: …"}
	var w bytes.Buffer
	if err := r.Human(&w); err != nil {
		t.Fatal(err)
	}
	if want := "\n\nnotice: a notice\nfact unknown_sample: {\"type\":\"unknown_sample\",\"what\":\"x <y>\"}\n\ndigest: "; !strings.Contains(w.String(), want) {
		t.Errorf("the facts are not in their order, or the unknown one is not its JSON:\n%s", w.String())
	}

	r.typed = sampleBound(&unknownSample{Type: "unknown_sample", What: "z"}, notice)
	w.Reset()
	if err := r.Human(&w); err != nil {
		t.Fatal(err)
	}
	if want := "\n\nfact unknown_sample: {\"type\":\"unknown_sample\",\"what\":\"z\"}\nnotice: a notice\n\ndigest: "; !strings.Contains(w.String(), want) {
		t.Errorf("the facts are not in their order:\n%s", w.String())
	}
}

// What a command found out beside its plan is shown with it, in both forms, and
// changes neither the digest nor the bytes it covers.
func TestAPlanShowsWhatWasSeenBesideIt(t *testing.T) {
	b := sampleBound(plan.NoticeFact{Type: plan.TypeNotice, Text: "the notice"})
	const seen = "farcast.example has an A record of another address"
	var digests []string
	for _, lines := range [][]string{nil, {seen, "a second line\x1b[2J"}} {
		env, out, _ := testEnvBoth("", output.ModeJSON)
		if err := printPlanSeen(env, b, planNow, lines); err != nil {
			t.Fatal(err)
		}
		var doc plan.Document
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Seen == nil || len(doc.Seen) != len(lines) {
			t.Errorf("the document's seen is %#v, want %d lines", doc.Seen, len(lines))
		}
		digests = append(digests, doc.Digest)

		env, out, _ = testEnvBoth("", output.ModeHuman)
		if err := printPlanSeen(env, b, planNow, lines); err != nil {
			t.Fatal(err)
		}
		text := out.String()
		if strings.Contains(text, "seen just now") != (len(lines) > 0) || strings.Contains(text, "\x1b") {
			t.Errorf("the plan with %d lines beside it reads:\n%q", len(lines), text)
		}
		if len(lines) > 0 && !strings.Contains(text, "\nseen just now, and no part of what the digest confirms:\n  "+seen+"\n") {
			t.Errorf("the plan does not show what was seen:\n%s", text)
		}
	}
	if digests[0] != digests[1] {
		t.Errorf("what was seen changed the digest: %v", digests)
	}
}
