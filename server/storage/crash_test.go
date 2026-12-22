package storage

import (
	"bufio"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const crashDirEnv = "VECDB_CRASH_TEST_DIR"

// TestCrashWriter is not a test of its own. TestKillDuringWrites runs it in a
// second process, where it writes until it is killed and prints confirmed writes.
func TestCrashWriter(t *testing.T) {
	dir := os.Getenv(crashDirEnv)
	if dir == "" {
		t.Skip("only runs inside TestKillDuringWrites")
	}
	DataDir = dir
	snapshotMin = 20_000 // so that kills also land inside snapshots
	reload(t)
	start := time.Now().UnixNano()
	for i := 0; ; i++ {
		id := fmt.Sprintf("%d-%d", start, i)
		put(t, "t", vec(id, float32(i), 1, 2, 3))
		fmt.Printf("CONFIRMED %s %d\n", id, i)
	}
}

func TestKillDuringWrites(t *testing.T) {
	dir := setupTempStorage(t)
	confirmed := make(map[string]float32)
	for round := 0; round < 15; round++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCrashWriter$")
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
			var id string
			var value float32
			if rest, ok := strings.CutPrefix(lines.Text(), "CONFIRMED "); ok {
				if n, _ := fmt.Sscan(rest, &id, &value); n == 2 {
					confirmed[id] = value
				}
			}
		}
		cmd.Wait()

		reload(t)
		got := contents(t, "t")
		for id, value := range confirmed {
			if v, ok := got[id]; !ok || v.Values[0] != value {
				t.Fatalf("round %d: confirmed write %s is missing or wrong: %+v", round, id, v)
			}
		}
		if extra := len(got) - len(confirmed); extra > round+1 {
			t.Fatalf("round %d: %d vectors were never confirmed", round, extra)
		}
		ResetForTest() // release the folder for the next writer
	}
	if _, err := os.Stat(tableDir("t") + "/snapshot"); err != nil || len(confirmed) < 100 {
		t.Fatalf("test did too little: %d confirmed writes, snapshot: %v", len(confirmed), err)
	}
	t.Logf("%d confirmed writes survived", len(confirmed))
}
