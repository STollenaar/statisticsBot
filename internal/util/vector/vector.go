// Package vector holds the small amount of linear algebra this bot does on
// sentence embeddings.
//
// It sits apart from the packages that use it because more than one does: the
// charts compare people by the cosine of their mean embedding and cluster a
// sample of messages into topics, and a Wrapped asks the same two questions in
// words rather than in pictures. Everything here runs on a sample or on
// per-group centroids, never on the full table — see database.maxAnalyticsRows.
package vector

import (
	"math"
	"math/rand/v2"
)

// Cosine returns the cosine similarity of two equal-length vectors, or 0 when
// either is degenerate. Mismatched lengths give 0 rather than panicking, so one
// odd row cannot take a chart down.
func Cosine(a, b []float32) float64 {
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

// Mean returns the component-wise mean of a set of equal-length vectors.
func Mean(vectors [][]float32) []float32 {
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

// kmeansIterations bounds Lloyd's algorithm. Assignments on embedding samples
// settle well inside this; the cap is there so a pathological sample cannot make
// a Discord interaction time out.
const kmeansIterations = 40

// KMeans partitions vectors into k clusters, returning each row's cluster index
// and the cluster centroids.
//
// Initialised with k-means++ so the clusters do not collapse onto each other,
// and seeded fixedly for the same reason the chart projection is: the same question asked
// twice should draw the same picture. Distance is Euclidean on the raw vectors;
// the embeddings are not normalised, so this is not identical to cosine
// clustering, but on sentence-transformer output of similar magnitudes the two
// agree closely enough for a topic breakdown.
func KMeans(vectors [][]float32, k int) (assignments []int, centroids [][]float32) {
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
			if m := Mean(members); m != nil {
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

// Unit scales a vector to length one, or returns nil if it has no length.
//
// Clustering is Euclidean, and sentence-transformer output is not normalised:
// left alone, the longest and most emphatic messages sit furthest from the
// origin and k-means splits the data by how much was said rather than by what
// was said about. On unit vectors Euclidean distance is a monotone function of
// the cosine, so the clusters become the ones a reader would call topics.
func Unit(v []float32) []float32 {
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	if norm == 0 {
		return nil
	}
	norm = math.Sqrt(norm)
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) / norm)
	}
	return out
}
