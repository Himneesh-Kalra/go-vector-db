package api

import (
	"errors"

	"github.com/Himneesh-Kalra/go-vector-db/server/db"
	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
	"github.com/gofiber/fiber/v2"
)

type SearchRequest struct {
	Query []float32
	K     int
}

func SetupRoutes() *fiber.App {
	// Immutable: table names from the URL are kept as map keys after the request ends.
	app := fiber.New(fiber.Config{Immutable: true})

	// INSERT a vector
	app.Post("/insert/:table", func(c *fiber.Ctx) error {
		var vec models.Vector
		table := c.Params("table")
		if err := storage.ValidateTableName(table); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": err.Error()})
		}
		if err := c.BodyParser(&vec); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "invalid input"})
		}
		if vec.ID == "" {
			return c.Status(400).JSON(fiber.Map{"error": "vector id is required"})
		}
		if len(vec.Values) == 0 {
			return c.Status(400).JSON(fiber.Map{"error": "vector values are required"})
		}
		if err := db.InsertVector(table, vec); err != nil {
			if errors.Is(err, storage.ErrInvalidTableName) || errors.Is(err, storage.ErrDimensionMismatch) {
				return c.Status(400).JSON(fiber.Map{"error": err.Error()})
			}
			if errors.Is(err, storage.ErrTableNameConflict) {
				return c.Status(409).JSON(fiber.Map{"error": err.Error()})
			}
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(fiber.Map{"status": "vector inserted", "id": vec.ID})
	})

	// DELETE a vector
	app.Delete("/delete/:table/:id", func(c *fiber.Ctx) error {
		id := c.Params("id")
		table := c.Params("table")
		if err := storage.ValidateTableName(table); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": err.Error()})
		}
		success, err := db.DeleteVector(table, id)
		if err != nil {
			if errors.Is(err, storage.ErrInvalidTableName) {
				return c.Status(400).JSON(fiber.Map{"error": err.Error()})
			}
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}
		if !success {
			return c.Status(404).JSON(fiber.Map{"error": "Vector not found"})
		}
		return c.JSON(fiber.Map{"status": "vector deleted", "id": id})
	})

	// GETALL Vectors
	app.Get("/vectors/:table", func(c *fiber.Ctx) error {
		table := c.Params("table")
		if err := storage.ValidateTableName(table); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": err.Error()})
		}
		data, ok := storage.GetTable(table)
		if !ok {
			return c.Status(404).JSON(fiber.Map{"error": "table not found"})
		}
		return c.JSON(data)
	})

	// TOPK Search
	app.Post("/search/:table", func(c *fiber.Ctx) error {
		var req SearchRequest
		table := c.Params("table")
		if err := storage.ValidateTableName(table); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": err.Error()})
		}
		if err := c.BodyParser(&req); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "invalid input"})
		}
		if req.K <= 0 {
			return c.Status(400).JSON(fiber.Map{"error": "k must be greater than 0"})
		}
		results := db.SearchTopK(req.Query, req.K, table)
		return c.JSON(results)
	})

	return app
}
