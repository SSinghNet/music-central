package server

import (
	"context"
	"errors"
	"log"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/SSinghNet/music-central/internal/account"
	"github.com/SSinghNet/music-central/internal/admin"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/catalog"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images"
	"github.com/SSinghNet/music-central/internal/library"
	"github.com/SSinghNet/music-central/internal/resolve"
	"github.com/SSinghNet/music-central/internal/social"
	"github.com/SSinghNet/music-central/internal/spotify"
	"github.com/SSinghNet/music-central/internal/store"
)

const (
	longestCall     = 30 * time.Second
	readTimeout     = 30 * time.Second
	writeTimeout    = readTimeout + longestCall + 4*time.Minute
	idleTimeout     = 2 * time.Minute
	healthDeadline  = 2 * time.Second
	maxRequestBytes = 1 << 20
)

type Dependencies struct {
	Pool      *database.Pool
	Signer    *auth.Signer
	Metadata  metadatav1.MetadataServiceClient
	Completer admin.Completer
	Lag       admin.LagReader
	Spotify   *spotify.App
	Images    *images.Library
	ImagesURL string

	InsecureCookies bool
	TrustedProxies  int
}

func NewGRPC(deps Dependencies) (*grpc.Server, error) {
	pool, signer, view := deps.Pool, deps.Signer, store.View{ImagesURL: deps.ImagesURL}
	resolver := resolve.New(deps.Metadata)
	spotifyService, err := spotify.NewService(pool, signer, resolver, deps.Spotify, view)
	if err != nil {
		return nil, err
	}
	srv := grpc.NewServer(grpc.MaxRecvMsgSize(maxRequestBytes), grpc.ChainUnaryInterceptor(translateErrors, auth.Intercept(signer, db.New(pool)), limitPublicReads(deps.TrustedProxies)),
		grpc.StreamInterceptor(auth.InterceptStream))
	pb.RegisterAccountServiceServer(srv, account.NewService(pool, signer, view, deps.Images, deps.InsecureCookies, deps.TrustedProxies))
	pb.RegisterCatalogServiceServer(srv, catalog.NewService(db.New(pool), view))
	pb.RegisterLibraryServiceServer(srv, library.NewService(pool, view))
	pb.RegisterAdminServiceServer(srv, admin.NewService(pool, resolver, deps.Metadata, deps.Completer, deps.Lag, view, deps.Images))
	pb.RegisterSpotifyServiceServer(srv, spotifyService)
	pb.RegisterSocialServiceServer(srv, social.NewService(pool, view))
	grpc_health_v1.RegisterHealthServer(srv, &healthServer{pool: pool})
	reflection.Register(srv)
	return srv, nil
}

func Connect(address string, options ...grpc.DialOption) (*grpc.ClientConn, error) {
	return grpc.NewClient(address, append(options, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(math.MaxInt32)))...)
}

func NewGateway(ctx context.Context, conn *grpc.ClientConn) (http.Handler, error) {
	mux := runtime.NewServeMux(
		runtime.WithMarshalerOption(runtime.MIMEWildcard, &runtime.JSONPb{
			MarshalOptions:   protojson.MarshalOptions{UseProtoNames: true, EmitDefaultValues: true},
			UnmarshalOptions: protojson.UnmarshalOptions{DiscardUnknown: true},
		}),
		runtime.WithOutgoingHeaderMatcher(outgoingHeader),
		runtime.WithMiddlewares(noteMethod, rejectInvalidUTF8),
		runtime.WithDisablePathLengthFallback(),
		runtime.WithRoutingErrorHandler(routingError),
		runtime.WithHealthzEndpoint(grpc_health_v1.NewHealthClient(conn)),
	)
	for _, register := range []func(context.Context, *runtime.ServeMux, *grpc.ClientConn) error{
		pb.RegisterAccountServiceHandler, pb.RegisterCatalogServiceHandler, pb.RegisterLibraryServiceHandler, pb.RegisterAdminServiceHandler, pb.RegisterSpotifyServiceHandler,
		pb.RegisterSocialServiceHandler,
	} {
		if err := register(ctx, mux, conn); err != nil {
			return nil, err
		}
	}
	return keepPrivateOutOfCaches(http.MaxBytesHandler(mux, maxRequestBytes)), nil
}

func NewHTTP(address string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: readTimeout, WriteTimeout: writeTimeout, IdleTimeout: idleTimeout,
	}
}

func keepPrivateOutOfCaches(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, private := range []string{"/v1/auth/", "/v1/me/", "/v1/admin/"} {
			if strings.HasPrefix(r.URL.Path+"/", private) {
				w.Header().Set("Cache-Control", "no-store")
			}
		}
		next.ServeHTTP(w, r)
	})
}

func outgoingHeader(key string) (string, bool) {
	if key == "set-cookie" {
		return "Set-Cookie", true
	}
	return runtime.MetadataHeaderPrefix + key, true
}

func rejectInvalidUTF8(next runtime.HandlerFunc) runtime.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request, params map[string]string) {
		query, err := url.QueryUnescape(r.URL.RawQuery)
		if err == nil && utf8.ValidString(query) && utf8.ValidString(r.URL.Path) {
			next(w, r, params)
			return
		}
		mux := runtime.NewServeMux()
		_, marshaler := runtime.MarshalerForRequest(mux, r)
		runtime.HTTPError(r.Context(), mux, marshaler, w, r, status.Error(codes.InvalidArgument, "the URL must be valid UTF-8 with valid percent-encoding"))
	}
}

type allowedMethodsKey struct{}

func routingError(ctx context.Context, mux *runtime.ServeMux, marshaler runtime.Marshaler, w http.ResponseWriter, r *http.Request, httpStatus int) {
	if ctx.Value(allowedMethodsKey{}) != nil {
		return
	}
	if httpStatus != http.StatusMethodNotAllowed {
		runtime.DefaultRoutingErrorHandler(ctx, mux, marshaler, w, r, httpStatus)
		return
	}
	var allowed []string
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		probe := r.Clone(context.WithValue(ctx, allowedMethodsKey{}, &allowed))
		probe.Method = method
		mux.ServeHTTP(w, probe)
	}
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	runtime.HTTPError(ctx, mux, marshaler, w, r, &runtime.HTTPStatusError{
		HTTPStatus: httpStatus, Err: status.Error(codes.Unimplemented, http.StatusText(httpStatus)),
	})
}

func noteMethod(next runtime.HandlerFunc) runtime.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request, params map[string]string) {
		if allowed, probing := r.Context().Value(allowedMethodsKey{}).(*[]string); probing {
			*allowed = append(*allowed, r.Method)
			return
		}
		next(w, r, params)
	}
}

type healthServer struct {
	grpc_health_v1.UnimplementedHealthServer
	pool *database.Pool
}

func (h *healthServer) Check(ctx context.Context, _ *grpc_health_v1.HealthCheckRequest) (*grpc_health_v1.HealthCheckResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, healthDeadline)
	defer cancel()
	if err := h.pool.Ping(ctx); err != nil {
		log.Printf("health: %v", err)
		return &grpc_health_v1.HealthCheckResponse{Status: grpc_health_v1.HealthCheckResponse_NOT_SERVING}, nil
	}
	return &grpc_health_v1.HealthCheckResponse{Status: grpc_health_v1.HealthCheckResponse_SERVING}, nil
}

func translateErrors(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, longestCall)
	defer cancel()
	resp, err := next(ctx, req)
	if err == nil {
		return resp, nil
	}
	if _, ok := status.FromError(err); ok {
		return nil, err
	}
	switch {
	case errors.Is(err, context.Canceled):
		return nil, status.Error(codes.Canceled, "canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return nil, status.Error(codes.DeadlineExceeded, "deadline exceeded")
	default:
		log.Printf("%s: %v", info.FullMethod, err)
		return nil, status.Error(codes.Internal, "internal error")
	}
}
