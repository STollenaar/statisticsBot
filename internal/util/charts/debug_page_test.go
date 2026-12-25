package charts

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// The debug page has to offer exactly what the form does.
func TestCombinationsMatchTheForm(t *testing.T) {
	combos := Combinations()
	if len(combos) == 0 {
		t.Fatal("no combinations")
	}
	seen := map[Combination]bool{}
	for _, combo := range combos {
		if seen[combo] {
			t.Errorf("%s listed twice", combo.Label())
		}
		seen[combo] = true

		// Each one must be a pair the menus agree on and a form that submits.
		if !compatible(combo.ChartType, combo.Metric) {
			t.Errorf("%s is not a pair the form offers", combo.Label())
		}
		if tracker := combo.Tracker("1", "30d"); !tracker.CanGenerate() {
			t.Errorf("%s is missing %s", combo.Label(),
				strings.Join(tracker.Missing(), ", "))
		}
		// And it has to be named in words, not field values.
		if strings.Contains(combo.Label(), ";") {
			t.Errorf("label %q carries the select-menu encoding", combo.Label())
		}
	}
}

// Every chart on the page must actually draw in a browser.
//
// This is the only test that can catch a chart ECharts throws on. An option
// that cannot be laid out still serializes to perfectly good HTML, and a NaN is
// dropped during marshalling rather than appearing in it, so the Go-side tests
// see nothing wrong while the browser shows an empty box. That is exactly how
// the heatmap of similarity between channels was broken.
func TestDebugPageDrawsEveryChart(t *testing.T) {
	seed(t)
	combos := Combinations()

	path := filepath.Join(t.TempDir(), "charts.html")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := DebugPage(file, testGuild, "30d", combos); err != nil {
		t.Fatalf("building the page: %v", err)
	}
	file.Close()

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, browserTimeout)
	defer cancel()

	if _, err := chromedp.Run(ctx, chromedp.Steps(
		chromedp.Navigate("file://"+path),
		// The charts initialise as the page's scripts run; there is no single
		// event that says they all have.
		chromedp.Sleep(10*time.Second),
	)); err != nil {
		t.Skipf("no usable browser: %v", err)
	}

	containers, err := chromedp.Run(ctx,
		chromedp.Evaluate[int](`document.querySelectorAll('div[_echarts_instance_]').length`))
	if err != nil {
		t.Fatalf("counting the charts: %v", err)
	}

	// How much of each canvas is not blank white, in the same order as the
	// combinations. A canvas that exists and has a size is not the same as a
	// chart: an option ECharts cannot lay out leaves a correctly sized white
	// rectangle. Reading the pixels is the only way to tell from outside the
	// browser.
	painted, err := chromedp.Run(ctx,
		chromedp.Evaluate[[]float64](`(function(){
			var out=[];
			document.querySelectorAll('div[_echarts_instance_]').forEach(function(d){
				var c=d.querySelector('canvas');
				if(!c||!c.width||!c.height){out.push(-1);return;}
				var px=c.getContext('2d').getImageData(0,0,c.width,c.height).data;
				var ink=0;
				for(var p=0;p<px.length;p+=4){
					if(px[p+3]<16) continue;
					if(px[p]>245&&px[p+1]>245&&px[p+2]>245) continue;
					ink++;
				}
				out.push(ink/(c.width*c.height));
			});
			return out;
		})()`))
	if err != nil {
		t.Fatalf("reading the canvases: %v", err)
	}

	if containers != len(combos) {
		t.Errorf("page holds %d charts, want %d", containers, len(combos))
	}

	// The emptiest real chart here is a line of a dozen points, which covers
	// about half a percent of its canvas. A chart that threw covers none of
	// it, and one drawing only its own title covers a fraction of that.
	const leastInk = 0.002
	var worst float64 = 1
	var worstLabel string
	for i, ink := range painted {
		label := strconv.Itoa(i)
		if i < len(combos) {
			label = combos[i].Label()
		}
		if ink < worst {
			worst, worstLabel = ink, label
		}
		switch {
		case ink < 0:
			t.Errorf("no canvas at all: %s", label)
		case ink < leastInk:
			t.Errorf("drew nothing to speak of (%.4f of the canvas): %s", ink, label)
		}
	}
	t.Logf("%d combinations, %d containers, emptiest is %s at %.4f",
		len(combos), containers, worstLabel, worst)
}
