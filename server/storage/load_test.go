package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestJSONTablesAreImportedOnce(t *testing.T) {
	dir := setupTempStorage(t)
	const old = `{"a":{"id":"a","values":[1,2],"meta":{"k":"v"}},"b":{"id":"b","values":[3,4]}}`
	write(t, filepath.Join(dir, "docs.json"), old)
	write(t, filepath.Join(dir, "empty.json"), `{}`)
	reload(t)

	want := map[string]models.Vector{
		"a": {ID: "a", Values: []float32{1, 2}, Meta: map[string]string{"k": "v"}},
		"b": vec("b", 3, 4),
	}
	if got := contents(t, "docs"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	contents(t, "empty")

	// The JSON file stays, but must not bring deleted vectors back.
	if _, err := DeleteVector("docs", "a"); err != nil {
		t.Fatal(err)
	}
	reload(t)
	if got := contents(t, "docs"); len(got) != 1 || got["b"].ID != "b" {
		t.Fatalf("after restart got %+v, want only b", got)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "docs.json")); string(data) != old {
		t.Fatalf("original file changed to %s", data)
	}
}

func TestSampleTablesImport(t *testing.T) {
	files, _ := filepath.Glob("../data/*.json")
	if len(files) == 0 {
		t.Fatal("no sample tables found")
	}
	dir := setupTempStorage(t)
	want := make(map[string]map[string]models.Vector)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var vectors map[string]models.Vector
		if err := json.Unmarshal(data, &vectors); err != nil {
			t.Fatal(err)
		}
		base := filepath.Base(file)
		want[base[:len(base)-len(".json")]] = vectors
		write(t, filepath.Join(dir, base), string(data))
	}
	reload(t) // imports
	reload(t) // reads the imported files
	for table, vectors := range want {
		if got := contents(t, table); !reflect.DeepEqual(got, vectors) {
			t.Errorf("%s: got %+v, want %+v", table, got, vectors)
		}
	}
}

func TestDamageStaysInOneTable(t *testing.T) {
	for _, file := range []string{"wal", "snapshot"} {
		dir := setupTempStorage(t)
		put(t, "good", vec("a", 1))
		put(t, "bad", vec("a", 1))
		if err := tables["bad"].snapshot(); err != nil {
			t.Fatal(err)
		}
		put(t, "bad", vec("b", 1))
		put(t, "bad", vec("c", 1))
		path := filepath.Join(dir, "tables", "bad", file)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data[len(fileMagic)+recordHeaderSize] ^= 1
		write(t, path, string(data))

		reload(t)
		put(t, "good", vec("b", 2))
		if err := InsertVector("bad", vec("d", 1)); err == nil {
			t.Errorf("%s damaged: insert succeeded", file)
		}
		if after, _ := os.ReadFile(path); string(after) != string(data) {
			t.Errorf("%s damaged: file was changed", file)
		}
	}
}

func TestLeftoversOfACrashAreRemoved(t *testing.T) {
	dir := setupTempStorage(t)
	put(t, "t", vec("a", 1))
	halfImport := filepath.Join(dir, "tables", "docs.importing")
	halfSnapshot := filepath.Join(dir, "tables", "t", "snapshot.tmp")
	write(t, filepath.Join(halfImport, "snapshot"), "half")
	write(t, halfSnapshot, "half")
	write(t, filepath.Join(dir, "docs.json"), `{"x":{"id":"x","values":[1]}}`)

	reload(t)
	contents(t, "t")
	if got := contents(t, "docs"); len(got) != 1 {
		t.Fatalf("interrupted import was not redone: %+v", got)
	}
	for _, path := range []string{halfImport, halfSnapshot} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there", path)
		}
	}
}

func TestDataFolderHasOneServer(t *testing.T) {
	dir := setupTempStorage(t)
	other, err := os.Create(filepath.Join(dir, "LOCK"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := LoadAll(); err == nil {
		t.Fatal("loaded a folder that another server holds")
	}
	other.Close()
	reload(t)
}
