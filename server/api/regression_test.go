package api

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"testing"
)

// Uses a real socket so Fiber reuses its request buffers as it does in production.
func TestTableNamesSurviveLaterRequests(t *testing.T) {
	setupTestAPI(t)
	app := SetupRoutes()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = app.Listener(ln) }()
	defer func() { _ = app.Shutdown() }()
	base := "http://" + ln.Addr().String()

	tables := []string{"alpha", "bravo", "cccccccc"}
	for _, table := range tables {
		resp, err := http.Post(base+"/insert/"+table, "application/json", bytes.NewBufferString(`{"id":"1","values":[1,2]}`))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	for _, table := range tables {
		resp, err := http.Get(base + "/vectors/" + table)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("GET /vectors/%s: status %d, want 200", table, resp.StatusCode)
		}
	}
}
