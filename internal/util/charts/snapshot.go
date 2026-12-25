package charts

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// A chart is a picture, and the only thing that can draw an ECharts option is
// ECharts, so every chart this package produces is a screenshot of a page in a
// headless browser.
//
// This used to be go-echarts' own snapshot-chromedp. That library has not been
// released since November 2024, and chromedp has since rewritten its API around
// generics — a chromedp upgrade stopped the vendored library compiling, which
// took the whole build down, and there was no version of it to move to. What we
// used of it was one function, and that function is the thirty lines below, so
// it is ours now: a chromedp upgrade from here is a change to this file at
// worst, not a dependency with no upstream.

const (
	// snapshotTimeout bounds one screenshot.
	//
	// A chart draws in about a second, so this is not a deadline anything real
	// approaches; it is there because the failure it guards against is a
	// browser that never answers, and without a bound that hangs the command
	// that asked for the chart rather than failing it.
	snapshotTimeout = 60 * time.Second

	// echartsInstanceDOM is the div ECharts marks as its own once it has
	// initialised on it, which is the first moment there is anything to
	// photograph.
	echartsInstanceDOM = "div[_echarts_instance_]"

	// canvasJS asks the chart for its own canvas as a PNG data URL.
	//
	// getDataURL rather than a screenshot of the viewport: it exports the
	// canvas at the canvas's own size, which is why the chart's pixel
	// dimensions are fixed in layout.go and come out the same whatever size
	// window the browser happened to open. The toolbox is excluded because it
	// is a row of controls for a reader who can click, and nobody can click a
	// PNG in a Discord message.
	canvasJS = `echarts.getInstanceByDom(document.querySelector('` + echartsInstanceDOM + `'))` +
		`.getDataURL({type: 'png', pixelRatio: 1, excludeComponents: ['toolbox']})`
)

// snapshotChart draws one chart's HTML in a headless browser and writes the
// picture to path.
//
// Returns an error rather than hanging when no browser can be started, which is
// what lets the tests skip themselves on a machine that has none.
func snapshotChart(content []byte, path string) error {
	// The page goes in a directory of its own rather than beside the image the
	// way the old library did it. Callers pass a bare file name — GenerateChart
	// names the image after the clock — so "beside the image" meant the working
	// directory, and a chart that failed between writing the page and deleting
	// it left the HTML in the repository root.
	dir, err := os.MkdirTemp("", "chart-snapshot-")
	if err != nil {
		return fmt.Errorf("making a directory for the page: %w", err)
	}
	defer os.RemoveAll(dir)

	page := filepath.Join(dir, "chart.html")
	if err := os.WriteFile(page, content, 0o600); err != nil {
		return fmt.Errorf("writing the page: %w", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()

	// Waiting for the div, not for the page to load: the assets come from a
	// CDN and the charts initialise as the page's scripts run, so the load
	// event says nothing about whether there is a chart yet.
	if _, err := chromedp.Run(ctx, chromedp.Steps(
		chromedp.Navigate("file://"+page),
		chromedp.WaitVisible(chromedp.CSS(echartsInstanceDOM)),
	)); err != nil {
		return fmt.Errorf("drawing the chart: %w", err)
	}

	dataURL, err := chromedp.Run(ctx, chromedp.Evaluate[string](canvasJS))
	if err != nil {
		return fmt.Errorf("reading the canvas: %w", err)
	}

	// "data:image/png;base64,<the picture>".
	_, encoded, found := strings.Cut(dataURL, ",")
	if !found {
		return fmt.Errorf("the canvas came back as %.40q, which is not a data url", dataURL)
	}
	image, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return fmt.Errorf("decoding the canvas: %w", err)
	}
	return os.WriteFile(path, image, 0o644)
}
