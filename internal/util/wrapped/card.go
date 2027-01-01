package wrapped

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
)

// A Wrapped is a stack of cards, and a card is a page of HTML photographed in a
// headless browser. One template draws all of them.
//
// One template rather than one per card because the cards differ in what they
// say, not in how they are laid out: every one is an eyebrow, a figure, a unit,
// some prose, and at most one of a ranked list or a row of bars. A card that
// needed its own layout would be a card that looked like it came from a
// different Wrapped.

const (
	// CardWidth and CardHeight are the size of every card.
	//
	// 4:5, which is the tallest Discord shows inline without making the reader
	// click through, and the shape a phone screenshot wants to be. Fixed rather
	// than measured, so a set of cards is a set rather than an assortment.
	CardWidth  = 1000
	CardHeight = 1250
)

// Card is one page of a Wrapped.
//
// Everything but Eyebrow and Headline is optional, and the template leaves out
// what is empty. A card with a figure and nothing else is a legitimate card —
// it is the one people screenshot.
type Card struct {
	// Eyebrow is the small line above the figure: "THE LOUDEST DAY".
	Eyebrow string
	// Headline is the figure itself, large: "185,010".
	Headline string
	// Unit names what the figure counts: "messages".
	Unit string
	// Quote is a message in the subject's own words, set in place of the
	// figure. A card has a Headline or a Quote, not both.
	Quote string
	// Lines are the prose under the figure, one per line.
	Lines []string
	// Rows is a ranked list, drawn with a bar behind each entry.
	Rows []Row
	// Bars is a small column chart, for a shape rather than a ranking.
	Bars []Bar
	// Image is a data URI shown large above the figure, for the emoji card.
	//
	// template.URL rather than a plain string because html/template rewrites a
	// URL it does not recognise to #ZgotmplZ, and data: is not on its list of
	// safe schemes: left as a string the image silently renders as a broken
	// icon. The values are built here from the emoji cache, never from
	// anything a user typed, so declaring them trusted is honest.
	Image template.URL
	// Emoji says the headline and the row labels are emoji rather than words,
	// which changes nothing but the font they are drawn in.
	//
	// DejaVu Sans carries flat outline glyphs for part of the Emoticons block,
	// so a list left to the ordinary stack comes out with a colour star beside
	// a monochrome laughing face. The emoji face has to be named first to beat
	// it, and that cannot be done for the card as a whole because the same
	// font also claims the digits.
	Emoji bool
	// Accent colours the card. Empty takes the first of the palette.
	Accent string
	// Footer is the line along the bottom: the server or person, and the year.
	Footer string
}

// Row is one entry of a ranked list.
type Row struct {
	// Rank is the number drawn ahead of the label, in its own column so the
	// labels line up. Zero numbers the rows from one, which is what a plain
	// top-five wants; negative draws no number at all, for a list that is not
	// a ranking — the awards card is a list of titles, not places.
	Rank int
	// Label names the entry.
	Label string
	// Value is the number as it should read: "5,925" or "19.4%".
	Value string
	// Share is how far the bar behind the row runs, from 0 to 1.
	Share float64
	// Image is a data URI drawn in place of the label, for custom emoji. See
	// Card.Image for why it is not a string.
	Image template.URL
}

// Bar is one column of the small chart.
type Bar struct {
	// Label goes under the column, and may be empty on a dense axis.
	Label string
	// Share is the column's height, from 0 to 1.
	Share float64
	// Peak marks the tallest column, which the template colours differently.
	Peak bool
}

// palette is the accent colour of each card, in the order the cards are built.
//
// They run warm to cool and back rather than being picked per card, so that a
// Wrapped read in order moves through colour instead of flickering between
// unrelated hues.
// Twenty-four of them, which is one more than the longest deck: a Wrapped that
// wrapped around would put two reds next to each other in the middle of it.
var palette = []string{
	"#ff6b6b", "#ff922b", "#ffa94d", "#ffc078", "#ffd43b", "#e9e64b",
	"#c0eb75", "#a9e34b", "#94d82d", "#51cf66", "#38d9a9", "#20c997",
	"#12b886", "#22b8cf", "#3bc9db", "#4dabf7", "#748ffc", "#9775fa",
	"#b197fc", "#da77f2", "#e599f7", "#f06595", "#f783ac", "#ff8787",
}

// pct renders a share as a CSS percentage, clamped, because a bar wider than
// its track is a bar that has escaped the card.
func pct(share float64) template.CSS {
	switch {
	case share < 0:
		share = 0
	case share > 1:
		share = 1
	}
	return template.CSS(fmt.Sprintf("%.2f%%", share*100))
}

var cardTemplate = template.Must(template.New("card").Funcs(template.FuncMap{
	"pct": pct,
}).Parse(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><style>
  :root { --accent: {{ .Accent }}; }
  * { box-sizing: border-box; margin: 0; padding: 0; }
  html, body {
    width: {{ .Width }}px; height: {{ .Height }}px;
    background: #12121a; overflow: hidden;
    /* Noto Color Emoji is named after the text face rather than before it:
       it carries glyphs for the digits and for #, which a card full of
       figures must not be allowed to draw. Named at all, because without it
       the browser picks its own fallback and some emoji come out as flat
       monochrome outlines next to others in full colour. */
    font-family: "DejaVu Sans", "Noto Color Emoji", sans-serif; color: #f4f4f8;
  }
  /* The accent reaches about a third of the way up and fades out, so the
     figure sits on colour and the prose below it stays on the dark. */
  .card {
    position: relative; width: 100%; height: 100%;
    padding: 72px 72px 56px; display: flex; flex-direction: column;
    background: radial-gradient(135% 85% at 50% 0%, var(--accent) 0%, rgba(18,18,26,0) 72%);
  }
  .eyebrow {
    font-size: 30px; font-weight: bold; letter-spacing: 0.22em;
    text-transform: uppercase; color: #12121a; opacity: 0.75;
  }
  .body { flex: 1; display: flex; flex-direction: column; justify-content: center; }
  .image { margin: 28px 0 8px; }
  .image img { width: 220px; height: 220px; object-fit: contain; }
  .headline {
    font-size: 148px; font-weight: bold; line-height: 1.02;
    letter-spacing: -0.03em; word-break: break-word;
  }
  /* Steps down a size at a time so a word-of-the-year card and a
     six-figure-count card both fill the same space. */
  /* No card put a figure under a quote until the silence card did, and with
     the headline's own line-height the two sat on top of each other. */
  .quote + .headline { margin-top: 28px; }
  .headline.long { font-size: 104px; }
  .headline.longer { font-size: 72px; }
  .emoji { font-family: "Noto Color Emoji", "DejaVu Sans", sans-serif; }
  .unit { font-size: 44px; opacity: 0.72; margin-top: 18px; }
  /* The quote stands in for the figure, so it is the biggest thing on its
     card, but it is somebody's sentence rather than a number: set smaller
     than a headline, and in quotation marks the template supplies so the
     text itself is never doctored. */
  .quote { font-size: 56px; font-weight: bold; line-height: 1.26;
           letter-spacing: -0.01em; word-break: break-word; }
  /* A short quote at the standard size leaves two thirds of the card empty.
     The catchphrase card is usually three words, and "hell yeah" set small in
     the middle of all that dark reads as a mistake rather than as the answer. */
  .quote.short { font-size: 96px; line-height: 1.12; letter-spacing: -0.02em; }
  .quote::before { content: "\201C"; }
  .quote::after { content: "\201D"; }
  .lines { margin-top: 36px; font-size: 32px; line-height: 1.5; opacity: 0.9; }
  .lines .quiet { opacity: 0.62; }
  .rows { margin-top: 40px; display: flex; flex-direction: column; gap: 14px; }
  .row { position: relative; padding: 14px 20px; border-radius: 12px;
         background: rgba(255,255,255,0.06); overflow: hidden; }
  .row .fill { position: absolute; inset: 0; background: var(--accent); opacity: 0.26; }
  .row .text { position: relative; display: flex; align-items: center;
               justify-content: space-between; font-size: 32px; }
  .row .name { display: flex; align-items: center; gap: 14px; min-width: 0; }
  /* The label ellipsises, not the .name around it: .name is a flex container,
     and text-overflow does nothing to a flex container's children, so a label
     too long for its row used to be cut off mid-word with no ellipsis to say
     so. min-width: 0 on both, or a flex item refuses to shrink under its own
     content and the row pushes its value off the card instead. */
  .row .label { min-width: 0; overflow: hidden;
                text-overflow: ellipsis; white-space: nowrap; }
  /* The rank sits inside the name, which on an emoji card is drawn in the
     emoji face — and that face claims the digits too. Named back explicitly
     so the numbers stay numbers. */
  .row .rank { opacity: 0.45; font-variant-numeric: tabular-nums; min-width: 52px;
               font-family: "DejaVu Sans", sans-serif; }
  .row .name img { width: 40px; height: 40px; object-fit: contain; }
  .row .value { font-weight: bold; font-variant-numeric: tabular-nums;
                padding-left: 20px; white-space: nowrap; }
  .bars { margin-top: 56px; display: flex; align-items: flex-end;
          gap: 6px; height: 340px; }
  /* Basis zero and min-width zero, or a column with a tick under it comes
     out wider than its neighbours: the label is wider than the bar, and a
     flex item sized from its content grows to fit it. */
  .bar { flex: 1 1 0; min-width: 0; display: flex; flex-direction: column;
         justify-content: flex-end; align-items: center; height: 100%; gap: 10px; }
  .bar .stem { width: 100%; border-radius: 6px 6px 0 0;
               background: rgba(255,255,255,0.22); }
  .bar.peak .stem { background: var(--accent); }
  .bar .tick { font-size: 20px; opacity: 0.5; white-space: nowrap; }
  .footer { padding-top: 40px; font-size: 26px;
            opacity: 0.45; letter-spacing: 0.05em; }
</style></head><body>
<div class="card">
  <div class="eyebrow">{{ .Eyebrow }}</div>
  <div class="body">
  {{ with .Image }}<div class="image"><img src="{{ . }}" alt=""></div>{{ end }}
  {{ with .Quote }}<div class="quote {{ $.QuoteSize }}">{{ . }}</div>{{ end }}
  {{ with .Headline }}<div class="headline {{ $.HeadlineSize }}{{ if $.Emoji }} emoji{{ end }}">{{ . }}</div>{{ end }}
  {{ with .Unit }}<div class="unit">{{ . }}</div>{{ end }}
  {{ with .Lines }}<div class="lines">
    {{ range . }}<div>{{ . }}</div>{{ end }}
  </div>{{ end }}
  {{ with .Rows }}<div class="rows">
    {{ range $r := . }}<div class="row">
      <div class="fill" style="width: {{ pct $r.Share }}"></div>
      <div class="text">
        <span class="name{{ if $.Emoji }} emoji{{ end }}">{{ if gt $r.Rank 0 }}<span class="rank">{{ $r.Rank }}</span>{{ end }}
          {{ with $r.Image }}<img src="{{ . }}" alt="">{{ end }}<span class="label">{{ $r.Label }}</span></span>
        <span class="value">{{ $r.Value }}</span>
      </div>
    </div>{{ end }}
  </div>{{ end }}
  {{ with .Bars }}<div class="bars">
    {{ range . }}<div class="bar{{ if .Peak }} peak{{ end }}">
      <div class="stem" style="height: {{ pct .Share }}"></div>
      <div class="tick">{{ .Label }}</div>
    </div>{{ end }}
  </div>{{ end }}
  </div>
  {{ with .Footer }}<div class="footer">{{ . }}</div>{{ end }}
</div>
</body></html>`))

// cardView is what the template is given: the card, plus the few things the
// template would otherwise have to work out itself.
type cardView struct {
	Card
	Width, Height int
	HeadlineSize  string
	QuoteSize     string
}

// HTML renders the card to a page ready to be photographed.
func (c Card) HTML() ([]byte, error) {
	if c.Accent == "" {
		c.Accent = palette[0]
	}
	// Copied rather than numbered in place: Card is passed by value, but Rows
	// shares its backing array with the caller's slice, so writing ranks into
	// it would renumber the caller's rows too.
	if len(c.Rows) > 0 {
		rows := make([]Row, len(c.Rows))
		copy(rows, c.Rows)
		for i := range rows {
			if rows[i].Rank == 0 {
				rows[i].Rank = i + 1
			}
		}
		c.Rows = rows
	}
	var out bytes.Buffer
	if err := cardTemplate.Execute(&out, cardView{
		Card: c, Width: CardWidth, Height: CardHeight,
		HeadlineSize: headlineSize(c.Headline),
		QuoteSize:    quoteSize(c.Quote),
	}); err != nil {
		return nil, fmt.Errorf("rendering the %q card: %w", c.Eyebrow, err)
	}
	return out.Bytes(), nil
}

// headlineSize picks a class for how long the headline is.
//
// Measured in runes rather than by letting the browser shrink it, because the
// headline is the one thing on the card that has to be the same size on every
// card that has a figure — "185,010" and "22,461" must not come out at
// different sizes just because one is a character longer.
func headlineSize(headline string) string {
	switch n := len([]rune(headline)); {
	case n > 18:
		return "longer"
	case n > 9:
		return "long"
	default:
		return ""
	}
}

// quoteSize picks a class for how short the quote is.
//
// One step rather than the headline's several, and only upward: a long quote
// already fills the card, and the case worth handling is the two-word one that
// does not. The threshold is where a quote stops filling two lines.
func quoteSize(quote string) string {
	if quote != "" && len([]rune(quote)) <= 24 {
		return "short"
	}
	return ""
}

// plural returns the word with an "s" unless there is exactly one of them.
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// commas writes a whole number with thousands separators, which is the
// difference between a figure a reader takes in at a glance and one they have
// to count the digits of.
func commas(n int) string {
	text := fmt.Sprintf("%d", n)
	sign := ""
	if strings.HasPrefix(text, "-") {
		sign, text = "-", text[1:]
	}
	var parts []string
	for len(text) > 3 {
		parts = append([]string{text[len(text)-3:]}, parts...)
		text = text[:len(text)-3]
	}
	return sign + strings.Join(append([]string{text}, parts...), ",")
}
