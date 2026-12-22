// Package api serves VecDB over HTTP.
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/server/config"
	"github.com/Himneesh-Kalra/go-vector-db/server/db"
	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
	"github.com/gofiber/fiber/v2"
)

const (
	defaultMaxBodyMB = 64
	// connTimeout is how long a client may take to send a request, or stay idle.
	connTimeout = 2 * time.Minute
)

type SearchRequest struct {
	Query         []float32         `json:"query"`
	K             int               `json:"k"`
	Filter        map[string]string `json:"filter,omitempty"`
	IncludeValues bool              `json:"include_values,omitempty"`
}

type batchRequest struct {
	Vectors []models.Vector `json:"vectors"`
}

type deleteRequest struct {
	IDs    []string          `json:"ids"`
	Filter map[string]string `json:"filter"`
}

// SetupRoutes returns the HTTP server. Every error it replies with, also those of
// the framework, is an object with the single key "error".
func SetupRoutes() *fiber.App {
	maxBodyMB := config.AppConfig.MaxBodyMB
	if maxBodyMB <= 0 {
		maxBodyMB = defaultMaxBodyMB
	}
	app := fiber.New(fiber.Config{
		Immutable:    true, // table names from the URL are kept as map keys after the request ends
		BodyLimit:    maxBodyMB << 20,
		ReadTimeout:  connTimeout,
		ErrorHandler: replyError,
	})

	app.Post("/insert/:table", insert)
	app.Post("/insert/:table/batch", insertBatch)
	app.Post("/search/:table", search)
	app.Post("/delete/:table", deleteMany)
	app.Delete("/delete/:table/:id", deleteOne)
	app.Get("/vectors/:table", allVectors)
	app.Get("/tables", listTables)
	app.Delete("/tables/:table", dropTable)
	return app
}

func replyError(c *fiber.Ctx, err error) error {
	status, message := fiber.StatusInternalServerError, "internal error, see the server log"
	var httpErr *fiber.Error
	switch {
	case errors.As(err, &httpErr):
		status, message = httpErr.Code, httpErr.Message
	case db.IsInputError(err):
		status, message = fiber.StatusBadRequest, err.Error()
	case errors.Is(err, storage.ErrTableNotFound):
		status, message = fiber.StatusNotFound, err.Error()
	case errors.Is(err, storage.ErrTableNameConflict):
		status, message = fiber.StatusConflict, err.Error()
	case errors.Is(err, storage.ErrTableDamaged):
		message = "table is damaged and unavailable, see the server log"
	}
	if status >= 500 {
		log.Printf("%s %s: %v", c.Method(), c.Path(), err)
	}
	return c.Status(status).JSON(fiber.Map{"error": message})
}

// readJSON decodes the request's body into dst. Unknown fields are an error, since a
// misspelt "filter" would otherwise search everything.
func readJSON(c *fiber.Ctx, dst any) error {
	// Web pages can send other types to any server, but this one only with its consent.
	if kind, _, _ := mime.ParseMediaType(c.Get(fiber.HeaderContentType)); kind != fiber.MIMEApplicationJSON {
		return fiber.NewError(fiber.StatusUnsupportedMediaType, "Content-Type must be application/json")
	}
	if c.Get(fiber.HeaderContentEncoding) != "" {
		return fiber.NewError(fiber.StatusUnsupportedMediaType, "compressed requests are not supported")
	}
	dec := json.NewDecoder(bytes.NewReader(c.Request().Body()))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		if _, extra := dec.Token(); extra != io.EOF {
			err = errors.New("unexpected data after the JSON object")
		}
	}
	if err == nil {
		return nil
	}
	message := err.Error()
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &typeErr):
		message = fmt.Sprintf("%s must be of type %s, got %s", typeErr.Field, typeErr.Type, typeErr.Value)
	case err == io.EOF:
		message = "the body is empty"
	}
	return fiber.NewError(fiber.StatusBadRequest, "invalid input: "+message)
}

func insert(c *fiber.Ctx) error {
	var vec models.Vector
	if err := readJSON(c, &vec); err != nil {
		return err
	}
	if err := db.InsertVector(c.Params("table"), vec); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"status": "vector inserted", "id": vec.ID})
}

func insertBatch(c *fiber.Ctx) error {
	var req batchRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	if req.Vectors == nil {
		return fiber.NewError(fiber.StatusBadRequest, "vectors is required")
	}
	if err := db.InsertVectors(c.Params("table"), req.Vectors); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"inserted": len(req.Vectors)})
}

func search(c *fiber.Ctx) error {
	var req SearchRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	results, err := db.Search(c.Params("table"), db.Query{
		Values: req.Query, K: req.K, Filter: req.Filter, IncludeValues: req.IncludeValues,
	})
	if err != nil {
		return err
	}
	return c.JSON(results)
}

func deleteMany(c *fiber.Ctx) error {
	var req deleteRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	if (req.IDs == nil) == (req.Filter == nil) {
		return fiber.NewError(fiber.StatusBadRequest, "give exactly one of ids and filter")
	}
	var deleted int
	var err error
	if req.IDs != nil {
		deleted, err = db.DeleteIDs(c.Params("table"), req.IDs)
	} else {
		deleted, err = db.DeleteWhere(c.Params("table"), req.Filter)
	}
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"deleted": deleted})
}

func deleteOne(c *fiber.Ctx) error {
	id := c.Params("id")
	existed, err := db.DeleteVector(c.Params("table"), id)
	if err != nil {
		return err
	}
	if !existed {
		return fiber.NewError(fiber.StatusNotFound, "vector not found")
	}
	return c.JSON(fiber.Map{"status": "vector deleted", "id": id})
}

func allVectors(c *fiber.Ctx) error {
	vectors, err := storage.CopyTable(c.Params("table"))
	if err != nil {
		return err
	}
	return c.JSON(vectors)
}

func listTables(c *fiber.Ctx) error {
	return c.JSON(storage.Tables())
}

func dropTable(c *fiber.Ctx) error {
	table := c.Params("table")
	if err := db.DropTable(table); err != nil {
		return err
	}
	log.Printf("Table %s was dropped", table)
	return c.JSON(fiber.Map{"dropped": table})
}
