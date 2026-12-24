package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
)

// The finished pages are small, and there are few of them. The program reads
// them all when it starts and answers from memory, so a request never touches
// a disk, and no address a visitor can think of leads outside the folder.
const maxSite = 64 << 20

// The kinds of file the site is made of. A file of another kind is not
// served, so nothing gets out by having been left in the folder.
var kinds = map[string]string{
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".svg":  "image/svg+xml",
	".avif": "image/avif",
	".jpg":  "image/jpeg",
	".png":  "image/png",
	".webp": "image/webp",
	".txt":  "text/plain; charset=utf-8",
	".xml":  "application/xml",
}

// A file is one file of the site, ready to send.
type file struct {
	body []byte
	kind string
	tag  string // its ETag: a browser that has this one is told so, and not sent it again
}

// pages are the finished pages, by address.
type pages struct {
	files map[string]file // "/theme/logo.svg", "/ideas/index.html"
}

// readPages reads the folder the site's builder wrote.
func readPages(dir string) (*pages, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("the folder of pages cannot be opened: %w", err)
	}
	defer func() { _ = root.Close() }()
	p := &pages{files: map[string]file{}}
	total := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		kind, known := kinds[path.Ext(name)]
		if !d.Type().IsRegular() || !known {
			return nil
		}
		body, err := root.ReadFile(name)
		if err != nil {
			return err
		}
		if total += len(body); total > maxSite {
			return fmt.Errorf("the pages are over %d MiB together", maxSite>>20)
		}
		sum := sha256.Sum256(body)
		p.files["/"+name] = file{body: body, kind: kind, tag: `"` + hex.EncodeToString(sum[:16]) + `"`}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("the folder of pages cannot be read: %w", err)
	}
	if _, ok := p.files["/index.html"]; !ok {
		return nil, fmt.Errorf("the folder of pages has no index.html: %s", dir)
	}
	return p, nil
}

// find returns the file at an address, as a web server would: a folder's
// address is its index.html, and a folder asked for without its last slash is
// sent to the address with it.
func (p *pages) find(at string) (f file, redirect string, ok bool) {
	if strings.HasSuffix(at, "/") {
		f, ok = p.files[at+"index.html"]
		return f, "", ok
	}
	if f, ok = p.files[at]; ok {
		return f, "", true
	}
	if _, folder := p.files[at+"/index.html"]; folder {
		return file{}, at + "/", false
	}
	return file{}, "", false
}
