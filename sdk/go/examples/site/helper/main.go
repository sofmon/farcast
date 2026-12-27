// Command helper is where the owner of a site reads what waits on its
// discussion board, on their own machine.
//
// Nobody sees a post before its owner has read it. The site's program takes
// what visitors send and puts it where it waits. This helper fetches what
// waits and asks about each post: show, refuse, later, and whether the writer
// must wait. Then it uploads and deletes through the operator's own farcast,
// `farcast storage cp` and `farcast storage rm`, which ask once each. So
// there is no administrator login on the internet, and none to break into
// (docs/design/discussion-board-design.md, section 4).
//
//	helper -instance one read              read what waits
//	helper -instance one remove <post>     take a post off the board
//	helper -instance one close             close the form to new people
//	helper -instance one open              open it again
//	helper -instance one clear-new         throw the pile of new people's posts away, unread
//	helper -instance one write -title photos-for-five -words answer.txt
//	                                       put in a post of the owner's own
//	helper -instance one write -title photos-for-five -words mail.txt -by-mail Ana
//	                                       put in a post that came by mail
//	helper -instance one summary           put in a summary of what the board talks about,
//	                                       written by an AI of the owner's choice
//	helper -instance one summary -title photos-for-five
//	                                       the same for one conversation
//	helper -instance one copy              only fetch: the weekly copy
//
// With -folder in place of -instance it works on a folder that stands in for
// storage, the one the site's program takes with -board. See README.md of
// the folder above.
package main

import (
	"bufio"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "helper:", err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet("helper", flag.ContinueOnError)
	flags.SetOutput(out)
	instance := flags.String("instance", "", "the FarCast's own name, as farcast knows it")
	app := flags.String("app", "app/farcast-one/web/", "the application's own part of storage")
	folder := flags.String("folder", "", "a folder that stands in for storage, in place of a FarCast")
	work := flags.String("work", "", "the folder on this machine that holds the copy of the board (default: farcast-board/<instance> in your home folder)")
	farcast := flags.String("farcast", "farcast", "the farcast command")
	owner := flags.String("owner", "FarCast", "the name the owner writes under")
	if err := flags.Parse(args); err != nil {
		return err
	}
	rest := flags.Args()
	if len(rest) == 0 {
		return errors.New("say what to do: read, remove <post>, close, open, clear-new, write, summary or copy")
	}
	if (*instance == "") == (*folder == "") {
		return errors.New("name a FarCast with -instance, or a folder that stands in for storage with -folder")
	}
	d := &desk{work: *work, in: bufio.NewReader(in), out: out, now: realNow, random: rand.Reader, owner: *owner}
	if *folder != "" {
		d.carry = inFolder{dir: *folder}
	} else {
		d.carry = newViaFarcast(*farcast, *instance, *app, out)
	}
	if d.work == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("no home folder is known, so say where the copy of the board goes, with -work: %w", err)
		}
		name := *instance
		if name == "" {
			name = "folder"
		}
		// Never inside a repository: what waits was shown to nobody.
		d.work = filepath.Join(home, "farcast-board", name)
	}

	switch rest[0] {
	case "read":
		return d.read()
	case "remove":
		if len(rest) != 2 {
			return errors.New("remove takes the name of one post, such as 2027-01-12-k7f2m9")
		}
		return d.remove(rest[1])
	case "close":
		return d.closeToNew(true)
	case "open":
		return d.closeToNew(false)
	case "clear-new":
		return d.clearNew()
	case "write":
		sub := flag.NewFlagSet("write", flag.ContinueOnError)
		sub.SetOutput(out)
		title := sub.String("title", "", "the conversation the post goes into: one that is there, or a new one")
		words := sub.String("words", "", "a file with the words of the post")
		byMail := sub.String("by-mail", "", "the name of somebody who sent the post by mail; without it the post is the owner's own")
		if err := sub.Parse(rest[1:]); err != nil {
			return err
		}
		if *title == "" || *words == "" || sub.NArg() > 0 {
			return errors.New("write needs -title and -words")
		}
		return d.write(*title, *words, *byMail)
	case "summary":
		sub := flag.NewFlagSet("summary", flag.ContinueOnError)
		sub.SetOutput(out)
		title := sub.String("title", "", "the conversation to sum up; without it, what is talked about on the whole board")
		if err := sub.Parse(rest[1:]); err != nil {
			return err
		}
		if sub.NArg() > 0 {
			return errors.New("summary takes a conversation as -title <title>")
		}
		return d.summary(*title)
	case "copy":
		if err := d.fetch(); err != nil {
			return err
		}
		d.say("The copy of the board is in %s.", d.work)
		return nil
	}
	return fmt.Errorf("%q is nothing the helper does", rest[0])
}
