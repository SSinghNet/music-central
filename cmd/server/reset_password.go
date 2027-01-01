package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log"
	"os"

	"github.com/SSinghNet/music-central/internal/account"
	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
)

func resetPassword(ctx context.Context, args []string, input io.Reader) error {
	if len(args) != 1 {
		return errors.New("usage: reset-password <username>, with the new password on standard input")
	}
	line := bufio.NewScanner(input)
	line.Scan()
	if err := line.Err(); err != nil {
		return err
	}
	db, err := database.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	user, err := account.ResetPassword(ctx, db, args[0], line.Text())
	if err != nil {
		return errors.New(api.ErrorText(err))
	}
	log.Printf("reset the password of %s, admin=%t disabled=%t", args[0], user.GetAdmin(), user.GetDisabled())
	return nil
}
