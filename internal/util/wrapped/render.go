package wrapped

import (
	"fmt"

	browser "github.com/stollenaar/statisticsbot/internal/util/snapshot"
)

// Render draws one card and returns it as a PNG.
func Render(card Card) ([]byte, error) {
	html, err := card.HTML()
	if err != nil {
		return nil, err
	}
	shot, err := browser.PNG(html, CardWidth, CardHeight)
	if err != nil {
		return nil, fmt.Errorf("drawing the %q card: %w", card.Eyebrow, err)
	}
	return shot, nil
}

// RenderAll draws every card of a Wrapped, in order.
//
// One browser per card, which is a browser start per card and about a second
// each. A Wrapped is ten cards and is asked for once a year, so the simplicity
// is worth more here than the second it would save to share a tab — and a card
// that fails to draw then fails on its own rather than taking the run with it.
func RenderAll(cards []Card) ([][]byte, error) {
	shots := make([][]byte, 0, len(cards))
	for _, card := range cards {
		shot, err := Render(card)
		if err != nil {
			return nil, err
		}
		shots = append(shots, shot)
	}
	return shots, nil
}
