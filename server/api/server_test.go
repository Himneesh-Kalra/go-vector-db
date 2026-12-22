package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/config"
	"github.com/Himneesh-Kalra/go-vector-db/server/db"
	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

func setupTestAPI(t *testing.T) *httptest.Server {
	t.Helper()
	storage.DataDir = t.TempDir()
	storage.ResetForTest()
	config.AppConfig.LSHL = 6
	config.AppConfig.LSHK = 6
	db.UseLSH(0)
	return nil
}

func TestAPICRUDAndIncrementalLSH(t *testing.T) {
	setupTestAPI(t)
	app := SetupRoutes()

	// Insert v1
	body, _ := json.Marshal(models.Vector{ID: "v1", Values: []float32{1, 0, 0, 0}})
	req := httptest.NewRequest(http.MethodPost, "/insert/docs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("insert v1 failed: status=%v err=%v", resp.StatusCode, err)
	}

	// Search primes LSH index for "docs"
	sBody, _ := json.Marshal(SearchRequest{Query: []float32{1, 0, 0, 0}, K: 1})
	req = httptest.NewRequest(http.MethodPost, "/search/docs", bytes.NewReader(sBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err = app.Test(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("initial search failed: status=%v err=%v", resp.StatusCode, err)
	}

	// Insert v2 AFTER first search — must be immediately searchable via LSH!
	body2, _ := json.Marshal(models.Vector{ID: "v2", Values: []float32{0, 1, 0, 0}})
	req = httptest.NewRequest(http.MethodPost, "/insert/docs", bytes.NewReader(body2))
	req.Header.Set("Content-Type", "application/json")
	resp, err = app.Test(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("insert v2 failed: status=%v err=%v", resp.StatusCode, err)
	}

	sBody2, _ := json.Marshal(SearchRequest{Query: []float32{0, 1, 0, 0}, K: 1})
	req = httptest.NewRequest(http.MethodPost, "/search/docs", bytes.NewReader(sBody2))
	req.Header.Set("Content-Type", "application/json")
	resp, err = app.Test(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("search v2 failed: status=%v err=%v", resp.StatusCode, err)
	}
	var results []struct {
		ID string `json:"ID"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		t.Fatalf("decode search results: %v", err)
	}
	if len(results) != 1 || results[0].ID != "v2" {
		t.Fatalf("expected v2 to be found after post-index insert, got %+v", results)
	}

	// Delete v2 and check lowercase "status" key.
	req = httptest.NewRequest(http.MethodDelete, "/delete/docs/v2", nil)
	resp, err = app.Test(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("delete v2 failed: status=%v err=%v", resp.StatusCode, err)
	}
	var delResp map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&delResp); err != nil {
		t.Fatalf("decode delete response: %v", err)
	}
	if delResp["status"] != "vector deleted" {
		t.Fatalf("expected lowercase status='vector deleted', got %+v", delResp)
	}
}

func TestAPIValidationAndPathTraversal(t *testing.T) {
	setupTestAPI(t)
	app := SetupRoutes()

	req := httptest.NewRequest(http.MethodGet, "/vectors/..%2Fsecret", nil)
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != 400 {
		t.Fatalf("expected 400 for path traversal table name, got status=%v err=%v", resp.StatusCode, err)
	}

	sBody, _ := json.Marshal(SearchRequest{Query: []float32{1, 0}, K: 0})
	req = httptest.NewRequest(http.MethodPost, "/search/docs", bytes.NewReader(sBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err = app.Test(req)
	if err != nil || resp.StatusCode != 400 {
		t.Fatalf("expected 400 for k=0, got status=%v err=%v", resp.StatusCode, err)
	}
}

func TestAPIConcurrentRequests(t *testing.T) {
	setupTestAPI(t)
	app := SetupRoutes()

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				id := fmt.Sprintf("g%d_i%d", gid, i)
				body, _ := json.Marshal(models.Vector{ID: id, Values: []float32{1, float32(gid), float32(i)}})
				req := httptest.NewRequest(http.MethodPost, "/insert/conc", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				_, _ = app.Test(req)

				sBody, _ := json.Marshal(SearchRequest{Query: []float32{1, 1, 1}, K: 3})
				sReq := httptest.NewRequest(http.MethodPost, "/search/conc", bytes.NewReader(sBody))
				sReq.Header.Set("Content-Type", "application/json")
				_, _ = app.Test(sReq)
			}
		}(g)
	}
	wg.Wait()
}
