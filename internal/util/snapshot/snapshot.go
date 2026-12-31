// Package snapshot draws a page in a headless browser and brings back what it
// drew.
//
// Two things in this repository need a browser. A chart is an ECharts option
// that only ECharts can lay out, and it comes back through the chart's own
// canvas export. A Wrapped card is a page of HTML, and it comes back as a
// picture of the viewport. They want different things out of the browser but
// the same things from it — a temporary page on disk, a bounded run, an honest
// error when there is no browser to be had — so that part lives here once.
package snapshot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/chromedp/chromedp"
)

// Timeout bounds one run of the browser.
//
// A page draws in about a second, so this is not a deadline anything real
// approaches; it is there because the failure it guards against is a browser
// that never answers, and without a bound that hangs the command that asked
// rather than failing it.
const Timeout = 60 * time.Second

// ready is true once the browser has everything it needs to paint: the fonts
// resolved and every image decoded.
//
// Without it a card is photographed with its emoji missing and its text in the
// fallback face, because a screenshot is taken on a timer and an image that is
// still loading paints as nothing.
const ready = `document.fonts.status === "loaded" && ` +
	`Array.prototype.every.call(document.images, function (i) { return i.complete; })`

// Eval loads the page, waits for waitFor to be visible, and returns what the
// JavaScript expression evaluates to.
//
// This is the charts path: an ECharts chart is exported through its own canvas
// rather than photographed, so that the picture comes out at the canvas's own
// size whatever size window the browser happened to open.
func Eval(content []byte, waitFor, js string) (string, error) {
	var out string
	err := run(content, func(ctx context.Context, url string) error {
		if _, err := chromedp.Run(ctx, chromedp.Steps(
			chromedp.Navigate(url),
			chromedp.WaitVisible(chromedp.CSS(waitFor)),
		)); err != nil {
			return fmt.Errorf("drawing the page: %w", err)
		}
		var err error
		out, err = chromedp.Run(ctx, chromedp.Evaluate[string](js))
		if err != nil {
			return fmt.Errorf("evaluating on the page: %w", err)
		}
		return nil
	})
	return out, err
}

// PNG loads the page in a viewport of exactly this size and photographs it.
//
// The viewport is set rather than measured, so the picture is the size asked
// for on every machine. A page whose content does not fill it is photographed
// with the empty part included, which is what makes a set of cards come out the
// same shape as each other.
func PNG(content []byte, width, height int) ([]byte, error) {
	var out []byte
	err := run(content, func(ctx context.Context, url string) error {
		if _, err := chromedp.Run(ctx, chromedp.Steps(
			chromedp.EmulateViewport(int64(width), int64(height)),
			chromedp.Navigate(url),
		)); err != nil {
			return fmt.Errorf("drawing the page: %w", err)
		}
		if _, err := chromedp.Run(ctx, chromedp.Poll[bool](ready)); err != nil {
			return fmt.Errorf("waiting for the page to be ready: %w", err)
		}
		var err error
		out, err = chromedp.Run(ctx, chromedp.CaptureScreenshot())
		if err != nil {
			return fmt.Errorf("photographing the page: %w", err)
		}
		return nil
	})
	return out, err
}

// run writes the page to a directory of its own, starts a browser, and hands
// both to draw.
//
// The page gets a temporary directory rather than sitting beside whatever the
// caller means to write, because callers pass bare file names and "beside the
// output" then means the working directory — a run that failed half way used to
// leave HTML in the repository root.
func run(content []byte, draw func(ctx context.Context, url string) error) error {
	dir, err := os.MkdirTemp("", "snapshot-")
	if err != nil {
		return fmt.Errorf("making a directory for the page: %w", err)
	}
	defer os.RemoveAll(dir)

	page := filepath.Join(dir, "page.html")
	if err := os.WriteFile(page, content, 0o600); err != nil {
		return fmt.Errorf("writing the page: %w", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, Timeout)
	defer cancel()

	return draw(ctx, "file://"+page)
}
