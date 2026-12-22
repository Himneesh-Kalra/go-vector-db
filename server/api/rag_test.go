package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/config"
	"github.com/Himneesh-Kalra/go-vector-db/server/db"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
	"github.com/gofiber/fiber/v2"
)

func call(t *testing.T, app *fiber.App, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reply, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(reply)
}

func expect(t *testing.T, app *fiber.App, method, path, body, want string) {
	t.Helper()
	if status, got := call(t, app, method, path, body); status != 200 || got != want {
		t.Fatalf("%s %s %s:\ngot  %d %s\nwant 200 %s", method, path, body, status, got, want)
	}
}

func TestRAGFlow(t *testing.T) {
	setupTestAPI(t)
	db.UseExact()
	app := SetupRoutes()
	expect(t, app, "GET", "/tables", "", `[]`)
	expect(t, app, "POST", "/insert/docs/batch", `{"vectors":[
		{"id":"a#1","values":[1,0],"meta":{"source":"a","text":"first <b>"}},
		{"id":"a#2","values":[0,1],"meta":{"source":"a","text":"second"}},
		{"id":"b/1 x","values":[1,0.1],"meta":{"source":"b","text":"third"}}]}`, `{"inserted":3}`)
	expect(t, app, "GET", "/tables", "", `[{"name":"docs","vectors":3,"dimension":2}]`)

	var got []map[string]any
	_, reply := call(t, app, "POST", "/search/docs", `{"query":[1,0],"k":5}`)
	if err := json.Unmarshal([]byte(reply), &got); err != nil {
		t.Fatal(err)
	}
	first := map[string]any{"id": "a#1", "score": 1.0, "meta": map[string]any{"source": "a", "text": "first <b>"}}
	if len(got) != 3 || !reflect.DeepEqual(got[0], first) {
		t.Fatalf("got %s", reply)
	}
	expect(t, app, "POST", "/search/docs", `{"query":[1,0],"k":5,"filter":{"source":"b","text":"third"},"include_values":true}`,
		`[{"id":"b/1 x","score":0.9950372,"values":[1,0.1],"meta":{"source":"b","text":"third"}}]`)
	expect(t, app, "POST", "/search/docs", `{"query":[1,0],"k":5,"filter":{"source":"nope"}}`, `[]`)

	expect(t, app, "POST", "/delete/docs", `{"ids":["b/1 x","unknown"]}`, `{"deleted":1}`)
	expect(t, app, "POST", "/delete/docs", `{"filter":{"source":"a"}}`, `{"deleted":2}`)
	expect(t, app, "POST", "/search/docs", `{"query":[1,2,3],"k":5}`, `[]`) // an empty table takes any size
	expect(t, app, "GET", "/tables", "", `[{"name":"docs","vectors":0,"dimension":0}]`)
	expect(t, app, "DELETE", "/tables/docs", "", `{"dropped":"docs"}`)
	expect(t, app, "GET", "/tables", "", `[]`)
}

func TestErrors(t *testing.T) {
	setupTestAPI(t)
	app := SetupRoutes()
	expect(t, app, "POST", "/insert/docs", `{"id":"a","values":[1,2],"meta":{"source":"x"}}`, `{"id":"a","status":"vector inserted"}`)

	for _, c := range []struct {
		method, path, body string
		status             int
		contains           string
	}{
		{"POST", "/search/missing", `{"query":[1],"k":1}`, 404, "missing"},
		{"POST", "/delete/missing", `{"ids":["a"]}`, 404, "missing"},
		{"DELETE", "/tables/missing", ``, 404, "missing"},
		{"GET", "/nowhere", ``, 404, "/nowhere"},
		{"DELETE", "/delete/docs/zzz", ``, 404, "not found"},
		{"POST", "/search/docs", `{"query":[1,2,3],"k":1}`, 400, "size 3, table \"docs\" holds vectors of size 2"},
		{"POST", "/search/docs", `{"query":[1,2],"k":0}`, 400, "k must be"},
		{"POST", "/search/docs", `{"query":[1,2],"k":1001}`, 400, "1000"},
		{"POST", "/search/docs", `{"k":1}`, 400, "query is required"},
		{"POST", "/search/docs", `{"query":[1,2],"k":1,"filters":{"source":"y"}}`, 400, "filters"},
		{"POST", "/search/docs", `{"query":[1,2],"k":1,"filter":{"page":3}}`, 400, "string"},
		{"POST", "/search/docs", `{"query":[1,2],"k":1} extra`, 400, "invalid"},
		{"POST", "/search/docs", ``, 400, "invalid"},
		{"POST", "/insert/docs", `{"id":"n","values":[1,2],"meta":{"page":3}}`, 400, "meta"},
		{"POST", "/insert/docs", `{"id":"n","values":[1,1e99]}`, 400, "values"},
		{"POST", "/insert/docs/batch", `{}`, 400, "vectors is required"},
		{"POST", "/insert/docs/batch", `{"vectors":[{"id":"n","values":[1,2]},{"id":"m","values":[1]}]}`, 400, `\"m\" has size 1`},
		{"POST", "/insert/docs/batch", `{"vectors":[{"id":"n","values":[1,2]},{"id":"n","values":[1,2]}]}`, 400, `\"n\" appears twice`},
		{"POST", "/delete/docs", `{}`, 400, "exactly one"},
		{"POST", "/delete/docs", `{"ids":["a"],"filter":{"source":"x"}}`, 400, "exactly one"},
		{"POST", "/delete/docs", `{"filter":{}}`, 400, "empty"},
		{"POST", "/insert/Docs", `{"id":"a","values":[1,2]}`, 409, "case"},
		{"POST", "/insert/.x/batch", `{"vectors":[]}`, 400, "table name"},
	} {
		status, reply := call(t, app, c.method, c.path, c.body)
		var parsed map[string]string
		if err := json.Unmarshal([]byte(reply), &parsed); err != nil || len(parsed) != 1 || parsed["error"] == "" {
			t.Errorf("%s %s %s: reply is not an error object: %s", c.method, c.path, c.body, reply)
		}
		if status != c.status || !strings.Contains(strings.ReplaceAll(reply, `\"`, `"`), strings.ReplaceAll(c.contains, `\"`, `"`)) {
			t.Errorf("%s %s %s: got %d %s, want %d with %q", c.method, c.path, c.body, status, reply, c.status, c.contains)
		}
	}
	// None of those requests may have changed anything.
	expect(t, app, "GET", "/vectors/docs", "", `{"a":{"id":"a","values":[1,2],"meta":{"source":"x"}}}`)
}

func TestInternalErrorsHideDetails(t *testing.T) {
	setupTestAPI(t)
	file := filepath.Join(storage.DataDir, "private-place")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	storage.DataDir = file // a folder cannot be made inside a file
	status, reply := call(t, SetupRoutes(), "POST", "/insert/docs", `{"id":"a","values":[1]}`)
	if status != 500 || strings.Contains(reply, "private-place") || !strings.Contains(reply, "server log") {
		t.Fatalf("got %d %s", status, reply)
	}
}

func TestDamagedTableIsNotReportedAsMissing(t *testing.T) {
	setupTestAPI(t)
	if err := os.WriteFile(filepath.Join(storage.DataDir, "docs.json"), []byte(`{"cut`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := storage.LoadAll(); err != nil {
		t.Fatal(err)
	}
	app := SetupRoutes()
	for _, c := range [][3]string{
		{"POST", "/search/docs", `{"query":[1],"k":1}`}, {"DELETE", "/tables/docs", ""}, {"GET", "/vectors/docs", ""},
	} {
		if status, reply := call(t, app, c[0], c[1], c[2]); status != 500 || !strings.Contains(reply, "damaged") {
			t.Errorf("%s %s: got %d %s", c[0], c[1], status, reply)
		}
	}
}

// Browsers send other content types across sites without asking the server first.
func TestOnlyPlainJSONBodiesAreAccepted(t *testing.T) {
	setupTestAPI(t)
	app := SetupRoutes()
	for header, value := range map[string]string{"Content-Type": "text/plain", "Content-Encoding": "gzip"} {
		req := httptest.NewRequest(http.MethodPost, "/insert/docs", strings.NewReader(`{"id":"a","values":[1]}`))
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		req.Header.Set(header, value)
		resp, err := app.Test(req)
		if err != nil || resp.StatusCode != 415 {
			t.Errorf("%s %s: got %v, %v; want 415", header, value, resp, err)
		}
	}
	if len(storage.Tables()) != 0 {
		t.Fatal("a refused request was carried out")
	}
}

func TestBodyLimit(t *testing.T) {
	setupTestAPI(t)
	defer func() { config.AppConfig.MaxBodyMB = 0 }()
	big := fmt.Sprintf(`{"id":"a","values":[1],"meta":{"text":%q}}`, strings.Repeat("x", 5<<20))
	if status, reply := call(t, SetupRoutes(), "POST", "/insert/docs", big); status != 200 {
		t.Fatalf("5 MB with the default limit: %d %s", status, reply)
	}
	config.AppConfig.MaxBodyMB = 1
	req := httptest.NewRequest("POST", "/insert/docs", strings.NewReader(big))
	req.Header.Set("Content-Type", "application/json")
	resp, err := SetupRoutes().Test(req, -1)
	if err == nil && resp.StatusCode != 413 || err != nil && !strings.Contains(err.Error(), "exceeds the given limit") {
		t.Fatalf("5 MB with a limit of 1 MB: %v, %v", resp, err)
	}
}
