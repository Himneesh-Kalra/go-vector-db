package storage

import (
	"bufio"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

const crashBatchSize = 40

// TestCrashBatchWriter is run by TestKillDuringBatches in a second process.
func TestCrashBatchWriter(t *testing.T) {
	dir := os.Getenv(crashDirEnv)
	if dir == "" {
		t.Skip("only runs inside TestKillDuringBatches")
	}
	DataDir = dir
	snapshotMin = 200_000
	reload(t)
	start := time.Now().UnixNano()
	for i := 0; ; i++ {
		doc := fmt.Sprintf("%d-%d", start, i)
		batch := make([]models.Vector, crashBatchSize)
		for j := range batch {
			batch[j] = models.Vector{ID: fmt.Sprint(doc, "#", j), Values: []float32{1, 2, 3}, Meta: map[string]string{"source": doc}}
		}
		put(t, "t", batch...)
		fmt.Println("STORED", doc)
		if i%3 == 0 {
			fmt.Println("DELETING", doc)
			if n, err := DeleteWhere("t", map[string]string{"source": doc}, nil); err != nil || n != crashBatchSize {
				t.Fatalf("deleted %d, %v", n, err)
			}
			fmt.Println("DELETED", doc)
		}
		if i%10 == 0 {
			put(t, "temp", batch...)
			if err := Drop("temp", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// After a kill, every document is whole or absent, whatever was going on.
func TestKillDuringBatches(t *testing.T) {
	dir := setupTempStorage(t)
	state := make(map[string]string)
	for round := 0; round < 12; round++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCrashBatchWriter$")
		cmd.Env = append(os.Environ(), crashDirEnv+"="+dir)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(time.Duration(200+rand.Intn(300))*time.Millisecond, func() { cmd.Process.Kill() })
		for lines := bufio.NewScanner(out); lines.Scan(); {
			var what, doc string
			if n, _ := fmt.Sscan(lines.Text(), &what, &doc); n == 2 && (what == "STORED" || what == "DELETING" || what == "DELETED") {
				state[doc] = what
			}
		}
		cmd.Wait()

		reload(t)
		found := make(map[string]int)
		for _, v := range contents(t, "t") {
			found[v.Meta["source"]]++
		}
		for doc, n := range found {
			if n != crashBatchSize {
				t.Fatalf("round %d: document %s has %d of %d chunks", round, doc, n, crashBatchSize)
			}
			if state[doc] == "DELETED" {
				t.Fatalf("round %d: deleted document %s is back", round, doc)
			}
			if got := matching(t, "t", map[string]string{"source": doc}); len(got) != n {
				t.Fatalf("round %d: the filter finds %d of %d chunks", round, len(got), n)
			}
		}
		for doc, what := range state {
			if what == "STORED" && found[doc] == 0 {
				t.Fatalf("round %d: confirmed document %s is missing", round, doc)
			}
		}
		ResetForTest()
	}
	if len(state) < 50 {
		t.Fatalf("test did too little: %d documents", len(state))
	}
	t.Logf("%d documents checked", len(state))
}
