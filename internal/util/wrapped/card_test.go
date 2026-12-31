package wrapped

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sampleCards are one of each shape the template can draw: a bare figure, a
// ranked list, a column chart, and an image.
//
// They are what the rendering tests draw, so that a change to the layout is
// checked against every arrangement rather than against whichever one the
// first card of a real Wrapped happens to be.
func sampleCards() []Card {
	return []Card{{
		Eyebrow:  "the year in numbers",
		Headline: commas(185010),
		Unit:     "messages",
		Lines: []string{
			"from 63 people across 154 channels",
			"that is 507 a day, every day",
		},
		Accent: palette[0],
		Footer: "a server · 2026",
	}, {
		Eyebrow:  "who did the talking",
		Headline: "5,925",
		Unit:     "messages from one person",
		Rows: []Row{
			{Label: "someone_with_a_lot_to_say", Value: "5,925", Share: 1},
			{Label: "ada", Value: "4,104", Share: 0.69},
			{Label: "a_much_longer_display_name_here", Value: "2,299", Share: 0.39},
		},
		Accent: palette[3],
		Footer: "a server · 2026",
	}, {
		Eyebrow:  "the server clock",
		Headline: "20:00",
		Unit:     "when the server wakes up",
		Lines:    []string{"and 02:00 is when it finally sleeps"},
		Bars:     sampleBars(),
		Accent:   palette[5],
		Footer:   "a server · 2026",
	}}
}

func sampleBars() []Bar {
	shares := []float64{
		0.22, 0.12, 0.05, 0.03, 0.02, 0.02, 0.03, 0.06, 0.11, 0.17, 0.23, 0.29,
		0.34, 0.38, 0.41, 0.47, 0.55, 0.68, 0.81, 1.00, 0.94, 0.78, 0.61, 0.38,
	}
	bars := make([]Bar, len(shares))
	for i, share := range shares {
		label := ""
		if i%6 == 0 {
			label = []string{"00", "06", "12", "18"}[i/6]
		}
		bars[i] = Bar{Label: label, Share: share, Peak: share == 1}
	}
	return bars
}

// Every shape the template can draw has to produce a page.
func TestCardsRenderToHTML(t *testing.T) {
	for _, card := range sampleCards() {
		html, err := card.HTML()
		if err != nil {
			t.Fatalf("%s: %v", card.Eyebrow, err)
		}
		for _, want := range []string{card.Eyebrow, card.Headline, card.Accent} {
			if !strings.Contains(string(html), want) {
				t.Errorf("%s: the page does not carry %q", card.Eyebrow, want)
			}
		}
	}
}

// A card with no accent still gets one, because a card drawn on the page's own
// background has no eyebrow — the eyebrow is dark text on the accent.
func TestCardAlwaysHasAnAccent(t *testing.T) {
	html, err := Card{Eyebrow: "a", Headline: "1"}.HTML()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), palette[0]) {
		t.Error("a card with no accent did not fall back to the palette")
	}
}

// The figure steps down a size as it gets longer, so that a word and a
// six-figure count both fit the space the template gives them.
func TestHeadlineStepsDown(t *testing.T) {
	for _, tc := range []struct{ headline, want string }{
		{"185,010", ""},
		{"20:00", ""},
		{"disappointment", "long"},
		{"the one who never sleeps", "longer"},
	} {
		if got := headlineSize(tc.headline); got != tc.want {
			t.Errorf("%q sized %q, want %q", tc.headline, got, tc.want)
		}
	}
}

func TestCommas(t *testing.T) {
	for _, tc := range []struct {
		in   int
		want string
	}{{0, "0"}, {7, "7"}, {999, "999"}, {1000, "1,000"}, {185010, "185,010"},
		{1110608, "1,110,608"}, {-4321, "-4,321"}} {
		if got := commas(tc.in); got != tc.want {
			t.Errorf("commas(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Every card has to come out of the browser at exactly the size a set of cards
// needs, with something drawn on it.
//
// The size is the point: the cards are posted together, and Discord lays out a
// gallery of same-sized images as a grid and a gallery of different-sized ones
// as a ragged column. Reading the pixels is also the only way to catch a card
// whose CSS left it blank, since bad CSS still renders perfectly good HTML.
func TestCardsDrawInABrowser(t *testing.T) {
	dir := os.Getenv("WRAPPED_OUT")
	if dir == "" {
		dir = t.TempDir()
	}
	for _, card := range sampleCards() {
		shot, err := Render(card)
		if err != nil {
			t.Skipf("no usable browser: %v", err)
		}

		name := strings.ReplaceAll(card.Eyebrow, " ", "-") + ".png"
		if err := os.WriteFile(filepath.Join(dir, name), shot, 0o644); err != nil {
			t.Fatal(err)
		}

		img, err := png.Decode(bytes.NewReader(shot))
		if err != nil {
			t.Fatalf("%s: the card is not a png: %v", card.Eyebrow, err)
		}
		if b := img.Bounds(); b.Dx() != CardWidth || b.Dy() != CardHeight {
			t.Errorf("%s is %dx%d, want %dx%d",
				card.Eyebrow, b.Dx(), b.Dy(), CardWidth, CardHeight)
		}
		if ink := ink(img); ink < 0.02 {
			t.Errorf("%s drew almost nothing (%.4f of the card)", card.Eyebrow, ink)
		}
	}
	if os.Getenv("WRAPPED_OUT") != "" {
		t.Logf("cards written to %s", dir)
	}
}

// ink is how much of the card is not its own background, which is what tells a
// drawn card from a correctly sized empty one.
func ink(img image.Image) float64 {
	bounds := img.Bounds()
	var lit int
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			// The background is #12121a. Anything meaningfully lighter is
			// something that was drawn on it.
			if r>>8 > 0x22 || g>>8 > 0x22 || b>>8 > 0x2a {
				lit++
			}
		}
	}
	return float64(lit) / float64(bounds.Dx()*bounds.Dy())
}
