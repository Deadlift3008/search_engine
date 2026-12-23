package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"search_engine/crawler/internal/config"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (err error) {
	if err = config.LoadEnv(".env"); err != nil {
		return err
	}
	dsn, ok := config.LookupString("DATABASE_URL")
	if !ok {
		return errors.New("DATABASE_URL is required")
	}

	command := "up"
	args := os.Args[1:]
	if len(args) > 0 {
		command = args[0]
		args = args[1:]
	}
	log.SetPrefix("migrate: ")
	log.Printf("command=%s", command)

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := db.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	if err = goose.SetDialect("postgres"); err != nil {
		return err
	}
	if err = goose.RunContext(context.Background(), command, db, "migrations", args...); err != nil {
		return err
	}
	log.Printf("done")
	return nil
}
