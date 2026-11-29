package main

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"time"

	"github.com/soumyadeepSaha/aegisVM/internal/adapters/postgres"
)

func envOrDefault(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return value
}

func main() {
	password := os.Getenv("POSTGRES_PASSWORD")
	if password == "" {
		log.Fatal("POSTGRES_PASSWORD is not set")
	}

	user := envOrDefault("POSTGRES_USER", "aegisvm")
	database := envOrDefault("POSTGRES_DB", "aegisvm")
	host := envOrDefault("POSTGRES_HOST", "127.0.0.1")
	port := envOrDefault("POSTGRES_PORT", "5433")

	connectionURL := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, password),
		Host:   host + ":" + port,
		Path:   "/" + database,
	}

	query := url.Values{}
	query.Set("sslmode", "disable")
	connectionURL.RawQuery = query.Encode()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	pool, err := postgres.NewPool(ctx, connectionURL.String())
	if err != nil {
		log.Fatalf("database connection failed: %v", err)
	}
	defer pool.Close()

	var databaseName string

	err = pool.QueryRow(
		ctx,
		"SELECT current_database()",
	).Scan(&databaseName)
	if err != nil {
		log.Fatalf("database query failed: %v", err)
	}

	fmt.Printf("Successfully connected to database: %s\n", databaseName)
}
