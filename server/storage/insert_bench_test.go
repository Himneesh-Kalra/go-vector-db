package storage

import (
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

// BenchmarkInsert reports the median time of one insert into tables of different sizes.
func BenchmarkInsert(b *testing.B) {
	for _, size := range []int{100, 100_000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			DataDir = b.TempDir()
			ResetForTest()
			values := make([]float32, 128)
			for i := range values {
				values[i] = float32(i)
			}
			batch := make([]models.Vector, 0, 1000)
			for i := 0; i < size; i++ {
				batch = append(batch, models.Vector{ID: fmt.Sprint(i), Values: values})
				if len(batch) == cap(batch) || i == size-1 {
					if err := PutBatch("t", batch, nil); err != nil {
						b.Fatal(err)
					}
					batch = batch[:0]
				}
			}
			times := make([]time.Duration, 0, b.N)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				start := time.Now()
				if err := InsertVector("t", models.Vector{ID: fmt.Sprint("new", i), Values: values}); err != nil {
					b.Fatal(err)
				}
				times = append(times, time.Since(start))
			}
			sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
			b.ReportMetric(float64(times[len(times)/2].Microseconds()), "median-µs")
		})
	}
}
