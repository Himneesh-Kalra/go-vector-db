package tcp

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/Himneesh-Kalra/go-vector-db/server/db"
	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

// CLI GETALL Vectors
func GetAllHandler(conn net.Conn, args []string) {
	if len(args) != 2 {
		fmt.Fprintln(conn, "Usage: GETALL <tablename>")
		return
	}
	tableName := strings.TrimSpace(args[1])
	if err := storage.ValidateTableName(tableName); err != nil {
		fmt.Fprintf(conn, "Error: %v\n", err)
		return
	}
	data, ok := storage.GetTable(tableName)
	if !ok {
		fmt.Fprintln(conn, "Table does not exist")
		return
	}

	jsonData, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		fmt.Fprintln(conn, "Failed to serialize data")
		return
	}

	fmt.Fprintf(conn, "Data from %s:\n%s\n", tableName, string(jsonData))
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
		fmt.Fprintf(conn, "Error: %v\n", err)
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
	if vector.ID == "" || len(vector.Values) == 0 {
		fmt.Fprintln(conn, "Error: vector id and values are required")
		return
	}

	if err := db.InsertVector(tableName, vector); err != nil {
		fmt.Fprintf(conn, "Error inserting vector: %v\n", err)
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
		fmt.Fprintf(conn, "Error: %v\n", err)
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

	results := db.SearchTopK(query, k, tableName)
	jsonData, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		fmt.Fprintln(conn, "Failed to serialize data")
		return
	}
	fmt.Fprintf(conn, "TOPK Results from Table: %s\n%s\n", tableName, string(jsonData))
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
		fmt.Fprintf(conn, "Error: %v\n", err)
		return
	}
	vectorID := strings.TrimSpace(rawCommand[spaceIndex+1:])

	deleted, err := db.DeleteVector(tableName, vectorID)
	if err != nil {
		fmt.Fprintf(conn, "Error deleting vector: %v\n", err)
		return
	}
	if !deleted {
		fmt.Fprintln(conn, "Could not delete vector")
		return
	}
	fmt.Fprintf(conn, "Vector: %s deleted from table: %s successfully\n", vectorID, tableName)
}
