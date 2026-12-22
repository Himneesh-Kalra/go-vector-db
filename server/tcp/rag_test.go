package tcp

import (
	"io"
	"net"
	"strings"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/db"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

func reply(t *testing.T, fn func(net.Conn)) string {
	t.Helper()
	server, client := net.Pipe()
	defer client.Close()
	go func() {
		defer server.Close()
		fn(server)
	}()
	out, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestGetKShowsMetadataAndErrors(t *testing.T) {
	storage.DataDir = t.TempDir()
	storage.ResetForTest()
	db.UseExact()
	reply(t, func(c net.Conn) {
		InsertHandler(c, []string{"INSERT", `docs {"id":"a","values":[1,0],"meta":{"text":"x < y\nz"}}`})
	})
	for args, want := range map[string]string{
		"docs 5 [1,0]":    "TOPK Results from Table: docs\n[\n  {\n    \"id\": \"a\",\n    \"score\": 1,\n    \"meta\": {\n      \"text\": \"x < y\\nz\"\n    }\n  }\n]\n",
		"missing 5 [1,0]": "Error: table not found: \"missing\"\n",
		"docs 5 [1,0,0]":  "Error: vector dimension mismatch: query has size 3, table \"docs\" holds vectors of size 2\n",
		"docs 5000 [1,0]": "Error: invalid input: k must be between 1 and 1000\n",
		"docs 5 []":       "Error: invalid input: query is required\n",
	} {
		if got := reply(t, func(c net.Conn) { GetKHandler(c, []string{"GETK", args}) }); got != want {
			t.Errorf("GETK %s:\ngot  %q\nwant %q", args, got, want)
		}
	}
}

// The CLI reads one line for an error. More would be taken for the next reply.
func TestErrorsAreOneLine(t *testing.T) {
	got := reply(t, func(c net.Conn) { replyError(c, io.ErrClosedPipe, strings.NewReader("").UnreadByte()) })
	if strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, "\n") {
		t.Fatalf("got %q", got)
	}
}
