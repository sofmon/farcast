package cli

// ADR 0024 M3b.5, from package cli: the bucket prefix FarCast passes to the
// setup block's storage condition (setupblock.Instance.BucketPrefix, which
// install wires as datasphere.BucketNamePrefix since M3b.14) is the prefix
// of every bucket FarCast mints and acts on. Since M3b.13 release.go calls
// setupblock, for its teardown block, and since M3b.14 installsetup.go
// does, for install's setup and --abandon's teardown; the files that import
// it are those setupblock/imports_test.go lists.

import (
	"crypto/rand"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
)

// TestM3b5BucketPrefixIsTheOneFarCastMints: datasphere.BucketNamePrefix,
// which FarCast passes as the setup block's BucketPrefix, equals gcs's
// bucketNamePrefix (datasphere/internal/providers/gcs/gcs.go, read from its
// source, since the package is internal to datasphere) and the prefix of
// bucketNameShape (storagedeploy.go), the only bucket names a printed
// command takes; every name datasphere mints begins with it; and the setup
// block's storage condition scopes the writer's storage role to exactly it,
// the one place a block names farcast (R20).
func TestM3b5BucketPrefixIsTheOneFarCastMints(t *testing.T) {
	prefix := datasphere.BucketNamePrefix
	path := filepath.Join(ambientScanRoot(t), "datasphere", "internal", "providers", "gcs", "gcs.go")
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var gcs []string
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range vs.Names {
			if name.Name != "bucketNamePrefix" || i >= len(vs.Values) {
				continue
			}
			if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				v, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				gcs = append(gcs, v)
			}
		}
		return true
	})
	if len(gcs) != 1 || gcs[0] != prefix {
		t.Errorf("gcs.go's bucketNamePrefix is %q, want datasphere.BucketNamePrefix, %q", gcs, prefix)
	}
	if !strings.HasPrefix(bucketNameShape.String(), "^"+regexp.QuoteMeta(prefix)) ||
		!bucketNameShape.MatchString(prefix+"abc-0123abcd") || bucketNameShape.MatchString("x"+prefix+"abc-0123abcd") {
		t.Errorf("storagedeploy.go's bucketNameShape, %s, does not take exactly the names that begin with %q", bucketNameShape, prefix)
	}
	minted, err := datasphere.MintBucketName("m3b5-instance")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(minted, prefix) || !bucketNameShape.MatchString(minted) {
		t.Error("a minted bucket name does not begin with the prefix")
	}

	draw := func(kind devicekey.ObjectKind) string {
		id, err := devicekey.NewObjectID(kind, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	inst := setupblock.Instance{
		Project: "proj-0001x", Pool: draw(devicekey.PoolID), ReaderAccount: draw(devicekey.ServiceAccountID),
		WriterAccount: draw(devicekey.ServiceAccountID), NodeAccount: draw(devicekey.ServiceAccountID),
		ConditionTitle: draw(devicekey.ConditionTitle), BucketPrefix: prefix,
	}
	b, err := setupblock.InstancePart(inst)
	if err != nil {
		t.Fatalf("the setup block refuses datasphere's prefix: %v", err)
	}
	scope := `resource.name.startsWith("projects/_/buckets/` + prefix + `")`
	if strings.Count(b.Text, scope) != 1 {
		t.Error("the setup block's storage condition does not scope the writer's storage role to the prefix")
	}
	if strings.Count(strings.ToLower(b.Text), "farcast") != strings.Count(b.Text, scope)*strings.Count(prefix, "farcast") {
		t.Error("the setup block names farcast outside its storage condition")
	}
}
