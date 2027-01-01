package vector

import (
	"math"
	"testing"
)

func TestCosine(t *testing.T) {
	if got := Cosine([]float32{1, 0}, []float32{1, 0}); math.Abs(got-1) > 1e-6 {
		t.Errorf("cosine of a vector with itself = %v, want 1", got)
	}
	if got := Cosine([]float32{1, 0}, []float32{0, 1}); math.Abs(got) > 1e-6 {
		t.Errorf("cosine of orthogonal vectors = %v, want 0", got)
	}
	// Mismatched lengths give 0 rather than panicking, so one odd row cannot
	// take down whatever is being drawn.
	if got := Cosine([]float32{1, 0}, []float32{1, 0, 0}); got != 0 {
		t.Errorf("cosine of mismatched lengths = %v, want 0", got)
	}
	if got := Cosine(nil, nil); got != 0 {
		t.Errorf("cosine of nothing = %v, want 0", got)
	}
}

func TestMean(t *testing.T) {
	got := Mean([][]float32{{0, 10}, {2, 20}, {4, 30}})
	if len(got) != 2 || got[0] != 2 || got[1] != 20 {
		t.Errorf("mean = %v, want [2 20]", got)
	}
	// A row of the wrong width is skipped rather than failing the whole set.
	if got := Mean([][]float32{{1, 1}, {9}}); len(got) != 2 || got[0] != 1 {
		t.Errorf("mean with an odd row = %v, want [1 1]", got)
	}
	if Mean(nil) != nil {
		t.Error("mean of nothing should be nil")
	}
}

// TestKMeansSplitsBlobs: two tight, well-separated groups must split exactly.
func TestKMeansSplitsBlobs(t *testing.T) {
	var blobs [][]float32
	for range 15 {
		blobs = append(blobs, []float32{0, 0})
	}
	for range 15 {
		blobs = append(blobs, []float32{50, 50})
	}
	assignments, centroids := KMeans(blobs, 2)
	if len(centroids) != 2 {
		t.Fatalf("got %d centroids, want 2", len(centroids))
	}
	for i := 1; i < 15; i++ {
		if assignments[i] != assignments[0] {
			t.Fatal("split the first blob across clusters")
		}
	}
	for i := 16; i < 30; i++ {
		if assignments[i] != assignments[15] {
			t.Fatal("split the second blob across clusters")
		}
	}
	if assignments[0] == assignments[15] {
		t.Fatal("merged two separated blobs into one cluster")
	}
}
