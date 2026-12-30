package repository

import (
	"errors"
	"testing"

	"libredesk-chat-api/internal/services/api/types"
	"libredesk-chat-api/internal/testutil/pgtest"

	"github.com/google/uuid"
)

func TestUserRepository(t *testing.T) {
	repo := NewUserRepository(pgtest.NewMigratedPool(t))
	ctx := t.Context()

	ada, err := repo.CreateUser(ctx, types.CreateUserParams{Name: "Ada", Email: "ada@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if ada.ID < 1 || ada.Name != "Ada" || ada.Email != "ada@example.com" {
		t.Errorf("created = %+v", ada)
	}
	if id, err := uuid.Parse(ada.LibredeskExternalID); err != nil || id == uuid.Nil {
		t.Errorf("LibredeskExternalID = %q", ada.LibredeskExternalID)
	}

	if _, err := repo.CreateUser(ctx, types.CreateUserParams{Name: "Other", Email: "ada@example.com"}); !errors.Is(err, ErrEmailAlreadyExists) {
		t.Errorf("duplicate email error = %v", err)
	}
	bob, err := repo.CreateUser(ctx, types.CreateUserParams{Name: "Bob", Email: "bob@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if bob.LibredeskExternalID == ada.LibredeskExternalID {
		t.Error("two users share a Libredesk ID")
	}

	if got, err := repo.GetUserByID(ctx, ada.ID); err != nil || got != ada {
		t.Errorf("GetUserByID = %+v, %v", got, err)
	}
	if got, err := repo.GetUserByEmail(ctx, "bob@example.com"); err != nil || got != bob {
		t.Errorf("GetUserByEmail = %+v, %v", got, err)
	}
	if _, err := repo.GetUserByID(ctx, 999); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("missing ID error = %v", err)
	}
	if _, err := repo.GetUserByEmail(ctx, "nobody@example.com"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("missing email error = %v", err)
	}
}
