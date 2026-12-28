package auth

import (
	"context"
	"errors"
	"strings"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-openapiv2/options"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/SSinghNet/music-central/internal/database/db"
)

type Access int

const (
	AdminOnly Access = iota
	SignedIn
	Public
)

type User struct {
	ID        uuid.UUID
	SessionID uuid.UUID
	Admin     bool
}

type userKey struct{}

func CurrentUser(ctx context.Context) (User, error) {
	user, ok := ctx.Value(userKey{}).(User)
	if !ok {
		return User{}, errSignIn
	}
	return user, nil
}

var errSignIn = status.Error(codes.Unauthenticated, "a valid access token is required")

func ContractAccess() map[string]Access {
	access := map[string]Access{}
	for _, file := range []protoreflect.FileDescriptor{
		centralv1.File_music_central_v1_account_proto, centralv1.File_music_central_v1_catalog_proto,
		centralv1.File_music_central_v1_library_proto, centralv1.File_music_central_v1_admin_proto,
		centralv1.File_music_central_v1_spotify_proto, centralv1.File_music_central_v1_social_proto,
	} {
		services := file.Services()
		for i := range services.Len() {
			service := services.Get(i)
			methods := service.Methods()
			for j := range methods.Len() {
				method := methods.Get(j)
				level := SignedIn
				switch {
				case service.Name() == "AdminService":
					level = AdminOnly
				case proto.HasExtension(method.Options(), options.E_Openapiv2Operation):
					level = Public
				}
				access["/"+string(service.FullName())+"/"+string(method.Name())] = level
			}
		}
	}
	return access
}

func Intercept(signer *Signer, queries *db.Queries) grpc.UnaryServerInterceptor {
	access := ContractAccess()
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		level, known := access[info.FullMethod]
		if !known || level == Public {
			return next(ctx, req)
		}
		user, err := authenticate(ctx, signer, queries)
		if err != nil {
			return nil, err
		}
		if level == AdminOnly && !user.Admin {
			return nil, status.Error(codes.PermissionDenied, "admin access is required")
		}
		return next(context.WithValue(ctx, userKey{}, user), req)
	}
}

func authenticate(ctx context.Context, signer *Signer, queries *db.Queries) (User, error) {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) == 0 {
		return User{}, errSignIn
	}
	scheme, token, _ := strings.Cut(values[0], " ")
	if !strings.EqualFold(scheme, "bearer") {
		return User{}, errSignIn
	}
	id, sessionID, err := signer.Verify(strings.TrimSpace(token))
	if err != nil {
		return User{}, errSignIn
	}
	admin, err := queries.ActiveUserIsAdmin(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, errSignIn
	}
	return User{ID: id, SessionID: sessionID, Admin: admin}, err
}
