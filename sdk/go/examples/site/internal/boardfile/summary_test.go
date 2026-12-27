package boardfile

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestASummaryIsWrittenAndReadBack(t *testing.T) {
	at := time.Date(2027, 1, 21, 6, 0, 0, 0, time.UTC)
	for _, s := range []*Summary{
		{Title: "photos-for-five", At: at, Posts: []string{"2027-01-12-k7f2m9", "2027-01-13-farcast-1"},
			Points: []Point{{"What is asked for", "One place: for all photos."}, {"The cost", "Nobody knows yet."}}},
		{At: at, Posts: []string{"2027-01-12-k7f2m9"}, Points: []Point{{"One home", "People want [one place: for photos](photos-for-five)."}}},
	} {
		place := ParsePlace(SummaryPlace(s.Title, WriterName(at)))
		if place.Kind != "summary" || place.Title != s.Title {
			t.Errorf("a summary of %q lies at a place that reads as %+v", s.Title, place)
		}
		got, err := ParseSummary(place.Title, place.Made, s.Format())
		if err != nil || !reflect.DeepEqual(got, s) {
			t.Errorf("the summary reads back as %+v, %v, want %+v", got, err, s)
		}
	}
	// A goal of the whole board may say more than a point about one
	// conversation, and only what a reader sees is counted.
	says := strings.Repeat("a", MaxGoal-3) + "[bcd](" + strings.Repeat("e", 40) + ")"
	for title, want := range map[string]bool{"": true, "a": false} {
		if _, err := ParseSummary(title, WriterName(at), []byte("posts: 2027-01-12-k7f2m9\n\nOne: "+says+"\n")); (err == nil) != want {
			t.Errorf("a long text in a summary of %q: %v", title, err)
		}
	}
	// A space that is none of the plain ones cuts a line where it is cut the
	// next time too.
	for text, topic := range map[string]string{"One home:\u00a0for photos: One place.": "One home", "One home:\tOne place.": "One home"} {
		s := &Summary{Title: "a", At: at, Posts: []string{"2027-01-12-k7f2m9"}}
		if err := s.Read(text); err != nil || s.Points[0].Topic != topic {
			t.Errorf("%q reads as %+v, %v", text, s.Points, err)
		} else if again, err := ParseSummary("a", WriterName(at), s.Format()); err != nil || !reflect.DeepEqual(again, s) {
			t.Errorf("%q reads back as %+v, %v, want %+v", text, again, err, s)
		}
	}
	// Where only the points are none, the posts are still known.
	if s, err := ParseSummary("", WriterName(at), []byte("posts: 2027-01-12-k7f2m9\n\nJust a sentence.\n")); err == nil || s == nil || len(s.Posts) != 1 || s.Points != nil {
		t.Errorf("a summary without points reads as %+v, %v", s, err)
	}
	// Windows ends its lines otherwise, and an AI leaves empty ones.
	if got, err := ParseSummary("a", WriterName(at), []byte("posts: 2027-01-12-k7f2m9\r\n\r\nOne: Two.\r\n\r\n\r\nThree: Four.\r\n")); err != nil || len(got.Points) != 2 {
		t.Errorf("a summary with other line ends reads as %+v, %v", got, err)
	}
}

func TestWhatIsNoSummaryIsRefused(t *testing.T) {
	const posts = "posts: 2027-01-12-k7f2m9\n\n"
	long := strings.Repeat("a", MaxTopic+1)
	for what, c := range map[string]struct{ title, made, text string }{
		"empty":                             {"a", "20270121T060000Z", ""},
		"no first line":                     {"a", "20270121T060000Z", "One: Two.\n"},
		"no post":                           {"a", "20270121T060000Z", "posts:\n\nOne: Two.\n"},
		"a post that is none":               {"a", "20270121T060000Z", "posts: 2027-01-12-k7f2m9 yesterday\n\nOne: Two.\n"},
		"no point":                          {"a", "20270121T060000Z", posts},
		"no colon":                          {"a", "20270121T060000Z", posts + "Just a sentence.\n"},
		"no topic":                          {"a", "20270121T060000Z", posts + ": Two.\n"},
		"nothing said":                      {"a", "20270121T060000Z", posts + "One: \n"},
		"a long topic":                      {"a", "20270121T060000Z", posts + long + ": Two.\n"},
		"a long sentence":                   {"a", "20270121T060000Z", posts + "One: " + strings.Repeat("a", MaxSentence+1) + "\n"},
		"too many points":                   {"a", "20270121T060000Z", posts + strings.Repeat("One: Two.\n", MaxPoints+1)},
		"nothing said of the board":         {"", "20270121T060000Z", posts + "\n \n"},
		"too much said of a goal":           {"", "20270121T060000Z", posts + "One: " + strings.Repeat("a", MaxGoal+1) + "\n"},
		"too many goals":                    {"", "20270121T060000Z", posts + strings.Repeat("One: Two.\n", MaxGoals+1)},
		"a name that is no time":            {"a", "2027-01-21", posts + "One: Two.\n"},
		"more than an object may hold":      {"a", "20270121T060000Z", posts + "One: " + strings.Repeat("a", MaxObject)},
		"a first line that comes two times": {"a", "20270121T060000Z", "posts: 2027-01-12-k7f2m9\n" + posts + "One: Two.\n"},
	} {
		if s, err := ParseSummary(c.title, c.made, []byte(c.text)); !errors.Is(err, ErrSummary) {
			t.Errorf("%s: read as %+v, %v", what, s, err)
		}
	}
}

// What a point says leads to conversations and nowhere else.
func TestThePartsOfAPoint(t *testing.T) {
	for says, want := range map[string][]Part{
		"Just words.":                      {{"Just words.", ""}},
		"[All of it](a-b)":                 {{"All of it", "a-b"}},
		"See [one](a-b) and [two](c), too": {{"See ", ""}, {"one", "a-b"}, {" and ", ""}, {"two", "c"}, {", too", ""}},
		"[x](https://example.com)":         {{"[x](https://example.com)", ""}},
		"[x](/board/a/)":                   {{"[x](/board/a/)", ""}},
		"[x](javascript)":                  {{"x", "javascript"}}, // a title like any other
		"[x](-a) and [y](b)":               {{"[x](-a) and ", ""}, {"y", "b"}},
		"[](a) [ (b)":                      {{"[](a) [ (b)", ""}},
		"[a [b](c)":                        {{"[a ", ""}, {"b", "c"}},
	} {
		if got := (Point{Says: says}).Parts(); !slices.Equal(got, want) {
			t.Errorf("%q has the parts %q, want %q", says, got, want)
		}
	}
}

// What a conversation's heat is made of: how many posts, how many people and
// how long ago.
func TestHeat(t *testing.T) {
	on := day("2027-01-31")
	heat := func(names ...string) float64 {
		var posts []PostName
		for _, s := range names {
			p, ok := ParsePostName(s)
			if !ok {
				t.Fatalf("%q is no post's name", s)
			}
			posts = append(posts, p)
		}
		return Heat(posts, on)
	}
	if got := heat("2027-01-31-aaaaaa"); got != 3 {
		t.Errorf("one post of today counts %v, want 1 for it and 2 for its writer", got)
	}
	if got := heat("2027-01-24-aaaaaa"); got != 1.5 {
		t.Errorf("after a week it counts %v, want half", got)
	}
	if heat() != 0 {
		t.Error("a conversation without a post is warm")
	}
	for what, c := range map[string][2]float64{
		"more posts":            {heat("2027-01-30-aaaaaa", "2027-01-31-aaaaaa"), heat("2027-01-31-aaaaaa")},
		"more people":           {heat("2027-01-31-aaaaaa", "2027-01-31-bbbbbb"), heat("2027-01-31-farcast-1", "2027-01-31-farcast-2")},
		"later posts":           {heat("2027-01-31-aaaaaa"), heat("2027-01-20-aaaaaa")},
		"three a week ago":      {heat("2027-01-24-aaaaaa", "2027-01-24-bbbbbb", "2027-01-24-cccccc"), heat("2027-01-31-aaaaaa")},
		"one now, many in 2026": {heat("2027-01-31-aaaaaa"), heat("2026-11-01-aaaaaa", "2026-11-01-bbbbbb", "2026-11-02-cccccc", "2026-11-03-dddddd", "2026-11-04-eeeeee")},
	} {
		if c[0] <= c[1] {
			t.Errorf("%s: %v is not more than %v", what, c[0], c[1])
		}
	}
}

// A day that goes by changes no order, and neither does the order the posts
// come in: a reader who turns the page finds the same list.
func TestHeatKeepsTheOrder(t *testing.T) {
	var all [][]PostName
	for i := range 12 {
		var posts []PostName
		for j := range i%5 + 1 {
			posts = append(posts, PostName{Day: day("2027-01-01").AddDate(0, 0, (i*7+j*3)%29), Mark: fmt.Sprintf("mark%02d", (i+j*j)%4)})
		}
		all = append(all, posts)
	}
	order := func(on time.Time) []int {
		var out []int
		for i := range all {
			out = append(out, i)
		}
		slices.SortStableFunc(out, func(a, b int) int {
			return cmp.Compare(Heat(all[b], on), Heat(all[a], on))
		})
		return out
	}
	want := order(day("2027-01-30"))
	for _, later := range []string{"2027-01-31", "2027-02-14", "2027-06-01"} {
		if got := order(day(later)); !slices.Equal(got, want) {
			t.Errorf("on %s the order is %v, and it was %v", later, got, want)
		}
	}
	for _, posts := range all {
		turned := slices.Clone(posts)
		slices.Reverse(turned)
		if a, b := Heat(posts, day("2027-02-01")), Heat(turned, day("2027-02-01")); a != b {
			t.Errorf("the same posts in another order count %v and %v", a, b)
		}
	}
}

// Two that are equally warm get the same number on every day. If they did
// not, a post elsewhere would swap them.
func TestEqualHeatIsEqualEveryDay(t *testing.T) {
	of := func(names ...string) (posts []PostName) {
		for _, s := range names {
			p, _ := ParsePostName(s)
			posts = append(posts, p)
		}
		return posts
	}
	for what, c := range map[string][2][]PostName{
		"one now, two a week before": {of("2027-01-20-aaaaaa"), of("2027-01-13-bbbbbb", "2027-01-13-cccccc")},
		"the same days, other marks": {of("2027-01-20-bbbbbb", "2027-01-13-aaaaaa", "2027-01-13-bbbbbb"), of("2027-01-20-aaaaaa", "2027-01-13-aaaaaa", "2027-01-13-bbbbbb")},
	} {
		for i := range 400 {
			on := day("2027-01-20").AddDate(0, 0, i)
			if a, b := Heat(c[0], on), Heat(c[1], on); a != b {
				t.Errorf("%s: %v and %v on %s", what, a, b, Day(on))
				break
			}
		}
	}
	// And what is less warm stays so, however long ago it was.
	for i := range 1500 {
		on := day("2027-01-20").AddDate(0, 0, i)
		if a, b := Heat(of("2027-01-13-bbbbbb", "2027-01-13-cccccc", "2027-01-13-dddddd"), on), Heat(of("2027-01-20-aaaaaa"), on); a <= b {
			t.Fatalf("on %s the warmer one has %v and the other %v", Day(on), a, b)
		}
	}
}
