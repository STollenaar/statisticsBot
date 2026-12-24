package charts

import (
	"math"
	"math/rand/v2"
)

// Vector maths for the embedding-backed charts. All of it runs on a sample or on
// per-group centroids, never on the full table: see database.maxAnalyticsRows.

// cosine returns the cosine similarity of two equal-length vectors, or 0 when
// either is degenerate. Mismatched lengths give 0 rather than panicking, so one
// odd row cannot take a chart down.
func cosine(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// mean returns the component-wise mean of a set of equal-length vectors.
func mean(vectors [][]float32) []float32 {
	if len(vectors) == 0 {
		return nil
	}
	sum := make([]float64, len(vectors[0]))
	var n int
	for _, v := range vectors {
		if len(v) != len(sum) {
			continue
		}
		for i, x := range v {
			sum[i] += float64(x)
		}
		n++
	}
	if n == 0 {
		return nil
	}
	out := make([]float32, len(sum))
	for i, s := range sum {
		out[i] = float32(s / float64(n))
	}
	return out
}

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
	centre := mean(vectors)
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

// kmeansIterations bounds Lloyd's algorithm. Assignments on embedding samples
// settle well inside this; the cap is there so a pathological sample cannot make
// a Discord interaction time out.
const kmeansIterations = 40

// kmeans partitions vectors into k clusters, returning each row's cluster index
// and the cluster centroids.
//
// Initialised with k-means++ so the clusters do not collapse onto each other,
// and seeded fixedly for the same reason projectTo2D is: the same question asked
// twice should draw the same picture. Distance is Euclidean on the raw vectors;
// the embeddings are not normalised, so this is not identical to cosine
// clustering, but on sentence-transformer output of similar magnitudes the two
// agree closely enough for a topic breakdown.
func kmeans(vectors [][]float32, k int) (assignments []int, centroids [][]float32) {
	if len(vectors) == 0 || k <= 0 {
		return nil, nil
	}
	if k > len(vectors) {
		k = len(vectors)
	}
	rng := rand.New(rand.NewPCG(3, 4))

	// k-means++: first centre at random, each next one chosen with probability
	// proportional to its squared distance from the nearest centre already
	// picked.
	centroids = append(centroids, clone(vectors[rng.IntN(len(vectors))]))
	for len(centroids) < k {
		weights := make([]float64, len(vectors))
		var total float64
		for i, v := range vectors {
			_, d := nearest(v, centroids)
			weights[i] = d * d
			total += weights[i]
		}
		if total == 0 {
			break // every row coincides with a centre already chosen
		}
		target, cumulative := rng.Float64()*total, 0.0
		pick := len(vectors) - 1
		for i, w := range weights {
			if cumulative += w; cumulative >= target {
				pick = i
				break
			}
		}
		centroids = append(centroids, clone(vectors[pick]))
	}

	assignments = make([]int, len(vectors))
	for range kmeansIterations {
		moved := false
		for i, v := range vectors {
			if c, _ := nearest(v, centroids); c != assignments[i] {
				assignments[i], moved = c, true
			}
		}
		if !moved {
			break
		}
		for c := range centroids {
			var members [][]float32
			for i, v := range vectors {
				if assignments[i] == c {
					members = append(members, v)
				}
			}
			// An emptied cluster keeps its old centre rather than being dropped,
			// so the cluster indices stay stable for the caller.
			if m := mean(members); m != nil {
				centroids[c] = m
			}
		}
	}
	return assignments, centroids
}

// nearest returns the index of the closest centroid and the Euclidean distance
// to it.
func nearest(v []float32, centroids [][]float32) (int, float64) {
	best, bestDist := 0, math.Inf(1)
	for i, c := range centroids {
		if d := euclidean(v, c); d < bestDist {
			best, bestDist = i, d
		}
	}
	return best, bestDist
}

func euclidean(a, b []float32) float64 {
	if len(a) != len(b) {
		return math.Inf(1)
	}
	var s float64
	for i := range a {
		d := float64(a[i]) - float64(b[i])
		s += d * d
	}
	return math.Sqrt(s)
}

func clone(v []float32) []float32 {
	out := make([]float32, len(v))
	copy(out, v)
	return out
}
