package charts

import (
	"math"
	"math/rand/v2"

	"github.com/stollenaar/statisticsbot/internal/util/vector"
)

// The projection behind the topic map. The parts of the vector maths that more
// than one package needs — cosine, the mean of a set, k-means — live in
// internal/util/vector; this is the piece that only a chart wants, because it
// returns chart Points.

// pcaIterations is how many power-iteration steps each component gets.
//
// Power iteration converges geometrically in the ratio of the top two
// eigenvalues, and embedding covariance spectra are steep enough that this is
// comfortably past the point where another step moves a plotted pixel.
const pcaIterations = 60

// projectTo2D reduces vectors to two dimensions by principal component
// analysis, returning one (x, y) per input row in the same order.
//
// Implemented as power iteration against the data matrix rather than by forming
// the 384x384 covariance matrix: each step is two matrix-vector products, which
// for a few thousand rows is microseconds, and it avoids the quadratic memory.
// The second component is found by deflating the first out of the data, which is
// what makes the two axes orthogonal and so the picture honest.
//
// There is no attempt at UMAP or t-SNE here. Both would show tighter clusters,
// and neither has a maintained pure-Go implementation; PCA's weakness is that it
// is linear, so expect broad neighbourhoods rather than crisp islands.
//
// explained is the share of the data's spread the two axes carry, which for
// sentence embeddings is small. It is reported rather than hidden: a reader
// looking at a flat cloud of dots is entitled to know that the picture is two
// directions out of hundreds, and that two points sitting together in it are
// not necessarily close.
func projectTo2D(vectors [][]float32) (points []Point, explained float64) {
	if len(vectors) == 0 {
		return nil, 0
	}
	dim := len(vectors[0])

	// Centre the data. PCA without centring finds the direction of the mean,
	// which for embeddings is one dominant blob and tells you nothing.
	centre := vector.Mean(vectors)
	rows := make([][]float64, 0, len(vectors))
	// The spread of the data before any of it is thrown away, so the caller
	// can be told how much of it the two axes actually carry.
	var total float64
	for _, v := range vectors {
		if len(v) != dim {
			continue
		}
		row := make([]float64, dim)
		for i, x := range v {
			row[i] = float64(x) - float64(centre[i])
			total += row[i] * row[i]
		}
		rows = append(rows, row)
	}

	first := topComponent(rows, dim)
	// Deflate: remove each row's projection onto the first component so the
	// second search cannot rediscover it.
	scores := make([]float64, len(rows))
	for i, row := range rows {
		scores[i] = dot(row, first)
	}
	for i, row := range rows {
		for j := range row {
			row[j] -= scores[i] * first[j]
		}
	}
	second := topComponent(rows, dim)

	points = make([]Point, len(rows))
	var kept float64
	for i, row := range rows {
		// scores[i] was taken before deflation, so it is still the first
		// component's coordinate; the row itself is now deflated, which is
		// exactly what the second coordinate should be measured against.
		points[i] = Point{X: scores[i], Y: dot(row, second)}
		kept += points[i].X*points[i].X + points[i].Y*points[i].Y
	}
	if total > 0 {
		explained = kept / total
	}
	return points, explained
}

// topComponent returns the leading right singular vector of rows by power
// iteration, normalised.
func topComponent(rows [][]float64, dim int) []float64 {
	// Fixed seed: the same data must produce the same picture twice, and a chart
	// that reshuffles its axes between renders looks broken.
	rng := rand.New(rand.NewPCG(1, 2))
	v := make([]float64, dim)
	for i := range v {
		v[i] = rng.NormFloat64()
	}
	normalise(v)

	work := make([]float64, dim)
	for range pcaIterations {
		// work = X^T (X v)
		clear(work)
		for _, row := range rows {
			s := dot(row, v)
			for j, x := range row {
				work[j] += s * x
			}
		}
		if normalise(work) == 0 {
			// Degenerate data (all rows identical after centring); any unit
			// vector is as good as another and the projection will be a point.
			return v
		}
		copy(v, work)
	}
	return v
}

func dot(a, b []float64) float64 {
	var s float64
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

// normalise scales v to unit length in place and returns the norm it had.
func normalise(v []float64) float64 {
	var n float64
	for _, x := range v {
		n += x * x
	}
	n = math.Sqrt(n)
	if n == 0 {
		return 0
	}
	for i := range v {
		v[i] /= n
	}
	return n
}
