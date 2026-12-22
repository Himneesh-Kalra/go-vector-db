package models

// DominantDim returns the most common vector size in table, ignoring the vector
// with skipID. Ties go to the smaller size. It returns 0 if there is none.
func DominantDim(table map[string]Vector, skipID string) int {
	counts := make(map[int]int)
	best := 0
	for id, vec := range table {
		n := len(vec.Values)
		if id == skipID || n == 0 {
			continue
		}
		counts[n]++
		if counts[n] > counts[best] || (counts[n] == counts[best] && n < best) {
			best = n
		}
	}
	return best
}

type Vector struct {
	ID     string            `json:"id"`
	Values []float32         `json:"values"`
	Meta   map[string]string `json:"meta,omitempty"`
}
