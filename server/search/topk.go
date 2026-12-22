package search

// hit is a slot of a vector block and its score.
type hit struct {
	slot  int
	score float32
}

// topK keeps the k best hits offered to it, as a heap with the worst on top.
type topK struct {
	k    int
	hits []hit
}

func (t *topK) offer(slot int, score float32) {
	if len(t.hits) < t.k {
		t.hits = append(t.hits, hit{slot, score})
		for i := len(t.hits) - 1; i > 0; {
			parent := (i - 1) / 2
			if t.hits[parent].score <= t.hits[i].score {
				break
			}
			t.hits[parent], t.hits[i] = t.hits[i], t.hits[parent]
			i = parent
		}
		return
	}
	if score <= t.hits[0].score {
		return
	}
	t.hits[0] = hit{slot, score}
	for i := 0; ; {
		child := 2*i + 1
		if child >= len(t.hits) {
			return
		}
		if child+1 < len(t.hits) && t.hits[child+1].score < t.hits[child].score {
			child++
		}
		if t.hits[i].score <= t.hits[child].score {
			return
		}
		t.hits[i], t.hits[child] = t.hits[child], t.hits[i]
		i = child
	}
}
