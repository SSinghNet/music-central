package main

import (
	"cmp"
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"

	"github.com/SSinghNet/music-central/internal/account"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/images"
	"github.com/SSinghNet/music-central/internal/ingest"
	"github.com/SSinghNet/music-central/internal/resolve"
	"github.com/SSinghNet/music-central/internal/server"
	"github.com/SSinghNet/music-central/internal/spotify"
)

func main() {
	work := run
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			work = func() error { return checkHealth(context.Background()) }
		case "reset-password":
			work = func() error { return resetPassword(context.Background(), os.Args[2:], os.Stdin) }
		}
	}
	if err := work(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	insecureCookies := os.Getenv("INSECURE_COOKIES") == "true"
	if auth.IsPublished(os.Getenv("JWT_SECRET")) {
		if !insecureCookies {
			return errors.New("JWT_SECRET is the public default from docker-compose.yml, so anyone could sign in as the admin: set your own")
		}
		log.Print("WARNING: JWT_SECRET is the public default, so anyone who can reach this server can sign in as the admin. Never deploy this")
	}
	trustedProxies, err := strconv.ParseUint(cmp.Or(os.Getenv("TRUSTED_PROXIES"), "0"), 10, 8)
	if err != nil {
		return errors.New("TRUSTED_PROXIES must be the number of proxies in front of this server")
	}
	signer, err := auth.NewSigner(os.Getenv("JWT_SECRET"))
	if err != nil {
		return err
	}
	db, err := database.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := database.Migrate(ctx, db); err != nil {
		return err
	}
	if username := os.Getenv("ADMIN_USERNAME"); username != "" {
		created, err := account.EnsureAdmin(ctx, db, username, os.Getenv("ADMIN_PASSWORD"))
		if err != nil {
			return err
		}
		if created {
			log.Printf("created admin account %s", username)
		} else {
			log.Print("ADMIN_USERNAME and ADMIN_PASSWORD are ignored, because there is an admin account already")
		}
	}

	grpcPort := cmp.Or(os.Getenv("GRPC_PORT"), "9091")
	listener, err := net.Listen("tcp", ":"+grpcPort)
	if err != nil {
		return err
	}
	metadataConn, err := resolve.Connect(cmp.Or(os.Getenv("METADATA_ADDRESS"), "localhost:9090"))
	if err != nil {
		return err
	}
	defer metadataConn.Close()
	metadata := metadatav1.NewMetadataServiceClient(metadataConn)
	completer := ingest.Completer{LegacyReviewer: os.Getenv("LEGACY_REVIEWER")}
	deps := server.Dependencies{Pool: db, Signer: signer, Metadata: metadata, Completer: completer, InsecureCookies: insecureCookies, TrustedProxies: int(trustedProxies)}
	var brokers []string
	if list := os.Getenv("KAFKA_BROKERS"); list != "" {
		brokers = strings.Split(list, ",")
		lag, err := ingest.NewLag(brokers)
		if err != nil {
			return err
		}
		defer lag.Close()
		deps.Lag = lag
	}
	if id, secret := os.Getenv("SPOTIFY_CLIENT_ID"), os.Getenv("SPOTIFY_CLIENT_SECRET"); id != "" || secret != "" {
		deps.Spotify = &spotify.App{
			ClientID: id, ClientSecret: secret, RedirectURI: os.Getenv("SPOTIFY_REDIRECT_URI"),
			AccountsURL: "https://accounts.spotify.com", APIURL: "https://api.spotify.com",
		}
	}
	imageStorage, err := openImages(ctx)
	if err != nil {
		return err
	}
	if imageStorage != nil {
		deps.Images, deps.ImagesURL = images.NewLibrary(db, imageStorage, images.NewFetcher(images.PublicOnly)), os.Getenv("IMAGES_URL")
	}
	grpcSrv, err := server.NewGRPC(deps)
	if err != nil {
		return err
	}
	conn, err := server.Connect("localhost:" + grpcPort)
	if err != nil {
		return err
	}
	defer conn.Close()
	gateway, err := server.NewGateway(context.Background(), conn)
	if err != nil {
		return err
	}
	gateway, err = server.AllowOrigin(os.Getenv("WEB_ORIGIN"), gateway)
	if err != nil {
		return err
	}
	httpSrv := server.NewHTTP(":"+cmp.Or(os.Getenv("PORT"), "8082"), gateway)

	failed := make(chan error, 3)
	go func() {
		log.Printf("grpc listening on %s", listener.Addr())
		failed <- grpcSrv.Serve(listener)
	}()
	go func() {
		log.Printf("http listening on %s", httpSrv.Addr)
		if err := httpSrv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			failed <- err
		}
	}()
	workCtx, stopWork := context.WithCancel(ctx)
	defer stopWork()
	imagesStopped := make(chan struct{})
	go func() {
		defer close(imagesStopped)
		if deps.Images == nil {
			log.Print("S3_BUCKET is not set, so images are off")
			return
		}
		images.NewWorker(deps.Images, metadata, images.DefaultTiming).Run(workCtx)
	}()
	ingestStopped := make(chan struct{})
	go func() {
		defer close(ingestStopped)
		if len(brokers) == 0 {
			log.Print("KAFKA_BROKERS is not set, so ingestion is off")
			return
		}
		log.Printf("ingesting from %s", brokers)
		if err := ingest.NewWorker(db, metadata, completer, ingest.DefaultTiming).Run(workCtx, brokers); err != nil {
			failed <- err
		}
	}()

	select {
	case err = <-failed:
	case <-ctx.Done():
		log.Print("shutting down")
	}
	stopWork()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	stopForced := context.AfterFunc(shutdownCtx, grpcSrv.Stop)
	defer stopForced()
	grpcSrv.GracefulStop()
	for name, stopped := range map[string]chan struct{}{"ingestion": ingestStopped, "image copying": imagesStopped} {
		select {
		case <-stopped:
		case <-shutdownCtx.Done():
			log.Printf("shutdown: %s did not stop in time", name)
		}
	}
	return err
}

func openImages(ctx context.Context) (*images.Storage, error) {
	config := images.Config{
		Bucket: os.Getenv("S3_BUCKET"), Region: os.Getenv("S3_REGION"), Endpoint: os.Getenv("S3_ENDPOINT"), UploadEndpoint: os.Getenv("S3_UPLOAD_ENDPOINT"),
		AccessKeyID: os.Getenv("S3_ACCESS_KEY_ID"), SecretKey: os.Getenv("S3_SECRET_ACCESS_KEY"), PublicURL: os.Getenv("IMAGES_URL"),
	}
	if config.Bucket == "" {
		return nil, nil
	}
	storage, err := images.NewStorage(config)
	if err != nil || os.Getenv("S3_SET_UP_BUCKET") != "true" {
		return storage, err
	}
	return storage, storage.SetUpBucket(ctx)
}
