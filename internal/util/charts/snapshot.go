package charts

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	browser "github.com/stollenaar/statisticsbot/internal/util/snapshot"
)

// A chart is a picture, and the only thing that can draw an ECharts option is
// ECharts, so every chart this package produces is a screenshot of a page in a
// headless browser.
//
// This used to be go-echarts' own snapshot-chromedp. That library has not been
// released since November 2024, and chromedp has since rewritten its API around
// generics — a chromedp upgrade stopped the vendored library compiling, which
// took the whole build down, and there was no version of it to move to. What we
// used of it was one function, and the browser half of that function is now
// internal/util/snapshot, which the Wrapped cards share. It is imported as
// browser here because the tests already have a helper called snapshot.

const (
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
	dataURL, err := browser.Eval(content, echartsInstanceDOM, canvasJS)
	if err != nil {
		return err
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
