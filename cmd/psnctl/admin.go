package main

import (
	"context"
	"errors"
	"io"
	"net/mail"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/auth"
	"github.com/PSN-Reborn/PSNserver/internal/database"
)

var adminOnlineID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{2,15}$`)

func createAdmin(email, onlineID string, input io.Reader) error {
	email = strings.ToLower(strings.TrimSpace(email))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 || !adminOnlineID.MatchString(onlineID) {
		return errors.New("invalid administrator email or online ID")
	}
	raw, err := io.ReadAll(io.LimitReader(input, 131))
	password := strings.TrimRight(string(raw), "\r\n")
	if err != nil || len(raw) > 130 || len(password) < 20 || len(password) > 128 || strings.ContainsAny(password, "\r\n\x00") {
		return errors.New("supply a 20–128 byte password on stdin")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return errors.New("could not hash administrator password")
	}
	id, err := auth.NewID()
	if err != nil {
		return errors.New("could not generate administrator ID")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := database.Open(ctx, os.Getenv("PSN_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(ctx, `WITH account AS (
		INSERT INTO users (id,online_id,online_id_normalized,email,email_normalized,password_hash,display_name,administrator)
		VALUES ($1,$2,lower($2),$3,$3,$4,$2,true) RETURNING id
	) INSERT INTO profiles (user_id) SELECT id FROM account`, id, onlineID, email, hash)
	if database.IsUniqueViolation(err) {
		return errors.New("administrator email or online ID is already in use")
	}
	if err != nil {
		return errors.New("could not create administrator account")
	}
	return nil
}
