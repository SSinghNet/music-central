package main

import (
	"context"
	"log"
	"os"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/seed"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	pool, err := database.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		return err
	}
	data, err := seed.Load(ctx, pool, os.Getenv("SEED_PASSWORD"))
	if err != nil {
		return err
	}
	log.Printf("added %d releases, %d users and %d lists", len(data.Releases), len(data.Users), len(data.Lists))
	return nil
}
