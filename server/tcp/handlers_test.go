package tcp

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/server/db"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

func runHandler(t *testing.T, fn func(net.Conn), expectNewline bool) string {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()

	go func() {
		defer serverConn.Close()
		fn(serverConn)
	}()

	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	reader := bufio.NewReader(clientConn)
	line, err := reader.ReadString('\n')
	if expectNewline && err != nil {
		t.Fatalf("expected newline-terminated response, got err: %v (partial: %q)", err, line)
	}
	return line
}

func TestDeleteHandlerMissingArgsDoesNotPanic(t *testing.T) {
	storage.DataDir = t.TempDir()
	storage.ResetForTest()
	db.UseExact()

	line := runHandler(t, func(c net.Conn) {
		DeleteHandler(c, []string{"DELETE"})
	}, true)
	if !strings.Contains(line, "Usage") {
		t.Fatalf("expected usage message, got %q", line)
	}
}

func TestInsertDeleteAndTrailingNewline(t *testing.T) {
	storage.DataDir = t.TempDir()
	storage.ResetForTest()
	db.UseLSH(0)

	insLine := runHandler(t, func(c net.Conn) {
		InsertHandler(c, []string{"INSERT", `docs '{"id":"v1","values":[1,0,0,0]}'`})
	}, true)
	if !strings.Contains(insLine, "Vector inserted") {
		t.Fatalf("unexpected insert response: %q", insLine)
	}

	// Previously DeleteHandler omitted trailing '\n', causing CLI to hang.
	delLine := runHandler(t, func(c net.Conn) {
		DeleteHandler(c, []string{"DELETE", "docs v1"})
	}, true)
	if !strings.Contains(delLine, "deleted from table: docs successfully") {
		t.Fatalf("unexpected delete response: %q", delLine)
	}
}

func TestGetKHandlerInvalidK(t *testing.T) {
	storage.DataDir = t.TempDir()
	storage.ResetForTest()

	line := runHandler(t, func(c net.Conn) {
		GetKHandler(c, []string{"GETK", "docs -1 [1,0]"})
	}, true)
	if !strings.Contains(line, "positive integer") {
		t.Fatalf("expected positive integer error, got %q", line)
	}
}
