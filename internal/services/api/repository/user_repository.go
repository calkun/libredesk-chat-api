package repository

import (
	"context"
	"errors"

	postgressqlc "libredesk-chat-api/db/generated"
	"libredesk-chat-api/internal/services/api/types"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const uniqueViolation = "23505"

var (
	ErrUserNotFound       = errors.New("user not found")
	ErrEmailAlreadyExists = errors.New("email already exists")
)

type UserRepository struct {
	queries *postgressqlc.Queries
}

func NewUserRepository(pool *pgxpool.Pool) *UserRepository {
	return &UserRepository{queries: postgressqlc.New(pool)}
}

func (r *UserRepository) CreateUser(ctx context.Context, params types.CreateUserParams) (types.User, error) {
	row, err := r.queries.CreateUser(ctx, postgressqlc.CreateUserParams{Name: params.Name, Email: params.Email})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == "users_email_key" {
		return types.User{}, ErrEmailAlreadyExists
	}
	return userResult(row, err)
}

func (r *UserRepository) GetUserByID(ctx context.Context, id int64) (types.User, error) {
	return userResult(r.queries.GetUserByID(ctx, id))
}

func (r *UserRepository) GetUserByEmail(ctx context.Context, email string) (types.User, error) {
	return userResult(r.queries.GetUserByEmail(ctx, email))
}

func userResult(row postgressqlc.User, err error) (types.User, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return types.User{}, ErrUserNotFound
	}
	if err != nil {
		return types.User{}, err
	}
	return types.User{
		ID:                  row.ID,
		Name:                row.Name,
		Email:               row.Email,
		LibredeskExternalID: row.LibredeskExternalID.String(),
	}, nil
}
