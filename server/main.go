package main

import (
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/server/api"
	"github.com/Himneesh-Kalra/go-vector-db/server/config"
	"github.com/Himneesh-Kalra/go-vector-db/server/db"
	"github.com/Himneesh-Kalra/go-vector-db/server/tcp"

	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

// stopTimeout is how long open requests may take to finish once told to stop.
const stopTimeout = 10 * time.Second

func main() {
	//load via viper
	if err := config.LoadConfig(); err != nil {
		log.Fatalf("Config error: %v", err)
	}
	fmt.Println("****** Config Loaded ******")
	//init storage
	storage.DataDir = config.AppConfig.DataDir
	fmt.Printf("****** Storage directory Configured :%v ******\n", storage.DataDir)

	if err := storage.LoadAll(); err != nil {
		log.Fatal("Failed to load data from storage: ", err)
	}
	fmt.Println("****** Data Successfully loaded from disk ******")

	//Algo selection

	switch config.AppConfig.SearchAlgorithm {
	case "exact", "brute":
		db.UseExact()
		fmt.Println("******* Using Exact Search ********")

	case "hnsw":
		db.UseHNSW()
		fmt.Println("******* Using HNSW Search ********")

	case "lsh":
		db.UseLSH(0)
		fmt.Println("******* Using LSH Search ********")
	default:
		log.Fatalf("Unknown algorithm: %s", config.AppConfig.SearchAlgorithm)
	}
	go tcp.StartTCPServer(config.AppConfig.TCPAddr)

	app := api.SetupRoutes()
	addr := net.JoinHostPort(config.AppConfig.HTTPHost, strconv.Itoa(config.AppConfig.ServerPort))
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
		log.Printf("Received %v, finishing open requests", <-signals)
		if err := app.ShutdownWithTimeout(stopTimeout); err != nil {
			log.Printf("Some requests were cut off: %v", err)
		}
	}()

	log.Printf("****** Listening on %s ******", addr)
	if err := app.Listen(addr); err != nil {
		log.Fatal(err)
	}
	<-stopped
	log.Println("Stopped")
}
