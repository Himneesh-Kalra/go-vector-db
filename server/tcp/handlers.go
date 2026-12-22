package tcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/Himneesh-Kalra/go-vector-db/server/db"
	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

// replyError sends errs as one line, which is what the CLI expects of an error.
func replyError(conn net.Conn, errs ...error) {
	text := strings.ReplaceAll(errors.Join(errs...).Error(), "\n", "; ")
	fmt.Fprintf(conn, "Error: %s\n", text)
}

// indented returns v as JSON on several lines, with <, > and & left readable.
func indented(v any) (string, error) {
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return strings.TrimSuffix(out.String(), "\n"), err
}

// CLI GETALL Vectors
func GetAllHandler(conn net.Conn, args []string) {
	if len(args) != 2 {
		fmt.Fprintln(conn, "Usage: GETALL <tablename>")
		return
	}
	tableName := strings.TrimSpace(args[1])
	if err := storage.ValidateTableName(tableName); err != nil {
		replyError(conn, err)
		return
	}
	data, err := storage.CopyTable(tableName)
	if err != nil {
		replyError(conn, err)
		return
	}

	jsonData, err := indented(data)
	if err != nil {
		fmt.Fprintln(conn, "Failed to serialize data")
		return
	}

	fmt.Fprintf(conn, "Data from %s:\n%s\n", tableName, jsonData)
}

// CLI Insert Vector
func InsertHandler(conn net.Conn, args []string) {
	if len(args) < 2 {
		fmt.Fprintln(conn, "Usage: INSERT <tablename> <jsonpayload>")
		return
	}

	rawCommand := args[1]
	spaceIndex := strings.Index(rawCommand, " ")
	if spaceIndex == -1 {
		fmt.Fprintln(conn, "Invalid Format. Json payload is missing...")
		return
	}
	tableName := rawCommand[:spaceIndex]
	if err := storage.ValidateTableName(tableName); err != nil {
		replyError(conn, err)
		return
	}
	payload := strings.TrimSpace(rawCommand[spaceIndex+1:])

	if strings.HasPrefix(payload, "'") && strings.HasSuffix(payload, "'") && len(payload) >= 2 {
		payload = payload[1 : len(payload)-1]
	}

	var vector models.Vector
	if err := json.Unmarshal([]byte(payload), &vector); err != nil {
		fmt.Fprintln(conn, "Invalid JSON format")
		return
	}
	if err := db.InsertVector(tableName, vector); err != nil {
		replyError(conn, err)
		return
	}
	fmt.Fprintf(conn, "Vector inserted into table %s\n", tableName)
}

// CLI GETK vectors
func GetKHandler(conn net.Conn, args []string) {
	if len(args) < 2 {
		fmt.Fprintln(conn, "Usage: GETK <tablename> <k> <jsonpayload>")
		return
	}

	rawCommand := args[1]
	firstSpaceIndex := strings.Index(rawCommand, " ")
	if firstSpaceIndex == -1 {
		fmt.Fprintln(conn, "Invalid format, json payload is missing...")
		return
	}
	tableName := rawCommand[:firstSpaceIndex]
	if err := storage.ValidateTableName(tableName); err != nil {
		replyError(conn, err)
		return
	}

	afterTableName := rawCommand[firstSpaceIndex+1:]
	secondSpaceIndex := strings.Index(afterTableName, " ")
	if secondSpaceIndex == -1 {
		fmt.Fprintln(conn, "Invalid format, query vector is missing")
		return
	}

	rawK := afterTableName[:secondSpaceIndex]
	k, err := strconv.Atoi(rawK)
	if err != nil || k <= 0 {
		fmt.Fprintln(conn, "Error: k must be a positive integer")
		return
	}

	payload := strings.TrimSpace(afterTableName[secondSpaceIndex+1:])
	if strings.HasPrefix(payload, "'") && strings.HasSuffix(payload, "'") && len(payload) >= 2 {
		payload = payload[1 : len(payload)-1]
	}

	var query []float32
	if err := json.Unmarshal([]byte(payload), &query); err != nil {
		fmt.Fprintln(conn, "Invalid JSON format")
		return
	}

	results, err := db.Search(tableName, db.Query{Values: query, K: k})
	if err != nil {
		replyError(conn, err)
		return
	}
	jsonData, err := indented(results)
	if err != nil {
		fmt.Fprintln(conn, "Failed to serialize data")
		return
	}
	fmt.Fprintf(conn, "TOPK Results from Table: %s\n%s\n", tableName, jsonData)
}

// CLI Delete Vector
func DeleteHandler(conn net.Conn, args []string) {
	if len(args) < 2 {
		fmt.Fprintln(conn, "Usage: DELETE <tablename> <id>")
		return
	}

	rawCommand := args[1]
	spaceIndex := strings.Index(rawCommand, " ")
	if spaceIndex == -1 {
		fmt.Fprintln(conn, "Invalid format, id is missing")
		return
	}

	tableName := rawCommand[:spaceIndex]
	if err := storage.ValidateTableName(tableName); err != nil {
		replyError(conn, err)
		return
	}
	vectorID := strings.TrimSpace(rawCommand[spaceIndex+1:])

	deleted, err := db.DeleteVector(tableName, vectorID)
	if err != nil {
		replyError(conn, err)
		return
	}
	if !deleted {
		fmt.Fprintln(conn, "Could not delete vector")
		return
	}
	fmt.Fprintf(conn, "Vector: %s deleted from table: %s successfully\n", vectorID, tableName)
}
