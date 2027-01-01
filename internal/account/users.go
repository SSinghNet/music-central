package account

import (
	"cmp"
	"context"
	"unicode/utf8"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

type NewUser struct {
	Username    string
	Password    string
	DisplayName string
	Bio         string
	Admin       bool
}

func CreateUser(ctx context.Context, q *db.Queries, user NewUser) (uuid.UUID, error) {
	username, err := checkUsername(user.Username)
	if err != nil {
		return uuid.Nil, err
	}
	if err := checkPassword("password", user.Password); err != nil {
		return uuid.Nil, err
	}
	displayName, err := api.Text("display_name", cmp.Or(user.DisplayName, username), 1, longestName)
	if err != nil {
		return uuid.Nil, err
	}
	hash, err := auth.HashPassword(ctx, user.Password)
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.Must(uuid.NewV7())
	err = q.InsertUser(ctx, db.InsertUserParams{
		ID: id, Username: username, DisplayName: displayName, Bio: user.Bio, PasswordHash: hash, Admin: user.Admin,
	})
	if api.IsUniqueViolation(err) {
		return uuid.Nil, status.Error(codes.AlreadyExists, "username is taken")
	}
	return id, err
}

func EnsureAdmin(ctx context.Context, pool *database.Pool, username, password string) (bool, error) {
	created := false
	err := database.InTransaction(ctx, pool, func(q *db.Queries) error {
		if err := q.LockUsers(ctx); err != nil {
			return err
		}
		exists, err := q.AdminExists(ctx)
		if err != nil || exists {
			return err
		}
		created = true
		_, err = CreateUser(ctx, q, NewUser{Username: username, Password: password, Admin: true})
		return err
	})
	return created && err == nil, err
}

type UserChange struct {
	Username    *string
	DisplayName *string
	Bio         *string
	Password    *string
	Disabled    *bool
}

func UpdateUser(ctx context.Context, pool *database.Pool, id uuid.UUID, change UserChange) error {
	var err error
	if change.Username != nil {
		if *change.Username, err = checkUsername(*change.Username); err != nil {
			return err
		}
	}
	if change.DisplayName != nil {
		if *change.DisplayName, err = api.Text("display_name", *change.DisplayName, 1, longestName); err != nil {
			return err
		}
	}
	if change.Bio != nil {
		if *change.Bio, err = api.Text("bio", *change.Bio, 0, longestBio); err != nil {
			return err
		}
	}
	var hash string
	if change.Password != nil {
		if err := checkPassword("password", *change.Password); err != nil {
			return err
		}
		if hash, err = auth.HashPassword(ctx, *change.Password); err != nil {
			return err
		}
	}
	err = database.InTransaction(ctx, pool, func(q *db.Queries) error {
		updated, err := q.UpdateUser(ctx, db.UpdateUserParams{ID: id, Username: change.Username, DisplayName: change.DisplayName, Bio: change.Bio, Disabled: change.Disabled})
		if err != nil {
			return err
		}
		if updated == 0 {
			return api.NotFound("user")
		}
		if change.Password != nil {
			return setPasswordHash(ctx, q, id, hash)
		}
		if change.Disabled != nil && *change.Disabled {
			return q.DeleteUserSessions(ctx, id)
		}
		return nil
	})
	if api.IsUniqueViolation(err) {
		return status.Error(codes.AlreadyExists, "username is taken")
	}
	return err
}

func ResetPassword(ctx context.Context, pool *database.Pool, rawUsername, password string) (*pb.User, error) {
	if !utf8.ValidString(password) {
		return nil, api.Invalid("password", "must be valid UTF-8")
	}
	username, err := checkUsername(rawUsername)
	if err != nil {
		return nil, err
	}
	q := db.New(pool)
	id, err := q.UserIDByUsername(ctx, username)
	if err != nil {
		return nil, api.OrNotFound(err, "user")
	}
	user, err := User(ctx, q, store.View{}, id)
	if err != nil {
		return nil, err
	}
	return user, UpdateUser(ctx, pool, id, UserChange{Password: &password})
}

func Users(ctx context.Context, q *db.Queries, view store.View, search string, page api.Page) ([]*pb.User, api.Listing[db.ListUsersRow], error) {
	patterns, err := store.SearchPatterns(ctx, q, search)
	if err != nil {
		return nil, api.Listing[db.ListUsersRow]{}, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListUsersRow, error) {
		return q.ListUsers(ctx, db.ListUsersParams{MostAttempts: mostLoginAttempts, Patterns: patterns, RowLimit: limit, RowOffset: offset})
	}, func(row db.ListUsersRow) int32 { return row.Total })
	if err != nil {
		return nil, found, err
	}
	var users []*pb.User
	for _, row := range found.Rows {
		users = append(users, userMessage(view, db.GetUserRow{
			ID: row.ID, Username: row.Username, DisplayName: row.DisplayName, Bio: row.Bio, PictureKey: row.PictureKey,
			Admin: row.Admin, Disabled: row.Disabled, CreatedAt: row.CreatedAt,
			ReviewCount: row.ReviewCount, ListCount: row.ListCount,
			LoginBlockedUntil: row.LoginBlockedUntil,
		}))
	}
	return users, found, nil
}

func User(ctx context.Context, q *db.Queries, view store.View, id uuid.UUID) (*pb.User, error) {
	row, err := q.GetUser(ctx, db.GetUserParams{ID: id, MostAttempts: mostLoginAttempts})
	if err != nil {
		return nil, api.OrNotFound(err, "user")
	}
	return userMessage(view, row), nil
}

func LiftLoginBlock(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	exists, err := q.UserExists(ctx, id)
	if err := api.MustExist(exists, err, "user"); err != nil {
		return err
	}
	return q.ClearLoginAttempts(ctx, id)
}

func ProfileByUsername(ctx context.Context, q *db.Queries, view store.View, raw string) (*pb.Profile, error) {
	username, err := checkUsername(raw)
	if err != nil {
		return nil, api.NotFound("user")
	}
	id, err := q.UserIDByUsername(ctx, username)
	if err != nil {
		return nil, api.OrNotFound(err, "user")
	}
	return Profile(ctx, q, view, id)
}

func userMessage(view store.View, row db.GetUserRow) *pb.User {
	user := &pb.User{
		Profile: &pb.Profile{
			Id: row.ID.String(), Username: row.Username, DisplayName: row.DisplayName, Bio: row.Bio, PictureUrl: view.ImageURL(row.PictureKey),
			ReviewCount: row.ReviewCount, ListCount: row.ListCount,
		},
		Admin: row.Admin, Disabled: row.Disabled, CreatedAt: timestamppb.New(row.CreatedAt),
	}
	if row.LoginBlockedUntil != nil {
		user.LoginBlockedUntil = timestamppb.New(*row.LoginBlockedUntil)
	}
	return user
}
