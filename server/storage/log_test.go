package storage

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

// replay opens the log at path and returns the vectors it leaves in place.
func replay(t *testing.T, path string) (map[string]models.Vector, *walLog, error) {
	t.Helper()
	got := make(map[string]models.Vector)
	l, err := openLog(path, func(o op) { o.applyTo(got) })
	if l != nil {
		t.Cleanup(func() { l.close() })
	}
	return got, l, err
}

func mustAppend(t *testing.T, l *walLog, payload []byte) {
	t.Helper()
	if err := l.append(payload); err != nil {
		t.Fatal(err)
	}
}

func vec(id string, values ...float32) models.Vector {
	return models.Vector{ID: id, Values: values}
}

func TestLogRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal")
	_, l, err := replay(t, path)
	if err != nil {
		t.Fatal(err)
	}
	a := models.Vector{ID: "a", Values: []float32{0.5, -2}, Meta: map[string]string{"text": "naïve\nline", "": "x"}}
	mustAppend(t, l, encodePut([]models.Vector{a, vec("b", 1, 2)}))
	mustAppend(t, l, encodeDelete([]string{"b"}))
	mustAppend(t, l, encodePut([]models.Vector{vec("c", 3, 4)}))
	l.close()

	got, _, err := replay(t, path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]models.Vector{"a": a, "c": vec("c", 3, 4)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// writeLog returns the bytes of a log holding "a" and "b", and where "b" starts.
func writeLog(t *testing.T) (data []byte, lastStart int64) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wal")
	_, l, err := replay(t, path)
	if err != nil {
		t.Fatal(err)
	}
	mustAppend(t, l, encodePut([]models.Vector{vec("a", 1, 2)}))
	lastStart = l.size
	mustAppend(t, l, encodePut([]models.Vector{vec("b", 3, 4)}))
	l.close()
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data, lastStart
}

func TestUnfinishedLastRecordIsCut(t *testing.T) {
	full, lastStart := writeLog(t)
	tails := map[string][]byte{
		"bad payload at end": append(bytes.Clone(full[:len(full)-1]), full[len(full)-1]^1),
		"zero filled":        append(bytes.Clone(full[:lastStart]), make([]byte, 100)...),
	}
	for n := lastStart; n < int64(len(full)); n++ {
		tails["cut at "+string(rune('0'+n-lastStart))] = bytes.Clone(full[:n])
	}
	for name, data := range tails {
		path := filepath.Join(t.TempDir(), "wal")
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
		got, l, err := replay(t, path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(got) != 1 || got["a"].ID != "a" {
			t.Fatalf("%s: got %+v, want only a", name, got)
		}
		if removed := data[lastStart:]; len(removed) > 0 {
			saved, err := os.ReadFile(path + ".cut")
			if err != nil || !bytes.Equal(saved, removed) {
				t.Fatalf("%s: removed bytes not saved: %v", name, err)
			}
		}
		mustAppend(t, l, encodePut([]models.Vector{vec("c", 5, 6)}))
		l.close()
		got, _, err = replay(t, path)
		if err != nil || len(got) != 2 || got["c"].ID != "c" {
			t.Fatalf("%s: after appending got %+v, %v", name, got, err)
		}
	}
}

func TestUnfinishedHeaderIsAnEmptyLog(t *testing.T) {
	for n := 0; n < len(fileMagic); n++ {
		path := filepath.Join(t.TempDir(), "wal")
		if err := os.WriteFile(path, []byte(fileMagic[:n]), 0644); err != nil {
			t.Fatal(err)
		}
		_, l, err := replay(t, path)
		if err != nil {
			t.Fatal(err)
		}
		mustAppend(t, l, encodePut([]models.Vector{vec("a", 1)}))
		l.close()
		if got, _, err := replay(t, path); err != nil || len(got) != 1 {
			t.Fatalf("header cut at %d: got %+v, %v", n, got, err)
		}
	}
}

func TestDamageBeforeTheEndIsReported(t *testing.T) {
	full, lastStart := writeLog(t)
	for i := int64(0); i < lastStart; i++ {
		data := bytes.Clone(full)
		data[i] ^= 0x40
		path := filepath.Join(t.TempDir(), "wal")
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := replay(t, path); err == nil {
			t.Fatalf("flipped byte %d went unnoticed", i)
		}
		if after, _ := os.ReadFile(path); !bytes.Equal(after, data) {
			t.Fatalf("flipped byte %d: damaged log was changed", i)
		}
	}
}

// faultyFile fails chosen operations on a real file.
type faultyFile struct {
	logFile
	failWrite, failSync, failTruncate bool
}

var errDisk = errors.New("disk failure")

func (f *faultyFile) WriteAt(p []byte, off int64) (int, error) {
	if f.failWrite {
		n, _ := f.logFile.WriteAt(p[:len(p)/2], off)
		return n, errDisk
	}
	return f.logFile.WriteAt(p, off)
}

func (f *faultyFile) Sync() error {
	if f.failSync {
		f.failSync = false // the rollback's own sync works
		return errDisk
	}
	return f.logFile.Sync()
}

func (f *faultyFile) Truncate(n int64) error {
	if f.failTruncate {
		return errDisk
	}
	return f.logFile.Truncate(n)
}

func TestFailedAppend(t *testing.T) {
	for name, tc := range map[string]struct {
		fault  faultyFile
		usable bool
	}{
		"write fails":    {faultyFile{failWrite: true}, true},
		"sync fails":     {faultyFile{failSync: true}, true},
		"rollback fails": {faultyFile{failWrite: true, failTruncate: true}, false},
	} {
		path := filepath.Join(t.TempDir(), "wal")
		_, l, err := replay(t, path)
		if err != nil {
			t.Fatal(err)
		}
		mustAppend(t, l, encodePut([]models.Vector{vec("a", 1)}))
		real := l.f
		tc.fault.logFile = real
		l.f = &tc.fault
		if err := l.append(encodePut([]models.Vector{vec("lost", 1)})); err == nil {
			t.Fatalf("%s: append succeeded", name)
		}
		l.f = real

		err = l.append(encodePut([]models.Vector{vec("b", 1)}))
		if (err == nil) != tc.usable {
			t.Fatalf("%s: next append: %v, want usable=%v", name, err, tc.usable)
		}
		l.close()
		got, _, err := replay(t, path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, ok := got["lost"]; ok || got["a"].ID != "a" {
			t.Fatalf("%s: got %+v", name, got)
		}
	}
}
