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
	"strings"
	"syscall"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/SSinghNet/music-central/internal/account"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/ingest"
	"github.com/SSinghNet/music-central/internal/server"
	"github.com/SSinghNet/music-central/internal/spotify"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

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
		}
	}

	grpcPort := cmp.Or(os.Getenv("GRPC_PORT"), "9091")
	listener, err := net.Listen("tcp", ":"+grpcPort)
	if err != nil {
		return err
	}
	metadataConn, err := grpc.NewClient(cmp.Or(os.Getenv("METADATA_ADDRESS"), "localhost:9090"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer metadataConn.Close()
	metadata := metadatav1.NewMetadataServiceClient(metadataConn)
	completer := ingest.Completer{LegacyReviewer: os.Getenv("LEGACY_REVIEWER")}
	deps := server.Dependencies{Pool: db, Signer: signer, Metadata: metadata, Completer: completer}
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
	httpSrv := &http.Server{
		Addr:              ":" + cmp.Or(os.Getenv("PORT"), "8082"),
		Handler:           gateway,
		ReadHeaderTimeout: 5 * time.Second,
	}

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
	ingestCtx, stopIngest := context.WithCancel(ctx)
	defer stopIngest()
	ingestStopped := make(chan struct{})
	go func() {
		defer close(ingestStopped)
		if len(brokers) == 0 {
			log.Print("KAFKA_BROKERS is not set, so ingestion is off")
			return
		}
		log.Printf("ingesting from %s", brokers)
		if err := ingest.NewWorker(db, metadata, completer, ingest.DefaultTiming).Run(ingestCtx, brokers); err != nil {
			failed <- err
		}
	}()

	select {
	case err = <-failed:
	case <-ctx.Done():
		log.Print("shutting down")
	}
	stopIngest()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	stopForced := context.AfterFunc(shutdownCtx, grpcSrv.Stop)
	defer stopForced()
	grpcSrv.GracefulStop()
	select {
	case <-ingestStopped:
	case <-shutdownCtx.Done():
		log.Print("shutdown: ingestion did not stop in time")
	}
	return err
}
