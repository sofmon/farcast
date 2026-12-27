package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	farcast "github.com/sofmon/farcast/sdk/go"
	"github.com/sofmon/farcast/sdk/go/examples/site/internal/boardfile"
)

// A folder laid out as the application's part of storage reads as storage.
func TestAFolderReadsAsStorage(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "board/shown/photos-for-five/2027-01-12-k7f2m9"), postText("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five."))
	write(t, filepath.Join(dir, "board/shown/a-cheaper-night/2027-01-20-k7f2m9"), postText("a-cheaper-night", "2027-01-20-k7f2m9", "Ana K.", "Could it sleep?"))
	write(t, filepath.Join(dir, "board/gone/2027-01-14-p3w8xa"), "day: 2027-01-15\nreason: taken-back\ntitle: photos-for-five\n")
	write(t, filepath.Join(dir, "agreed/2027-01-12-k7f2m9"), "day: 2027-01-12\n")
	f, ctx := folder{dir: dir}, context.Background()

	keys, err := f.List(ctx, boardfile.ShownDir)
	want := []string{"board/shown/a-cheaper-night/2027-01-20-k7f2m9", "board/shown/photos-for-five/2027-01-12-k7f2m9"}
	if err != nil || !reflect.DeepEqual(keys, want) {
		t.Errorf("List(%q) = %v, %v", boardfile.ShownDir, keys, err)
	}
	if keys, err := f.List(ctx, "board/waiting/"); err != nil || keys == nil || len(keys) != 0 {
		t.Errorf("a place with nothing in it lists as %v, %v, want an empty list and no error", keys, err)
	}
	if data, err := f.Read(ctx, boardfile.GoneDir+"2027-01-14-p3w8xa"); err != nil || string(data) != "day: 2027-01-15\nreason: taken-back\ntitle: photos-for-five\n" {
		t.Errorf("Read = %q, %v", data, err)
	}
	for _, key := range []string{"board/shown/photos-for-five/2027-01-13-k7f2m9", "board/shown/photos-for-five", "board/nothing/at-all"} {
		if _, err := f.Read(ctx, key); !errors.Is(err, farcast.ErrObjectNotFound) {
			t.Errorf("Read(%q) = %v, want that there is no such object", key, err)
		}
	}
	for _, key := range []string{"", "/board", "board//shown", "board/../../secret", "..", "board/shown/", "a\\b", "a\x00b", "./board"} {
		if _, err := f.Read(ctx, key); !errors.Is(err, farcast.ErrInvalidKey) {
			t.Errorf("Read(%q) = %v, want a malformed key", key, err)
		}
	}
	for _, prefix := range []string{"/board/", "board//", "../", "board/../"} {
		if _, err := f.List(ctx, prefix); !errors.Is(err, farcast.ErrInvalidKey) {
			t.Errorf("List(%q) = %v, want a malformed key", prefix, err)
		}
	}
	// It writes and deletes too, an object as one file.
	if err := f.Write(ctx, "board/waiting/new/2027-01-20-k7f2m9", []byte("waits")); err != nil {
		t.Errorf("Write = %v", err)
	}
	if data, err := f.Read(ctx, "board/waiting/new/2027-01-20-k7f2m9"); err != nil || string(data) != "waits" {
		t.Errorf("what was written reads as %q, %v", data, err)
	}
	if keys, err := f.List(ctx, "board/waiting/"); err != nil || !reflect.DeepEqual(keys, []string{"board/waiting/new/2027-01-20-k7f2m9"}) {
		t.Errorf("what was written is listed as %v, %v", keys, err)
	}
	if err := f.Write(ctx, "board/waiting/new/2027-01-20-k7f2m9", []byte("waits still")); err != nil {
		t.Errorf("writing it again = %v", err)
	}
	if data, _ := f.Read(ctx, "board/waiting/new/2027-01-20-k7f2m9"); string(data) != "waits still" {
		t.Errorf("the last writer did not win: %q", data)
	}
	if err := f.Delete(ctx, "board/waiting/new/2027-01-20-k7f2m9"); err != nil {
		t.Errorf("Delete = %v", err)
	}
	if err := f.Delete(ctx, "board/waiting/new/2027-01-20-k7f2m9"); !errors.Is(err, farcast.ErrObjectNotFound) {
		t.Errorf("deleting what is not there = %v", err)
	}
	for _, key := range []string{"", "../outside", "board/../../outside", "/board/x", "locked", "a\\b"} {
		if err := f.Write(ctx, key, []byte("x")); !errors.Is(err, farcast.ErrInvalidKey) {
			t.Errorf("Write(%q) = %v, want a malformed key", key, err)
		}
		if err := f.Delete(ctx, key); !errors.Is(err, farcast.ErrInvalidKey) {
			t.Errorf("Delete(%q) = %v, want a malformed key", key, err)
		}
	}

	// Nothing outside the folder is storage, by whatever way it is reached.
	secret := filepath.Join(filepath.Dir(dir), "outside")
	write(t, secret, "NOT IN THE FOLDER")
	t.Cleanup(func() { _ = os.Remove(secret) })
	if err := os.Symlink(secret, filepath.Join(dir, "board/shown/photos-for-five/2027-01-13-zz91qq")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(dir), filepath.Join(dir, "board/shown/up")); err != nil {
		t.Fatal(err)
	}
	if data, err := f.Read(ctx, "board/shown/photos-for-five/2027-01-13-zz91qq"); err == nil {
		t.Errorf("a link out of the folder was read: %q", data)
	}
	if data, err := f.Read(ctx, "board/shown/up/outside"); err == nil {
		t.Errorf("a file outside the folder was read: %q", data)
	}
	if keys, err := f.List(ctx, boardfile.ShownDir); err != nil || !reflect.DeepEqual(keys, want) {
		t.Errorf("with links in it, List = %v, %v", keys, err)
	}
}

// A folder with a file named "locked" is sealed, and one that is not there is
// out of reach. Neither is an empty folder.
func TestAFolderCanBeLockedOrAway(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "board/shown/photos-for-five/2027-01-12-k7f2m9"), postText("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five."))
	f, ctx := folder{dir: dir}, context.Background()

	write(t, filepath.Join(dir, lockedMark), "")
	if keys, err := f.List(ctx, boardfile.ShownDir); !errors.Is(err, farcast.ErrStorageSealed) || keys != nil {
		t.Errorf("a locked folder lists as %v, %v", keys, err)
	}
	if _, err := f.Read(ctx, "board/shown/photos-for-five/2027-01-12-k7f2m9"); !errors.Is(err, farcast.ErrStorageSealed) {
		t.Errorf("a locked folder reads as %v", err)
	}
	// Nothing is written into a locked folder, and nothing deleted from it.
	if err := f.Write(ctx, "board/waiting/new/2027-01-20-k7f2m9", []byte("waits")); !errors.Is(err, farcast.ErrStorageSealed) {
		t.Errorf("a locked folder takes a write: %v", err)
	}
	if err := f.Delete(ctx, "board/shown/photos-for-five/2027-01-12-k7f2m9"); !errors.Is(err, farcast.ErrStorageSealed) {
		t.Errorf("a locked folder takes a delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "board", "waiting")); err == nil {
		t.Error("something was written into a locked folder")
	}
	if err := os.Remove(filepath.Join(dir, lockedMark)); err != nil {
		t.Fatal(err)
	}
	if keys, err := f.List(ctx, ""); err != nil || len(keys) != 1 {
		t.Errorf("unlocked again, the folder lists as %v, %v", keys, err)
	}

	gone := folder{dir: filepath.Join(dir, "nowhere")}
	if keys, err := gone.List(ctx, boardfile.ShownDir); !errors.Is(err, farcast.ErrStorageUnavailable) || keys != nil {
		t.Errorf("a folder that is not there lists as %v, %v", keys, err)
	}
	if _, err := gone.Read(ctx, "board/shown/x/2027-01-12-k7f2m9"); !errors.Is(err, farcast.ErrStorageUnavailable) {
		t.Errorf("a folder that is not there reads as %v", err)
	}
}

// The board over a folder, as somebody looks at the site on their own
// machine: read it, lock it, unlock it, take the folder away.
func TestTheBoardOverAFolder(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "board/shown/photos-for-five/2027-01-12-k7f2m9"), postText("photos-for-five", "2027-01-12-k7f2m9", "Ana", "We are five."))
	site, err := newSite(smallSite(t), "", folder{dir: dir}, "", farcast.Log())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, site: site, clock: &clock{t: start}}
	site.clock, site.board.clock, site.board.wait = w.clock.now, w.clock.now, time.Minute

	has(t, "the conversation", w.page("/board/photos-for-five/", http.StatusOK), "We are five.", "Ana")

	write(t, filepath.Join(dir, lockedMark), "")
	w.clock.pass(lookEvery)
	page := w.page("/board/photos-for-five/", http.StatusOK)
	has(t, "the conversation, locked", page, "We are five.", staleLockedHeading, "as of 14:05 UTC")

	if err := os.Remove(filepath.Join(dir, lockedMark)); err != nil {
		t.Fatal(err)
	}
	w.clock.pass(lookAfterFailure)
	hasNot(t, "the conversation, unlocked", w.page("/board/photos-for-five/", http.StatusOK), staleLockedHeading)

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	w.clock.pass(lookEvery)
	page = w.page("/board/", http.StatusOK)
	has(t, "the list, with the folder away", page, staleAwayHeading, "Photos for five")
	hasNot(t, "the list, with the folder away", page, empty...)
}

// The sample board beside the program is what README.md tells a reader to
// look at. It shows every kind of thing this step reads, and all of it reads.
func TestTheSampleBoardReads(t *testing.T) {
	site, err := newSite(smallSite(t), "", folder{dir: filepath.Join("testdata", "board")}, "", farcast.Log())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, site: site, clock: &clock{t: start}}
	site.clock, site.board.clock, site.board.wait = w.clock.now, w.clock.now, time.Minute

	list := w.page("/board/", http.StatusOK)
	has(t, "the list", list, "A cheaper night", "Photos for five")
	has(t, "the list", list, "An AI wrote this on 21 January 2027", "No surprise on the bill", `<a href="/board/photos-for-five/">a whole family uploads at once</a>`)
	hasNot(t, "the list", list, unreadableSentence)
	talk := w.page("/board/photos-for-five/", http.StatusOK)
	has(t, "the conversation", talk, "Ana", "FarCast", "Bo", "Taken back by the writer.", "What is asked for")
	hasNot(t, "the conversation", talk, "Somebody", "This text is still in storage", unreadableSentence)

	// The sample is a folder of the repository, and the program deletes by
	// itself what a board must not keep: here, the text of the post that
	// is gone. It must never do that to the sample, which is only for
	// reading: nothing is deleted from it and nothing written into it.
	sample := folder{dir: filepath.Join("testdata", "board")}
	before, err := sample.List(t.Context(), "")
	if err != nil || len(before) != 8 {
		t.Fatalf("the sample holds %v, %v", before, err)
	}
	if n := site.board.tidy(site.board.lookNow(t.Context()).reading); n != 0 {
		t.Errorf("the program tidied %d objects out of the sample", n)
	}
	who := w.send(sending{name: "Ana", words: "Into the sample?"})
	w.says("a form over the sample", who, http.StatusServiceUnavailable, notStoredSentence)
	for _, key := range []string{"board/shown/photos-for-five/2027-01-15-zz91qq", "x"} {
		if err := sample.Delete(t.Context(), key); !errors.Is(err, farcast.ErrPermission) {
			t.Errorf("deleting %s from the sample: %v", key, err)
		}
		if err := sample.Write(t.Context(), key, []byte("x")); !errors.Is(err, farcast.ErrPermission) {
			t.Errorf("writing %s into the sample: %v", key, err)
		}
	}
	if after, err := sample.List(t.Context(), ""); err != nil || !reflect.DeepEqual(after, before) {
		t.Errorf("the sample holds %v, %v, and held %v", after, err, before)
	}
	if data, err := sample.Read(t.Context(), "board/shown/photos-for-five/2027-01-15-zz91qq"); err != nil || !strings.Contains(string(data), "This text is still in storage") {
		t.Errorf("the sample's hidden post reads as %q, %v", data, err)
	}
}
