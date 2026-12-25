package routes

import (
	"strings"
	"testing"
)

const testRepo = "https://git.example/team/shop"

func originOf(t testing.TB, instance, namespace, repository, manifestPath string) string {
	t.Helper()
	o, err := Origin(instance, namespace, repository, manifestPath)
	if err != nil {
		t.Fatalf("Origin(%q, %q, %q, %q): %v", instance, namespace, repository, manifestPath, err)
	}
	if !ValidOrigin(o) {
		t.Fatalf("Origin(%q, %q, %q, %q) = %q, which ValidOrigin refuses", instance, namespace, repository, manifestPath, o)
	}
	return o
}

// These digests go into the labels of running Pods and into route records. They
// were computed with another program (SHA-256 and base32 in Python), not with
// this one. If this test fails, the change closes every published site until it
// is published again: do not write the new values here to make it pass.
func TestOriginStaysAsItIs(t *testing.T) {
	for _, c := range []struct{ instance, namespace, repository, manifest, want string }{
		{"atlas", "shop", "https://git.example/team/shop", "", "b3mgnl54hczymu2tv7jiwlsci7ykr62622ozwhb6hhwbfjzo4jkq"},
		{"atlas", "shop", "https://git.example/team/shop", "deploy/farcast", "bvvi3a7xikkpvidst2jlwcuys3bm4bkekpcvehopapoyhevmf3ea"},
		{"atlas", "shop", "https://git.example:8443/Team/My%20Shop.git", "farcast", "5ubymmrm3go2va4pevj4fyregeoxnceuondzgm2lhgtkntza3w2q"},
		{"boreas", "site", "https://github.com/example/site", "./farcast", "7mk7zqcijpef5kzjpebywdxwqrxdenchn7zbalbxricu66w3a47a"},
	} {
		if got := originOf(t, c.instance, c.namespace, c.repository, c.manifest); got != c.want {
			t.Errorf("Origin(%q, %q, %q, %q) = %s, want %s", c.instance, c.namespace, c.repository, c.manifest, got, c.want)
		}
	}
}

func TestOneRepositoryHasOneOrigin(t *testing.T) {
	want := originOf(t, "atlas", "shop", testRepo, "")
	for _, repo := range []string{
		testRepo + "/", testRepo + "//", testRepo + ".git", testRepo + ".git/", " " + testRepo + "\n",
		"https://git.example:443/team/shop", "https://git.example:/team/shop", "https://GIT.Example/team/shop",
		"HTTPS://git.example/team/shop", "https://user:token@git.example/team/shop", "https://token@git.example/team/shop.git",
		"https://git.example/%74eam/shop", "https://git.example/team/shop%2Egit",
	} {
		if got := originOf(t, "atlas", "shop", repo, ""); got != want {
			t.Errorf("%q has another origin than %q", repo, testRepo)
		}
	}
	for _, manifest := range []string{"farcast", "./farcast", "/farcast", "./deploy/../farcast", ".//farcast"} {
		if got := originOf(t, "atlas", "shop", testRepo, manifest); got != want {
			t.Errorf("the manifest path %q has another origin than the default one", manifest)
		}
	}
}

func TestSameRepository(t *testing.T) {
	const plain = "https://git.example/team/site"
	for repo, want := range map[string]bool{
		plain: true, "https://user:secret@GIT.example:443/team/si%74e.git/": true,
		"https://git.example/Team/site": false, "https://git.example:8443/team/site": false, "https://git.example/team//site": false, "": false,
	} {
		if SameRepository(plain, repo) != want || SameRepository(repo, plain) != want {
			t.Errorf("SameRepository says %v for %q", !want, repo)
		}
	}
	if SameRepository("https://git.example/team//site", "https://git.example/team//site") {
		t.Error("two addresses without a plain form pass as one repository")
	}
}

func TestEverythingElseHasAnotherOrigin(t *testing.T) {
	type parts struct{ instance, namespace, repository, manifest string }
	seen := map[string]parts{}
	for _, p := range []parts{
		{"atlas", "shop", testRepo, ""},
		{"boreas", "shop", testRepo, ""},
		{"atlas", "shop2", testRepo, ""},
		{"Atlas", "shop", testRepo, ""},
		{"atlas", "shop", "https://git.example/team/Shop", ""},
		{"atlas", "shop", "https://git.example/team/shop2", ""},
		{"atlas", "shop", "https://git.example/other/shop", ""},
		{"atlas", "shop", "https://git.example/team/shop.git.git", ""},
		{"atlas", "shop", "https://git.example/team/shop%2520", ""},
		{"atlas", "shop", "https://git.example/team/shop%20", ""},
		{"atlas", "shop", "https://git.example:8443/team/shop", ""},
		{"atlas", "shop", "https://git2.example/team/shop", ""},
		{"atlas", "shop", "https://10.0.0.1/team/shop", ""},
		{"atlas", "shop", testRepo, "Farcast"},
		{"atlas", "shop", testRepo, "deploy/farcast"},
		// The same letters, divided in another way.
		{"atlass", "hop", testRepo, ""},
		{"atla", "sshop", testRepo, ""},
		{"atlas", "shop", testRepo + "/farcast", "farcast"},
		{"atlas", "shop", testRepo, "farcast/farcast"},
	} {
		o := originOf(t, p.instance, p.namespace, p.repository, p.manifest)
		if other, ok := seen[o]; ok {
			t.Errorf("%+v and %+v have one origin", p, other)
		}
		seen[o] = p
	}
}

func TestOriginRefuses(t *testing.T) {
	for _, c := range []struct{ name, instance, namespace, repository, manifest, want string }{
		{"no instance", "", "shop", testRepo, "", "instance"},
		{"no namespace", "atlas", "", testRepo, "", "namespace"},
		{"no repository", "atlas", "shop", " ", "", "missing"},
		{"http", "atlas", "shop", "http://git.example/team/shop", "", "https://"},
		{"ssh", "atlas", "shop", "ssh://git@git.example/team/shop", "", "https://"},
		{"no scheme", "atlas", "shop", "git.example/team/shop", "", "https://"},
		{"no slashes", "atlas", "shop", "https:git.example/team/shop", "", "https://"},
		{"no host", "atlas", "shop", "https:///team/shop", "", "does not name a server"},
		{"no path", "atlas", "shop", "https://git.example/", "", "no repository on it"},
		{"no path at all", "atlas", "shop", "https://git.example", "", "no repository on it"},
		{"a query", "atlas", "shop", testRepo + "?a=b", "", "a ? or a #"},
		{"an empty query", "atlas", "shop", testRepo + "?", "", "a ? or a #"},
		{"a fragment", "atlas", "shop", testRepo + "#x", "", "a ? or a #"},
		{"an empty fragment", "atlas", "shop", testRepo + "#", "", "a ? or a #"},
		{"a dot segment", "atlas", "shop", "https://git.example/team/./shop", "", `"." or ".."`},
		{"a double dot segment", "atlas", "shop", "https://git.example/other/../team/shop", "", `"." or ".."`},
		{"an encoded double dot", "atlas", "shop", "https://git.example/other/%2e%2E/team/shop", "", `"." or ".."`},
		{"two slashes", "atlas", "shop", "https://git.example/team//shop", "", "two slashes"},
		{"two slashes first", "atlas", "shop", "https://git.example//team/shop", "", "two slashes"},
		{"an encoded slash", "atlas", "shop", "https://git.example/team%2Fshop", "", "encoded slash"},
		{"an encoded slash in lower case", "atlas", "shop", "https://git.example/team%2fshop", "", "encoded slash"},
		{"a backslash", "atlas", "shop", "https://git.example/team%5Cshop", "", `a \`},
		{"a line break", "atlas", "shop", "https://git.example/team%0Ashop", "", "does not print"},
		{"not UTF-8", "atlas", "shop", "https://git.example/team%FF", "", "does not print"},
		{"only .git", "atlas", "shop", "https://git.example/team/.git", "", "/.git"},
		{"a host in other letters", "atlas", "shop", "https://g\u0131t.example/team/shop", "", `"xn--"`},
		// U+212A, whose lower case is a plain k.
		{"a host that folds", "atlas", "shop", "https://\u212Agit.example/team/shop", "", `"xn--"`},
		{"a host that ends in a dot", "atlas", "shop", "https://git.example./team/shop", "", "a dot at the end"},
		{"a host with an empty part", "atlas", "shop", "https://git..example/team/shop", "", "not correct"},
		{"a host with a part of 64 characters", "atlas", "shop", "https://" + strings.Repeat("a", 64) + ".example/team/shop", "", "not correct"},
		{"IPv6", "atlas", "shop", "https://[2001:db8::1]/team/shop", "", "IPv6"},
		{"half an IPv4 address", "atlas", "shop", "https://10.1/team/shop", "", "usual spelling"},
		{"port 0", "atlas", "shop", "https://git.example:0/team/shop", "", "port"},
		{"port 70000", "atlas", "shop", "https://git.example:70000/team/shop", "", "port"},

		{"a manifest above the repository", "atlas", "shop", testRepo, "../farcast", "leads out"},
		{"a manifest above it by a detour", "atlas", "shop", testRepo, "a/../../farcast", "leads out"},
		{"a manifest above it behind a slash", "atlas", "shop", testRepo, "/../farcast", "leads out"},
		{"the folder above", "atlas", "shop", testRepo, "..", "leads out"},
		{"the repository itself", "atlas", "shop", testRepo, ".", "names a folder"},
		{"only a slash", "atlas", "shop", testRepo, "/", "names a folder"},
		{"a manifest with a backslash", "atlas", "shop", testRepo, `deploy\farcast`, `a \`},
		{"a manifest with a line break", "atlas", "shop", testRepo, "far\ncast", "does not print"},
	} {
		got, err := Origin(c.instance, c.namespace, c.repository, c.manifest)
		if err == nil || got != "" {
			t.Errorf("%s: gives %q, %v", c.name, got, err)
		} else if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: the message is %q, and does not say %q", c.name, err, c.want)
		}
	}
}

func TestOriginKeepsACredentialOutOfItsMessages(t *testing.T) {
	for _, repo := range []string{
		"http://user:secret@git.example/team/shop",
		"https://secret@git.example/team/../shop",
		"https://user:secret@git.example/team%zz",
		"https://user:secret@git.example:port/team",
		"user:secret@git.example/team/shop",
		"https:user:secret@git.example/team/shop",
		"https://git.example/team/shop?access_token=secret",
	} {
		if _, err := Origin("atlas", "shop", repo, ""); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: the message is %v", repo, err)
		}
	}
}

func TestValidOrigin(t *testing.T) {
	if !ValidOrigin(originSite) {
		t.Error("an origin is refused")
	}
	// A label's value may have 63 characters.
	if len(originSite) > 63 {
		t.Errorf("an origin has %d characters", len(originSite))
	}
	for _, s := range []string{
		"", originSite[1:], originSite + "a", strings.ToUpper(originSite), strings.Repeat("0", 52), strings.Repeat("1", 52),
		strings.Repeat("8", 52), strings.Repeat("-", 52), originSite[:51] + "=", originSite[:51] + "\n", originSite[:25] + " " + originSite[26:],
	} {
		if ValidOrigin(s) {
			t.Errorf("%q is accepted", s)
		}
	}
}

func FuzzOrigin(f *testing.F) {
	for _, s := range []string{testRepo, "https://u:p@GIT.example:443/a/b%20c.git/", "https://git.example/a%2Fb", "https://git.example/../a", "git.example/a"} {
		f.Add(s, "./farcast")
	}
	f.Fuzz(func(t *testing.T, repo, manifest string) {
		o, err := Origin("atlas", "shop", repo, manifest)
		if err != nil {
			if o != "" {
				t.Fatalf("%q beside an error", o)
			}
			return
		}
		if !ValidOrigin(o) {
			t.Fatalf("%q is not valid", o)
		}
		m, err := canonicalManifest(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := canonicalManifest(m); err != nil || again != m {
			t.Fatalf("the manifest path %q becomes %q, and that becomes %q, %v", manifest, m, again, err)
		}
	})
}
