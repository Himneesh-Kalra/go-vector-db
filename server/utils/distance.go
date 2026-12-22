// COSINE DISTANCE ALGORITHM
package utils

import (
	"fmt"
	"math"
)

func CosineSimilarity(a, b []float32) float32 {
	if len(a) != len(b) {
		fmt.Printf("Dimension mismatch. wrong query size. len(a): %d \t len(b): %d \n \n", len(a), len(b))
		return 0
	}
	// The squares of large values do not fit in a float32.
	var dot, normA, normB float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		normA += x * x
		normB += y * y
	}

	if normA == 0 || normB == 0 {
		return 0
	}
	return float32(dot / (math.Sqrt(normA) * math.Sqrt(normB)))
}
